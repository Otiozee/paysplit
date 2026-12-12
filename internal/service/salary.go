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
	"paysplit/internal/provider/payment"
	"paysplit/internal/store"
)

type SalaryAccountView struct {
	Account          *model.SalaryAccount `json:"account"`
	AvailableBalance int64                `json:"availableBalance"`
	LastPayment      *model.SalaryPayment `json:"lastPayment,omitempty"`
}

func (s *Service) paymentProviderErr(ctx context.Context, action string, err error) error {
	pe := payment.AsError(err)
	switch {
	case pe.Code == "validation_error", strings.HasPrefix(pe.Code, "invalid_"), pe.Code == "account_not_found":
		return httpx.BadRequest(pe.Code, pe.Message)
	case pe.Retryable:
		s.log.ErrorContext(ctx, "payment provider retryable error", "action", action, "code", pe.Code, "message", pe.Message)
		return httpx.NewError(503, "payment_provider_unavailable", "The payment provider is temporarily unavailable. Please try again.")
	default:
		s.log.ErrorContext(ctx, "payment provider error", "action", action, "code", pe.Code, "message", pe.Message)
		return httpx.NewError(502, "payment_provider_error", "The payment provider could not complete this request.")
	}
}

func (s *Service) ensurePlatformAccounts(ctx context.Context, q store.Q, currency string) error {
	accounts := []struct {
		code, typ, ownerType string
	}{
		{model.AccountProviderClearing, "asset", "platform"},
		{model.AccountBeneficiaryPayable, "liability", "platform"},
		{model.AccountFeeExpense, "expense", "platform"},
		{model.AccountFeeIncome, "income", "platform"},
	}
	for _, a := range accounts {
		if _, err := store.EnsureAccount(ctx, q, a.code, a.typ, a.ownerType, "", currency); err != nil {
			return err
		}
	}
	return nil
}

// EnsureSalaryAccount provisions the user's dedicated virtual account. It
// requires verified email and approved KYC.
func (s *Service) EnsureSalaryAccount(ctx context.Context, user *model.User, ip string) (*SalaryAccountView, error) {
	if apiErr := s.requireKYC(user); apiErr != nil {
		return nil, apiErr
	}
	existing, err := store.GetSalaryAccountByUser(ctx, s.DB, user.ID)
	if err == nil && existing.Status == model.StatusActive {
		return s.salaryView(ctx, existing)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, s.internal(ctx, "salary_account_lookup", err)
	}
	latest, err := store.GetLatestKYC(ctx, s.DB, user.ID)
	if err != nil {
		return nil, httpx.Forbidden("kyc_required", "Complete identity verification first.")
	}
	idNumber, err := s.box.Decrypt(latest.IDCiphertext)
	if err != nil {
		return nil, s.internal(ctx, "decrypt_identity", err)
	}
	reference := ids.Reference("va")
	va, err := s.pay.CreateVirtualAccount(ctx, payment.VirtualAccountRequest{
		Reference: reference, CustomerName: user.FullName(), CustomerEmail: user.Email,
		Phone: user.Phone, Currency: s.cfg.Currency, AccountName: user.FullName(),
		IDType: latest.IDType, IDNumber: idNumber,
	})
	if err != nil {
		return nil, s.paymentProviderErr(ctx, "create_virtual_account", err)
	}
	now := s.now()
	account := &model.SalaryAccount{
		ID: ids.New(), UserID: user.ID, Provider: s.pay.Name(), ProviderRef: va.ProviderRef,
		Status: model.StatusActive, Currency: s.cfg.Currency, AccountNumber: va.AccountNumber,
		AccountName: va.AccountName, BankName: va.BankName, BankCode: va.BankCode,
		CreatedAt: now, UpdatedAt: now,
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if existing != nil {
			account.ID = existing.ID
			account.CreatedAt = existing.CreatedAt
			if err := store.UpdateSalaryAccount(ctx, tx, account); err != nil {
				return err
			}
		} else if err := store.CreateSalaryAccount(ctx, tx, account); err != nil {
			return err
		}
		if _, err := store.EnsureAccount(ctx, tx, store.SalaryAccountCode(account.ID), "liability", "salary", account.ID, account.Currency); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "salary_account.provisioned", "salary_account", account.ID, ip,
			map[string]string{"provider": account.Provider, "accountNumber": account.AccountNumber})
		s.notify(ctx, tx, user.ID, "salary_account_ready", "Your salary account is ready",
			"Share "+account.BankName+" account "+account.AccountNumber+" with your employer to receive salary.")
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "create_salary_account", err)
	}
	s.mailUser(ctx, user, email.NoticeMessage("Your PaySplit salary account is ready",
		"Your dedicated account is "+account.AccountNumber+" ("+account.BankName+"). Share it with your employer and we will split every salary automatically."), false)
	return s.salaryView(ctx, account)
}

func (s *Service) salaryView(ctx context.Context, account *model.SalaryAccount) (*SalaryAccountView, error) {
	balance, err := store.SalaryBalance(ctx, s.DB, account.ID)
	if err != nil {
		return nil, s.internal(ctx, "salary_balance", err)
	}
	view := &SalaryAccountView{Account: account, AvailableBalance: balance}
	if p, err := store.LatestConfirmedSalaryPayment(ctx, s.DB, account.UserID); err == nil {
		view.LastPayment = p
	}
	return view, nil
}

func (s *Service) GetSalaryAccount(ctx context.Context, userID string) (*SalaryAccountView, error) {
	account, err := store.GetSalaryAccountByUser(ctx, s.DB, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpx.NotFound("salary_account_not_found", "You have not created a salary account yet.")
		}
		return nil, s.internal(ctx, "salary_account_lookup", err)
	}
	return s.salaryView(ctx, account)
}

func (s *Service) ListSalaryPayments(ctx context.Context, userID string, limit, offset int) ([]model.SalaryPayment, int64, error) {
	items, total, err := store.ListSalaryPaymentsByUser(ctx, s.DB, userID, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "list_salary_payments", err)
	}
	return items, total, nil
}

type SalaryConfirmation struct {
	AmountPaid int64
	Fee        int64
	SenderName string
	Source     string
	PaidAt     *int64
}

// ConfirmSalaryPayment is the single idempotent path for crediting a salary.
// It posts the double-entry receipt, records a transaction and then triggers the
// automatic split. Webhooks, admin pay-ins and the simulator all use it.
func (s *Service) ConfirmSalaryPayment(ctx context.Context, paymentID string, c SalaryConfirmation) (*model.SalaryPayment, error) {
	if c.AmountPaid <= 0 {
		return nil, httpx.BadRequest("invalid_amount", "Salary amount must be positive.")
	}
	var result *model.SalaryPayment
	var salaryAccount *model.SalaryAccount
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		p, err := store.GetSalaryPaymentByID(ctx, tx, paymentID)
		if err != nil {
			return err
		}
		if p.Status == model.StatusConfirmed {
			result = p
			return nil
		}
		if p.Status != model.StatusPending && p.Status != model.StatusProcessing {
			return httpx.Conflict("payment_not_confirmable", "This salary payment can no longer be confirmed.")
		}
		account, err := store.GetSalaryAccountByID(ctx, tx, p.SalaryAccountID)
		if err != nil {
			return err
		}
		if account.Status != model.StatusActive {
			return httpx.Conflict("salary_account_inactive", "The salary account is not active.")
		}
		now := s.now()
		p.AmountPaid = c.AmountPaid
		if p.Amount == 0 {
			p.Amount = c.AmountPaid
		}
		p.Fee = c.Fee
		p.Status = model.StatusConfirmed
		p.Source = c.Source
		if c.Source != "" {
			p.Source = c.Source
		}
		if c.SenderName != "" {
			p.SenderName = c.SenderName
		}
		paidAt := now
		if c.PaidAt != nil {
			paidAt = *c.PaidAt
		}
		p.PaidAt = &paidAt
		p.UpdatedAt = now
		if err := store.UpdateSalaryPayment(ctx, tx, p); err != nil {
			return err
		}
		if err := s.ensurePlatformAccounts(ctx, tx, p.Currency); err != nil {
			return err
		}
		txRecord := &model.Transaction{
			ID: ids.New(), Reference: ids.Reference("sal"), UserID: p.UserID, Type: model.TxSalaryReceipt,
			Status: model.StatusSuccessful, Amount: c.AmountPaid, Fee: c.Fee, Currency: p.Currency,
			Source: p.Source, Destination: account.AccountNumber, DestinationType: "salary_account",
			DestinationID: account.ID, Description: "Salary received", Provider: p.Provider,
			ProviderRef: p.ProviderRef, SalaryPaymentID: p.ID, CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
			Metadata: mustJSON(map[string]string{"senderName": p.SenderName}),
		}
		if err := store.CreateTransaction(ctx, tx, txRecord); err != nil {
			return err
		}
		if err := store.PostEntries(ctx, tx, txRecord.ID, p.Currency, []store.EntryInput{
			{AccountCode: model.AccountProviderClearing, Direction: store.Debit, Amount: c.AmountPaid},
			{AccountCode: store.SalaryAccountCode(account.ID), Direction: store.Credit, Amount: c.AmountPaid},
		}); err != nil {
			return err
		}
		s.audit(ctx, tx, "system", "system", "salary.confirmed", "salary_payment", p.ID, "",
			map[string]any{"amount": c.AmountPaid, "source": p.Source})
		s.notify(ctx, tx, p.UserID, "salary_received", "Salary received",
			money.Format(c.AmountPaid, p.Currency)+" was credited to your salary account. Splitting now.")
		result = p
		salaryAccount = account
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "confirm_salary", err)
	}
	if salaryAccount != nil && result != nil && result.AmountPaid > 0 {
		if user, err := store.GetUserByID(ctx, s.DB, result.UserID); err == nil {
			s.mailUser(ctx, user, email.NoticeMessage("Salary received",
				money.Format(result.AmountPaid, result.Currency)+" has been credited to your PaySplit salary account."), false)
		}
		if _, err := s.RunAutomaticSplit(ctx, result.ID); err != nil {
			s.log.ErrorContext(ctx, "automatic split failed; scheduler will retry", "paymentId", result.ID, "error", err)
		}
	}
	return result, nil
}

// RecordVirtualAccountCredit turns a provider virtual-account credit event into a
// confirmed salary payment. Unknown accounts are ignored.
func (s *Service) RecordVirtualAccountCredit(ctx context.Context, provider, accountNumber, providerRef, senderName string, amount int64, paidAt *int64) (*model.SalaryPayment, error) {
	if amount <= 0 || providerRef == "" {
		return nil, httpx.BadRequest("invalid_credit", "Invalid salary credit event.")
	}
	account, err := store.GetSalaryAccountByAccountNumber(ctx, s.DB, provider, accountNumber)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpx.NotFound("salary_account_not_found", "No salary account matches this credit.")
		}
		return nil, s.internal(ctx, "virtual_credit_lookup", err)
	}
	existing, err := store.GetSalaryPaymentByProviderRef(ctx, s.DB, provider, providerRef)
	if err == nil && existing.Status == model.StatusConfirmed {
		return existing, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, s.internal(ctx, "virtual_credit_payment_lookup", err)
	}
	if existing == nil {
		now := s.now()
		p := &model.SalaryPayment{
			ID: ids.New(), UserID: account.UserID, SalaryAccountID: account.ID, Provider: provider,
			ProviderRef: providerRef, Amount: amount, AmountPaid: 0, Currency: account.Currency,
			Status: model.StatusPending, Source: "virtual_account", SenderName: senderName,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := store.CreateSalaryPayment(ctx, s.DB, p); err != nil {
			if !store.IsUniqueViolation(err) {
				return nil, s.internal(ctx, "virtual_credit_create_payment", err)
			}
			p, err = store.GetSalaryPaymentByProviderRef(ctx, s.DB, provider, providerRef)
			if err != nil {
				return nil, s.internal(ctx, "virtual_credit_reload", err)
			}
		}
		existing = p
	}
	return s.ConfirmSalaryPayment(ctx, existing.ID, SalaryConfirmation{
		AmountPaid: amount, SenderName: senderName, Source: "virtual_account", PaidAt: paidAt,
	})
}

func (s *Service) providerName() string { return s.pay.Name() }

func (s *Service) providerAccountDetails(ctx context.Context, accountID string) (*model.SalaryAccount, error) {
	return store.GetSalaryAccountByID(ctx, s.DB, accountID)
}
