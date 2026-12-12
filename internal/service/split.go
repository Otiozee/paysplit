package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/money"
	"paysplit/internal/provider/email"
	"paysplit/internal/store"
)

type ExecutionView struct {
	Execution *model.SplitExecution      `json:"execution"`
	Items     []model.SplitExecutionItem `json:"items"`
}

type PreviewResult struct {
	BaseAmount      int64         `json:"baseAmount"`
	AvailableAmount int64         `json:"availableAmount"`
	Currency        string        `json:"currency"`
	TotalRequested  int64         `json:"totalRequested"`
	TotalAllocated  int64         `json:"totalAllocated"`
	Remainder       int64         `json:"remainder"`
	Items           []PreviewItem `json:"items"`
}

type PreviewItem struct {
	RuleID           string `json:"ruleId"`
	RuleName         string `json:"ruleName"`
	DestinationType  string `json:"destinationType"`
	DestinationID    string `json:"destinationId"`
	DestinationName  string `json:"destinationName"`
	AllocationMethod string `json:"allocationMethod"`
	RequestedAmount  int64  `json:"requestedAmount"`
	AvailableAmount  int64  `json:"availableAmount"`
	AllocatedAmount  int64  `json:"allocatedAmount"`
	Priority         int    `json:"priority"`
	Status           string `json:"status"`
	SkipReason       string `json:"skipReason,omitempty"`
}

type execPlan struct {
	userID      string
	payment     *model.SalaryPayment
	trigger     string
	baseAmount  int64
	percentBase int64
	available   int64
	idempotency string
	adminRunID  string
	reason      string
}

func (s *Service) executionView(ctx context.Context, executionID string) (*ExecutionView, error) {
	e, err := store.GetExecutionByID(ctx, s.DB, executionID)
	if err != nil {
		return nil, s.storeErr(ctx, "execution_view", err)
	}
	items, err := store.ListExecutionItems(ctx, s.DB, executionID)
	if err != nil {
		return nil, s.internal(ctx, "execution_items", err)
	}
	return &ExecutionView{Execution: e, Items: items}, nil
}

// RunAutomaticSplit runs exactly once per confirmed salary payment. It is safe
// to call repeatedly; the unique index on (salary_payment_id, automatic) and the
// execution idempotency key both guard against duplicates.
func (s *Service) RunAutomaticSplit(ctx context.Context, paymentID string) (*ExecutionView, error) {
	payment, err := store.GetSalaryPaymentByID(ctx, s.DB, paymentID)
	if err != nil {
		return nil, s.storeErr(ctx, "auto_split_payment", err)
	}
	if payment.Status != model.StatusConfirmed {
		return nil, httpx.Conflict("payment_not_confirmed", "Only confirmed salary payments can be split.")
	}
	if existing, err := store.GetExecutionByPayment(ctx, s.DB, payment.ID, "automatic"); err == nil {
		return s.executionView(ctx, existing.ID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, s.internal(ctx, "auto_split_existing", err)
	}
	balance, err := store.SalaryBalance(ctx, s.DB, payment.SalaryAccountID)
	if err != nil {
		return nil, s.internal(ctx, "auto_split_balance", err)
	}
	available := payment.AmountPaid
	if balance < available {
		available = balance
	}
	if available < 0 {
		available = 0
	}
	return s.executeSplit(ctx, execPlan{
		userID: payment.UserID, payment: payment, trigger: "automatic", baseAmount: payment.AmountPaid,
		percentBase: payment.AmountPaid, available: available,
		idempotency: "auto:" + payment.ID,
	})
}

func (s *Service) RunManualSplit(ctx context.Context, user *model.User, idempotencyKey, ip string) (*ExecutionView, error) {
	if apiErr := s.requireKYC(user); apiErr != nil {
		return nil, apiErr
	}
	payment, err := store.LatestConfirmedSalaryPayment(ctx, s.DB, user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpx.Unprocessable("no_salary_yet", "You need a confirmed salary before running a split.")
		}
		return nil, s.internal(ctx, "manual_split_payment", err)
	}
	account, err := store.GetSalaryAccountByUser(ctx, s.DB, user.ID)
	if err != nil || account.Status != model.StatusActive {
		return nil, httpx.Conflict("salary_account_inactive", "Your salary account is not active.")
	}
	balance, err := store.SalaryBalance(ctx, s.DB, account.ID)
	if err != nil {
		return nil, s.internal(ctx, "manual_split_balance", err)
	}
	if balance <= 0 {
		return nil, httpx.Unprocessable("no_funds", "There are no unallocated funds to split.").WithDetails(map[string]any{"available": balance})
	}
	percentBase := payment.AmountPaid
	if percentBase <= 0 {
		percentBase = balance
	}
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	return s.executeSplit(ctx, execPlan{
		userID: user.ID, payment: payment, trigger: "manual", baseAmount: balance,
		percentBase: percentBase, available: balance, idempotency: idempotencyKey,
		reason: "Manual run",
	})
}

func (s *Service) executeSplit(ctx context.Context, p execPlan) (*ExecutionView, error) {
	var executionID string
	var transferIDs []string
	created := false
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if p.idempotency != "" {
			if existing, err := store.GetExecutionByIdempotencyKey(ctx, tx, p.idempotency); err == nil {
				executionID = existing.ID
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if p.trigger == "automatic" && p.payment != nil {
			if existing, err := store.GetExecutionByPayment(ctx, tx, p.payment.ID, "automatic"); err == nil {
				executionID = existing.ID
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		account, err := store.GetSalaryAccountByID(ctx, tx, p.payment.SalaryAccountID)
		if err != nil {
			return err
		}
		balance, err := store.SalaryBalance(ctx, tx, account.ID)
		if err != nil {
			return err
		}
		available := p.available
		if balance < available {
			available = balance
		}
		if available < 0 {
			available = 0
		}
		now := s.now()
		exec := &model.SplitExecution{
			ID: ids.New(), UserID: p.userID, SalaryPaymentID: p.payment.ID, Trigger: p.trigger,
			Status: model.StatusProcessing, BaseAmount: p.baseAmount, Currency: p.payment.Currency,
			AdminRunID: p.adminRunID, IdempotencyKey: p.idempotency, Reason: p.reason,
			CreatedAt: now,
		}
		if err := store.CreateExecution(ctx, tx, exec); err != nil {
			return err
		}
		executionID = exec.ID
		created = true

		if err := s.ensurePlatformAccounts(ctx, tx, exec.Currency); err != nil {
			return err
		}
		if _, err := store.EnsureAccount(ctx, tx, store.SalaryAccountCode(account.ID), "liability", "salary", account.ID, exec.Currency); err != nil {
			return err
		}
		rules, err := store.ActiveRules(ctx, tx, p.userID)
		if err != nil {
			return err
		}
		percentBase := p.percentBase
		if percentBase <= 0 {
			percentBase = p.baseAmount
		}
		var totalRequested, totalAllocated int64
		var anyPending, anySkipped bool
		for _, rule := range rules {
			item := &model.SplitExecutionItem{
				ID: ids.New(), ExecutionID: exec.ID, RuleID: rule.ID, RuleName: rule.Name,
				DestinationType: rule.DestinationType, DestinationID: rule.DestinationID,
				AllocationMethod: rule.AllocationMethod, Priority: rule.Priority, CreatedAt: now,
			}
			requested := int64(0)
			if rule.AllocationMethod == model.MethodFixed && rule.FixedAmount != nil {
				requested = *rule.FixedAmount
			} else if rule.AllocationMethod == model.MethodPercentage && rule.PercentageBPS != nil {
				requested = money.Apply(percentBase, *rule.PercentageBPS)
			}
			item.RequestedAmount = requested
			item.AvailableAmount = available
			totalRequested += requested

			var wallet *model.Wallet
			var beneficiary *model.Beneficiary
			switch rule.DestinationType {
			case model.DestWallet:
				wallet, err = store.GetWallet(ctx, tx, p.userID, rule.DestinationID)
				if err == nil {
					item.DestinationName = wallet.Name
					if wallet.Status != model.StatusActive {
						err = store.ErrNotFound
					}
				}
			case model.DestBeneficiary:
				beneficiary, err = store.GetBeneficiary(ctx, tx, p.userID, rule.DestinationID)
				if err == nil {
					item.DestinationName = beneficiary.Name
					if beneficiary.Status != model.StatusActive {
						err = store.ErrNotFound
					}
				}
			default:
				err = store.ErrNotFound
			}
			if err != nil {
				err = nil
				item.Status = model.StatusSkipped
				item.SkipReason = "destination_unavailable"
				anySkipped = true
				if err := store.AddExecutionItem(ctx, tx, item); err != nil {
					return err
				}
				continue
			}
			if requested <= 0 {
				item.Status = model.StatusSkipped
				item.SkipReason = "invalid_allocation"
				anySkipped = true
				if err := store.AddExecutionItem(ctx, tx, item); err != nil {
					return err
				}
				continue
			}
			if available < requested {
				item.Status = model.StatusSkipped
				item.SkipReason = "insufficient_funds"
				anySkipped = true
				if err := store.AddExecutionItem(ctx, tx, item); err != nil {
					return err
				}
				continue
			}
			if wallet != nil {
				if _, err := store.EnsureAccount(ctx, tx, store.WalletAccountCode(wallet.ID), "liability", "wallet", wallet.ID, exec.Currency); err != nil {
					return err
				}
				txRecord := &model.Transaction{
					ID: ids.New(), Reference: ids.Reference("wal"), UserID: p.userID,
					Type: model.TxWalletAllocation, Status: model.StatusSuccessful, Amount: requested,
					Currency: exec.Currency, Source: "salary", Destination: wallet.Name,
					DestinationType: model.DestWallet, DestinationID: wallet.ID,
					Description: "Split to wallet " + wallet.Name, Provider: "internal",
					SalaryPaymentID: p.payment.ID, ExecutionID: exec.ID, ExecutionItemID: item.ID,
					CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
				}
				if err := store.CreateTransaction(ctx, tx, txRecord); err != nil {
					return err
				}
				if err := store.PostEntries(ctx, tx, txRecord.ID, exec.Currency, []store.EntryInput{
					{AccountCode: store.SalaryAccountCode(account.ID), Direction: store.Debit, Amount: requested},
					{AccountCode: store.WalletAccountCode(wallet.ID), Direction: store.Credit, Amount: requested},
				}); err != nil {
					return err
				}
				item.Status = model.StatusSuccessful
				item.AllocatedAmount = requested
				item.TransactionID = txRecord.ID
			} else if beneficiary != nil {
				reference := ids.Reference("trf")
				txRecord := &model.Transaction{
					ID: ids.New(), Reference: ids.Reference("btf"), UserID: p.userID,
					Type: model.TxBeneficiaryTransfer, Status: model.StatusPending, Amount: requested,
					Currency: exec.Currency, Source: "salary",
					Destination:     beneficiary.AccountName + " · " + beneficiary.BankName,
					DestinationType: model.DestBeneficiary, DestinationID: beneficiary.ID,
					Description: "Split to " + beneficiary.Name, Provider: s.pay.Name(),
					ProviderRef: reference, SalaryPaymentID: p.payment.ID, ExecutionID: exec.ID,
					ExecutionItemID: item.ID, IdempotencyKey: reference, CreatedAt: now, UpdatedAt: now,
				}
				if err := store.CreateTransaction(ctx, tx, txRecord); err != nil {
					return err
				}
				transfer := &model.Transfer{
					ID: ids.New(), UserID: p.userID, BeneficiaryID: beneficiary.ID, ExecutionID: exec.ID,
					ExecutionItemID: item.ID, TransactionID: txRecord.ID, Provider: s.pay.Name(),
					ProviderRef: reference, IdempotencyKey: reference, Amount: requested,
					Currency: exec.Currency, Status: model.StatusPending,
					RecipientBankCode: beneficiary.BankCode, RecipientBankName: beneficiary.BankName,
					RecipientAccountNumber: beneficiary.AccountNumber, RecipientAccountName: beneficiary.AccountName,
					Narration: beneficiary.Narration, CreatedAt: now, UpdatedAt: now,
				}
				if transfer.Narration == "" {
					transfer.Narration = "PaySplit salary split"
				}
				if err := store.CreateTransfer(ctx, tx, transfer); err != nil {
					return err
				}
				if err := store.PostEntries(ctx, tx, txRecord.ID, exec.Currency, []store.EntryInput{
					{AccountCode: store.SalaryAccountCode(account.ID), Direction: store.Debit, Amount: requested},
					{AccountCode: model.AccountBeneficiaryPayable, Direction: store.Credit, Amount: requested},
				}); err != nil {
					return err
				}
				item.Status = model.StatusPending
				item.AllocatedAmount = requested
				item.TransactionID = txRecord.ID
				item.ProviderRef = reference
				transferIDs = append(transferIDs, transfer.ID)
				anyPending = true
			}
			available -= requested
			totalAllocated += requested
			if err := store.AddExecutionItem(ctx, tx, item); err != nil {
				return err
			}
		}

		status := model.StatusSuccessful
		switch {
		case anyPending:
			status = model.StatusPending
		case totalAllocated == 0 && anySkipped:
			status = model.StatusFailed
		case anySkipped:
			status = model.StatusPartiallyCompleted
		}
		exec.Status = status
		exec.TotalRequested = totalRequested
		exec.TotalAllocated = totalAllocated
		exec.Remainder = p.baseAmount - totalAllocated
		if exec.Remainder < 0 {
			exec.Remainder = 0
		}
		if len(rules) == 0 {
			exec.Reason = "no_active_rules"
		}
		if status != model.StatusPending {
			completed := now
			exec.CompletedAt = &completed
		}
		if err := store.UpdateExecution(ctx, tx, exec); err != nil {
			return err
		}
		s.audit(ctx, tx, p.userID, "system", "split.executed", "split_execution", exec.ID, "",
			map[string]any{"trigger": p.trigger, "status": status, "allocated": totalAllocated})
		return nil
	})
	if err != nil {
		if store.IsUniqueViolation(err) && p.trigger == "automatic" && p.payment != nil {
			if existing, e := store.GetExecutionByPayment(ctx, s.DB, p.payment.ID, "automatic"); e == nil {
				return s.executionView(ctx, existing.ID)
			}
		}
		return nil, s.txErr(ctx, "execute_split", err)
	}
	for _, id := range transferIDs {
		if _, err := s.DispatchTransfer(ctx, id); err != nil {
			s.log.ErrorContext(ctx, "transfer dispatch failed; scheduler will retry", "transferId", id, "error", err)
		}
	}
	view, err := s.executionView(ctx, executionID)
	if err != nil {
		return nil, err
	}
	if created && view.Execution.TotalAllocated > 0 && view.Execution.Status != model.StatusPending {
		body := money.Format(view.Execution.TotalAllocated, view.Execution.Currency) + " was split across your rules."
		if view.Execution.Remainder > 0 {
			body += " " + money.Format(view.Execution.Remainder, view.Execution.Currency) + " remains in your salary account."
		}
		s.notify(ctx, s.DB, p.userID, "split_completed", "Salary split completed", body)
		if user, err := store.GetUserByID(ctx, s.DB, p.userID); err == nil {
			s.mailUser(ctx, user, email.NoticeMessage("Your salary was split", body), false)
		}
	}
	return view, nil
}

// PreviewSplit simulates a split without moving money. It uses the supplied base
// amount, or the most recent salary when base is zero.
func (s *Service) PreviewSplit(ctx context.Context, user *model.User, base int64) (*PreviewResult, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	if base <= 0 {
		payment, err := store.LatestConfirmedSalaryPayment(ctx, s.DB, user.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, httpx.Unprocessable("no_salary_yet", "Provide an amount to preview or receive a salary first.")
			}
			return nil, s.internal(ctx, "preview_payment", err)
		}
		base = payment.AmountPaid
		if base <= 0 {
			base = payment.Amount
		}
	}
	rules, err := store.ActiveRules(ctx, s.DB, user.ID)
	if err != nil {
		return nil, s.internal(ctx, "preview_rules", err)
	}
	available := base
	result := &PreviewResult{BaseAmount: base, AvailableAmount: base, Currency: s.cfg.Currency}
	for _, rule := range rules {
		requested := int64(0)
		if rule.AllocationMethod == model.MethodFixed && rule.FixedAmount != nil {
			requested = *rule.FixedAmount
		} else if rule.AllocationMethod == model.MethodPercentage && rule.PercentageBPS != nil {
			requested = money.Apply(base, *rule.PercentageBPS)
		}
		pv := PreviewItem{
			RuleID: rule.ID, RuleName: rule.Name, DestinationType: rule.DestinationType,
			DestinationID: rule.DestinationID, AllocationMethod: rule.AllocationMethod,
			RequestedAmount: requested, AvailableAmount: available, Priority: rule.Priority,
		}
		switch rule.DestinationType {
		case model.DestWallet:
			if w, err := store.GetWallet(ctx, s.DB, user.ID, rule.DestinationID); err == nil {
				pv.DestinationName = w.Name
			} else {
				pv.Status = model.StatusSkipped
				pv.SkipReason = "destination_unavailable"
			}
		case model.DestBeneficiary:
			if b, err := store.GetBeneficiary(ctx, s.DB, user.ID, rule.DestinationID); err == nil {
				pv.DestinationName = b.Name
			} else {
				pv.Status = model.StatusSkipped
				pv.SkipReason = "destination_unavailable"
			}
		default:
			pv.Status = model.StatusSkipped
			pv.SkipReason = "destination_unavailable"
		}
		if pv.Status == "" {
			if requested <= 0 {
				pv.Status = model.StatusSkipped
				pv.SkipReason = "invalid_allocation"
			} else if available < requested {
				pv.Status = model.StatusSkipped
				pv.SkipReason = "insufficient_funds"
			} else {
				pv.Status = "planned"
				pv.AllocatedAmount = requested
				available -= requested
				result.TotalAllocated += requested
			}
		}
		result.TotalRequested += requested
		result.Items = append(result.Items, pv)
	}
	result.AvailableAmount = available
	result.Remainder = base - result.TotalAllocated
	if result.Remainder < 0 {
		result.Remainder = 0
	}
	return result, nil
}

func (s *Service) ListExecutions(ctx context.Context, userID string, limit, offset int) ([]ExecutionView, int64, error) {
	items, total, err := store.ListExecutionsByUser(ctx, s.DB, userID, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "list_executions", err)
	}
	out := make([]ExecutionView, 0, len(items))
	for i := range items {
		view, err := s.executionView(ctx, items[i].ID)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *view)
	}
	return out, total, nil
}

func (s *Service) GetExecution(ctx context.Context, userID, id string) (*ExecutionView, error) {
	e, err := store.GetExecution(ctx, s.DB, userID, id)
	if err != nil {
		return nil, s.storeErr(ctx, "get_execution", err)
	}
	items, err := store.ListExecutionItems(ctx, s.DB, e.ID)
	if err != nil {
		return nil, s.internal(ctx, "get_execution_items", err)
	}
	return &ExecutionView{Execution: e, Items: items}, nil
}

// recomputeExecutionTx recalculates an execution after a transfer settles.
func (s *Service) recomputeExecutionTx(ctx context.Context, q store.Q, executionID string) error {
	e, err := store.GetExecutionByID(ctx, q, executionID)
	if err != nil {
		return err
	}
	items, err := store.ListExecutionItems(ctx, q, executionID)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	var totalRequested, totalAllocated int64
	var pending, skippedOrFailed bool
	for _, it := range items {
		totalRequested += it.RequestedAmount
		totalAllocated += it.AllocatedAmount
		switch it.Status {
		case model.StatusPending, model.StatusProcessing:
			pending = true
		case model.StatusSkipped, model.StatusFailed:
			skippedOrFailed = true
		}
	}
	status := model.StatusSuccessful
	switch {
	case pending:
		status = model.StatusPending
	case totalAllocated == 0 && skippedOrFailed:
		status = model.StatusFailed
	case skippedOrFailed:
		status = model.StatusPartiallyCompleted
	}
	e.Status = status
	e.TotalRequested = totalRequested
	e.TotalAllocated = totalAllocated
	e.Remainder = e.BaseAmount - totalAllocated
	if e.Remainder < 0 {
		e.Remainder = 0
	}
	if pending {
		e.CompletedAt = nil
	} else if e.CompletedAt == nil {
		now := s.now()
		e.CompletedAt = &now
	}
	return store.UpdateExecution(ctx, q, e)
}
