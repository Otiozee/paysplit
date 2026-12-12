package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/payment"
	"paysplit/internal/store"
)

type AdminOverview struct {
	TotalUsers            int64            `json:"totalUsers"`
	VerifiedUsers         int64            `json:"verifiedUsers"`
	UnverifiedUsers       int64            `json:"unverifiedUsers"`
	TotalSalaryReceived   int64            `json:"totalSalaryReceived"`
	SuccessfulSplits      int64            `json:"successfulSplits"`
	FailedSplits          int64            `json:"failedSplits"`
	FailedTransactions    int64            `json:"failedTransactions"`
	PendingTransfers      int64            `json:"pendingTransfers"`
	TotalWalletBalances   int64            `json:"totalWalletBalances"`
	TotalSalaryBalances   int64            `json:"totalSalaryBalances"`
	Currency              string           `json:"currency"`
	ExecutionStatusCounts map[string]int64 `json:"executionStatusCounts"`
}

func (s *Service) AdminOverview(ctx context.Context) (*AdminOverview, error) {
	total, verified, unverified, err := store.UserCounts(ctx, s.DB)
	if err != nil {
		return nil, s.internal(ctx, "admin_user_counts", err)
	}
	salaryReceived, err := store.TotalConfirmedSalary(ctx, s.DB)
	if err != nil {
		return nil, s.internal(ctx, "admin_salary_total", err)
	}
	execCounts, err := store.ExecutionStatusCounts(ctx, s.DB)
	if err != nil {
		return nil, s.internal(ctx, "admin_exec_counts", err)
	}
	pendingTransfers, err := store.CountTransfersByStatus(ctx, s.DB, model.StatusPending)
	if err != nil {
		return nil, s.internal(ctx, "admin_pending_transfers", err)
	}
	failedTransfers, err := store.CountTransfersByStatus(ctx, s.DB, model.StatusFailed)
	if err != nil {
		return nil, s.internal(ctx, "admin_failed_transfers", err)
	}
	walletBal, err := store.TotalWalletBalances(ctx, s.DB)
	if err != nil {
		return nil, s.internal(ctx, "admin_wallet_balances", err)
	}
	salaryBal, err := store.TotalSalaryBalances(ctx, s.DB)
	if err != nil {
		return nil, s.internal(ctx, "admin_salary_balances", err)
	}
	return &AdminOverview{
		TotalUsers: total, VerifiedUsers: verified, UnverifiedUsers: unverified,
		TotalSalaryReceived:   salaryReceived,
		SuccessfulSplits:      execCounts[model.StatusSuccessful] + execCounts[model.StatusPartiallyCompleted],
		FailedSplits:          execCounts[model.StatusFailed],
		FailedTransactions:    failedTransfers,
		PendingTransfers:      pendingTransfers,
		TotalWalletBalances:   walletBal,
		TotalSalaryBalances:   salaryBal,
		Currency:              s.cfg.Currency,
		ExecutionStatusCounts: execCounts,
	}, nil
}

func (s *Service) AdminListUsers(ctx context.Context, search string, limit, offset int) ([]model.User, int64, error) {
	users, total, err := store.SearchUsers(ctx, s.DB, search, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "admin_list_users", err)
	}
	return users, total, nil
}

func (s *Service) AdminGetUser(ctx context.Context, id string) (*model.User, *model.SalaryAccount, error) {
	u, err := store.GetUserByID(ctx, s.DB, id)
	if err != nil {
		return nil, nil, s.storeErr(ctx, "admin_get_user", err)
	}
	acct, err := store.GetSalaryAccountByUser(ctx, s.DB, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, s.internal(ctx, "admin_get_user_salary_account", err)
	}
	if errors.Is(err, store.ErrNotFound) {
		acct = nil
	}
	return u, acct, nil
}

func (s *Service) AdminListSalaryTransactions(ctx context.Context, search, status, from, to string, limit, offset int) ([]store.AdminSalaryTransaction, int64, error) {
	start, end, apiErr := isoDateRange(from, to)
	if apiErr != nil {
		return nil, 0, apiErr
	}
	items, total, err := store.AdminListSalaryPayments(ctx, s.DB, search, strings.ToLower(strings.TrimSpace(status)), start, end, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "admin_salary_transactions", err)
	}
	return items, total, nil
}

func (s *Service) AdminListExecutions(ctx context.Context, search, status, from, to string, limit, offset int) ([]store.AdminExecution, int64, error) {
	start, end, apiErr := isoDateRange(from, to)
	if apiErr != nil {
		return nil, 0, apiErr
	}
	items, total, err := store.AdminListExecutions(ctx, s.DB, search, strings.ToLower(strings.TrimSpace(status)), start, end, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "admin_executions", err)
	}
	return items, total, nil
}

func (s *Service) AdminListAuditLogs(ctx context.Context, action, actorID, from, to string, limit, offset int) ([]model.AuditLog, int64, error) {
	start, end, apiErr := isoDateRange(from, to)
	if apiErr != nil {
		return nil, 0, apiErr
	}
	items, total, err := store.ListAuditLogs(ctx, s.DB, action, actorID, start, end, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "admin_audit_logs", err)
	}
	return items, total, nil
}

type SimulatePayInInput struct {
	UserID  string `json:"userId"`
	Amount  int64  `json:"amount"`
	Trigger string `json:"trigger"` // admin | simulated
}

type AdminPayInResult struct {
	Run         *model.AdminRun       `json:"run"`
	Payment     *model.SalaryPayment  `json:"payment"`
	Execution   *model.SplitExecution `json:"execution,omitempty"`
	CheckoutURL string                `json:"checkoutUrl,omitempty"`
}

func (s *Service) AdminSimulatePayIn(ctx context.Context, admin *model.User, in SimulatePayInInput, ip string) (*AdminPayInResult, error) {
	if in.Amount <= 0 {
		return nil, httpx.BadRequest("invalid_amount", "Amount must be positive.")
	}
	user, err := store.GetUserByID(ctx, s.DB, in.UserID)
	if err != nil {
		return nil, s.storeErr(ctx, "admin_payin_user", err)
	}
	account, err := store.GetSalaryAccountByUser(ctx, s.DB, user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpx.Conflict("salary_account_required", "The selected user does not have a salary account.")
		}
		return nil, s.internal(ctx, "admin_payin_account", err)
	}
	if account.Status != model.StatusActive {
		return nil, httpx.Conflict("salary_account_inactive", "The user's salary account is not active.")
	}
	now := s.now()
	reference := ids.Reference("pay")
	run := &model.AdminRun{
		ID: ids.New(), AdminID: admin.ID, UserID: user.ID, Amount: in.Amount,
		Trigger: "admin", Provider: s.pay.Name(), ProviderRef: reference,
		Status: "initiated", CreatedAt: now, UpdatedAt: now,
	}
	paymentRecord := &model.SalaryPayment{
		ID: ids.New(), UserID: user.ID, SalaryAccountID: account.ID, Provider: s.pay.Name(),
		ProviderRef: reference, Amount: in.Amount, AmountPaid: 0, Currency: account.Currency,
		Status: model.StatusPending, Source: "admin_payin", AdminRunID: run.ID, CreatedAt: now, UpdatedAt: now,
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.CreateAdminRun(ctx, tx, run); err != nil {
			return err
		}
		if err := store.CreateSalaryPayment(ctx, tx, paymentRecord); err != nil {
			return err
		}
		s.audit(ctx, tx, admin.ID, admin.Role, "admin.payin_initiated", "admin_run", run.ID, ip,
			map[string]any{"userId": user.ID, "amount": in.Amount, "reference": reference})
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "admin_payin_create", err)
	}
	result := &AdminPayInResult{Run: run, Payment: paymentRecord}

	// In sandbox mode the pay-in is auto-confirmed for end-to-end usability.
	if s.pay.Name() == "sandbox" && s.cfg.PaymentSimulatorAuto {
		confirmed, err := s.ConfirmSalaryPayment(ctx, paymentRecord.ID, SalaryConfirmation{
			AmountPaid: in.Amount, Source: "admin_payin", SenderName: "Admin simulated pay-in",
		})
		if err != nil {
			return nil, err
		}
		run.Status = "confirmed"
		run.SalaryPaymentID = confirmed.ID
		run.UpdatedAt = s.now()
		if err := store.UpdateAdminRun(ctx, s.DB, run); err != nil {
			return nil, s.internal(ctx, "admin_payin_update", err)
		}
		if exec, err := store.GetExecutionByPayment(ctx, s.DB, confirmed.ID, "automatic"); err == nil {
			run.ExecutionID = exec.ID
			run.Status = "completed"
			run.Result = exec.Status
			_ = store.UpdateAdminRun(ctx, s.DB, run)
			result.Execution = exec
		}
		result.Payment = confirmed
		return result, nil
	}

	payIn, err := s.pay.CreatePayIn(ctx, payment.PayInRequest{
		Reference: reference, IdempotencyKey: reference, Amount: in.Amount, Currency: account.Currency,
		CustomerName: admin.FullName(), CustomerEmail: admin.Email,
		Description: "PaySplit simulated salary pay-in", CallbackURL: s.cfg.HePaidCallbackURL,
		Metadata: map[string]string{"purpose": "salary_payin", "userId": user.ID, "salaryAccountId": account.ID, "adminRunId": run.ID},
	})
	if err != nil {
		run.Status = "failed"
		run.Result = payment.AsError(err).Message
		run.UpdatedAt = s.now()
		_ = store.UpdateAdminRun(ctx, s.DB, run)
		paymentRecord.Status = model.StatusFailed
		paymentRecord.UpdatedAt = s.now()
		_ = store.UpdateSalaryPayment(ctx, s.DB, paymentRecord)
		return nil, s.paymentProviderErr(ctx, "admin_create_payin", err)
	}
	result.CheckoutURL = payIn.CheckoutURL
	paymentRecord.ProviderRef = firstNonEmpty(payIn.Reference, reference)
	paymentRecord.UpdatedAt = s.now()
	_ = store.UpdateSalaryPayment(ctx, s.DB, paymentRecord)
	run.ProviderRef = paymentRecord.ProviderRef
	run.UpdatedAt = s.now()
	_ = store.UpdateAdminRun(ctx, s.DB, run)
	return result, nil
}

func (s *Service) AdminGetPayIn(ctx context.Context, runID string) (*AdminPayInResult, error) {
	run, err := store.GetAdminRun(ctx, s.DB, runID)
	if err != nil {
		return nil, s.storeErr(ctx, "admin_get_run", err)
	}
	result := &AdminPayInResult{Run: run}
	if run.SalaryPaymentID != "" {
		p, err := store.GetSalaryPaymentByID(ctx, s.DB, run.SalaryPaymentID)
		if err == nil {
			result.Payment = p
		}
	}
	if run.ExecutionID != "" {
		e, err := store.GetExecutionByID(ctx, s.DB, run.ExecutionID)
		if err == nil {
			result.Execution = e
		}
	}
	// Refresh pending provider-backed pay-ins.
	if run.Status == "initiated" && run.Provider == "hepaid" && run.ProviderRef != "" {
		status, err := s.pay.GetPayIn(ctx, run.ProviderRef)
		if err == nil && status.Status == model.StatusSuccessful {
			payment, err := store.GetSalaryPaymentByProviderRef(ctx, s.DB, s.pay.Name(), run.ProviderRef)
			if err == nil && payment.Status != model.StatusConfirmed {
				confirmed, err := s.ConfirmSalaryPayment(ctx, payment.ID, SalaryConfirmation{
					AmountPaid: inAmount(status.Amount, run.Amount), Source: "admin_payin", SenderName: "Admin simulated pay-in",
				})
				if err == nil {
					result.Payment = confirmed
					run.Status = "confirmed"
					run.SalaryPaymentID = confirmed.ID
					run.UpdatedAt = s.now()
					_ = store.UpdateAdminRun(ctx, s.DB, run)
				}
			}
		}
	}
	return result, nil
}

func inAmount(actual, fallback int64) int64 {
	if actual > 0 {
		return actual
	}
	return fallback
}

type AdminUserDetail struct {
	User          *model.User          `json:"user"`
	SalaryAccount *model.SalaryAccount `json:"salaryAccount,omitempty"`
	Wallets       []WalletView         `json:"wallets"`
	Beneficiaries []model.Beneficiary  `json:"beneficiaries"`
	Rules         []model.SplitRule    `json:"rules"`
	Executions    []ExecutionView      `json:"recentExecutions"`
}

func (s *Service) AdminUserDetail(ctx context.Context, userID string) (*AdminUserDetail, error) {
	u, err := store.GetUserByID(ctx, s.DB, userID)
	if err != nil {
		return nil, s.storeErr(ctx, "admin_user_detail", err)
	}
	detail := &AdminUserDetail{User: u, Wallets: []WalletView{}, Beneficiaries: []model.Beneficiary{}, Rules: []model.SplitRule{}, Executions: []ExecutionView{}}
	if acct, err := store.GetSalaryAccountByUser(ctx, s.DB, userID); err == nil {
		detail.SalaryAccount = acct
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, s.internal(ctx, "admin_user_detail_salary", err)
	}
	wallets, err := s.ListWallets(ctx, userID, true)
	if err != nil {
		return nil, err
	}
	detail.Wallets = wallets
	beneficiaries, err := store.ListBeneficiaries(ctx, s.DB, userID, true)
	if err != nil {
		return nil, s.internal(ctx, "admin_user_detail_beneficiaries", err)
	}
	detail.Beneficiaries = beneficiaries
	rules, err := store.ListRules(ctx, s.DB, userID, "")
	if err != nil {
		return nil, s.internal(ctx, "admin_user_detail_rules", err)
	}
	detail.Rules = rules
	execs, _, err := store.ListExecutionsByUser(ctx, s.DB, userID, 10, 0)
	if err != nil {
		return nil, s.internal(ctx, "admin_user_detail_executions", err)
	}
	for _, e := range execs {
		view, err := s.executionView(ctx, e.ID)
		if err == nil {
			detail.Executions = append(detail.Executions, *view)
		}
	}
	return detail, nil
}
