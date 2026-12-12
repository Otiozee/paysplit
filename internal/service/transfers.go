package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/money"
	"paysplit/internal/provider/email"
	"paysplit/internal/provider/payment"
	"paysplit/internal/store"
)

func (s *Service) recordTransferAttempt(ctx context.Context, id, providerRef, status, reason, payload string, fee int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		t, err := store.GetTransferByID(ctx, tx, id)
		if err != nil {
			return err
		}
		now := s.now()
		t.Attempts++
		t.LastAttemptAt = &now
		t.UpdatedAt = now
		if providerRef != "" {
			t.ProviderRef = providerRef
		}
		// Terminal statuses are applied by the settlement routines (which also
		// post ledger effects); here we only track in-flight state.
		if status == model.StatusPending || status == model.StatusProcessing {
			t.Status = status
		}
		if reason != "" {
			t.FailureReason = reason
		}
		if payload != "" {
			t.ProviderPayload = payload
		}
		if fee > 0 {
			t.Fee = fee
		}
		return store.UpdateTransfer(ctx, tx, t)
	})
}

// DispatchTransfer calls the provider for a pending transfer. Transport failures
// leave the transfer pending so the scheduler can retry with the same
// idempotency key; explicit provider rejections settle it as failed.
func (s *Service) DispatchTransfer(ctx context.Context, id string) (*model.Transfer, error) {
	t, err := store.GetTransferByID(ctx, s.DB, id)
	if err != nil {
		return nil, s.storeErr(ctx, "dispatch_transfer_lookup", err)
	}
	if t.Status != model.StatusPending && t.Status != model.StatusProcessing {
		return t, nil
	}
	reference := t.IdempotencyKey
	if reference == "" {
		reference = t.ProviderRef
	}
	result, perr := s.pay.InitiateTransfer(ctx, payment.TransferRequest{
		Reference: reference, IdempotencyKey: reference, Amount: t.Amount, Currency: t.Currency,
		Narration: t.Narration, BankCode: t.RecipientBankCode, AccountNumber: t.RecipientAccountNumber,
		AccountName: t.RecipientAccountName,
	})
	if perr != nil {
		pe := payment.AsError(perr)
		if pe.Retryable {
			_ = s.recordTransferAttempt(ctx, t.ID, "", "", pe.Message, "", 0)
			return t, perr
		}
		if err := s.settleTransferFailure(ctx, t.ID, pe.Message); err != nil {
			return nil, err
		}
		return store.GetTransferByID(ctx, s.DB, t.ID)
	}
	payload := ""
	if len(result.Raw) > 0 {
		payload = string(result.Raw)
	}
	status := result.Status
	if status == "" {
		status = model.StatusPending
	}
	if err := s.recordTransferAttempt(ctx, t.ID, result.ProviderRef, status, result.FailureReason, payload, result.Fee); err != nil {
		return nil, s.internal(ctx, "record_transfer_attempt", err)
	}
	switch status {
	case model.StatusSuccessful:
		if err := s.settleTransferSuccess(ctx, t.ID, result); err != nil {
			return nil, err
		}
	case model.StatusFailed:
		if err := s.settleTransferFailure(ctx, t.ID, result.FailureReason); err != nil {
			return nil, err
		}
	case model.StatusReversed:
		if err := s.settleTransferReversed(ctx, t.ID, result.FailureReason); err != nil {
			return nil, err
		}
	}
	return store.GetTransferByID(ctx, s.DB, t.ID)
}

func (s *Service) settleTransferSuccess(ctx context.Context, id string, result *payment.TransferResult) error {
	var notifyUser string
	var notifyAmount int64
	var currency, beneficiaryName string
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		t, err := store.GetTransferByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.Status == model.StatusSuccessful {
			notifyUser = ""
			return nil
		}
		if t.Status == model.StatusFailed || t.Status == model.StatusReversed {
			return nil
		}
		now := s.now()
		fee := t.Fee
		if result != nil && result.Fee > 0 {
			fee = result.Fee
		}
		t.Status = model.StatusSuccessful
		t.Fee = fee
		t.FailureReason = ""
		t.CompletedAt = &now
		t.UpdatedAt = now
		if result != nil && result.ProviderRef != "" {
			t.ProviderRef = result.ProviderRef
		}
		if result != nil && len(result.Raw) > 0 {
			t.ProviderPayload = string(result.Raw)
		}
		if err := store.UpdateTransfer(ctx, tx, t); err != nil {
			return err
		}
		txRecord, err := store.GetTransactionByID(ctx, tx, t.TransactionID)
		if err != nil {
			return err
		}
		txRecord.Status = model.StatusSuccessful
		txRecord.Fee = fee
		txRecord.CompletedAt = &now
		txRecord.UpdatedAt = now
		if err := store.UpdateTransaction(ctx, tx, txRecord); err != nil {
			return err
		}
		if err := s.ensurePlatformAccounts(ctx, tx, t.Currency); err != nil {
			return err
		}
		entries := []store.EntryInput{
			{AccountCode: model.AccountBeneficiaryPayable, Direction: store.Debit, Amount: t.Amount},
		}
		totalCredit := t.Amount
		if fee > 0 {
			entries = append(entries, store.EntryInput{AccountCode: model.AccountFeeExpense, Direction: store.Debit, Amount: fee})
			totalCredit += fee
		}
		entries = append(entries, store.EntryInput{AccountCode: model.AccountProviderClearing, Direction: store.Credit, Amount: totalCredit})
		if err := store.PostEntries(ctx, tx, t.TransactionID, t.Currency, entries); err != nil {
			return err
		}
		if t.ExecutionItemID != "" {
			item, err := store.GetExecutionItem(ctx, tx, t.ExecutionItemID)
			if err == nil {
				item.Status = model.StatusSuccessful
				item.ProviderRef = t.ProviderRef
				if err := store.UpdateExecutionItem(ctx, tx, item); err != nil {
					return err
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if t.ExecutionID != "" {
			if err := s.recomputeExecutionTx(ctx, tx, t.ExecutionID); err != nil {
				return err
			}
		}
		s.audit(ctx, tx, "system", "system", "transfer.succeeded", "transfer", t.ID, "",
			map[string]any{"amount": t.Amount, "fee": fee})
		notifyUser = t.UserID
		notifyAmount = t.Amount
		currency = t.Currency
		beneficiaryName = t.RecipientAccountName
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "settle_transfer_success", err)
	}
	if notifyUser != "" {
		s.notify(ctx, s.DB, notifyUser, "transfer_successful", "Split transfer completed",
			money.Format(notifyAmount, currency)+" was sent to "+beneficiaryName+".")
	}
	return nil
}

func (s *Service) settleTransferFailure(ctx context.Context, id, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "The beneficiary bank rejected the transfer."
	}
	var userID string
	var amount int64
	var currency, beneficiaryName string
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		t, err := store.GetTransferByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.Status == model.StatusFailed || t.Status == model.StatusReversed || t.Status == model.StatusSuccessful {
			return nil
		}
		account, err := store.GetSalaryAccountByUser(ctx, tx, t.UserID)
		if err != nil {
			return err
		}
		now := s.now()
		t.Status = model.StatusFailed
		t.FailureReason = reason
		t.CompletedAt = &now
		t.UpdatedAt = now
		if err := store.UpdateTransfer(ctx, tx, t); err != nil {
			return err
		}
		original, err := store.GetTransactionByID(ctx, tx, t.TransactionID)
		if err != nil {
			return err
		}
		original.Status = model.StatusFailed
		original.CompletedAt = &now
		original.UpdatedAt = now
		if err := store.UpdateTransaction(ctx, tx, original); err != nil {
			return err
		}
		reversal := &model.Transaction{
			ID: ids.New(), Reference: ids.Reference("rev"), UserID: t.UserID, Type: model.TxTransferReversal,
			Status: model.StatusSuccessful, Amount: t.Amount, Currency: t.Currency,
			Source: "beneficiary_payable", Destination: "salary_account", DestinationType: "salary_account",
			DestinationID: account.ID, Description: "Refund for failed transfer to " + t.RecipientAccountName,
			Provider: "internal", ReversedTransactionID: original.ID, ExecutionID: t.ExecutionID,
			ExecutionItemID: t.ExecutionItemID, CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
		}
		if err := store.CreateTransaction(ctx, tx, reversal); err != nil {
			return err
		}
		if err := store.PostEntries(ctx, tx, reversal.ID, t.Currency, []store.EntryInput{
			{AccountCode: model.AccountBeneficiaryPayable, Direction: store.Debit, Amount: t.Amount},
			{AccountCode: store.SalaryAccountCode(account.ID), Direction: store.Credit, Amount: t.Amount},
		}); err != nil {
			return err
		}
		if t.ExecutionItemID != "" {
			item, err := store.GetExecutionItem(ctx, tx, t.ExecutionItemID)
			if err == nil {
				item.Status = model.StatusFailed
				item.AllocatedAmount = 0
				item.SkipReason = reason
				item.ProviderRef = t.ProviderRef
				if err := store.UpdateExecutionItem(ctx, tx, item); err != nil {
					return err
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if t.ExecutionID != "" {
			if err := s.recomputeExecutionTx(ctx, tx, t.ExecutionID); err != nil {
				return err
			}
		}
		s.audit(ctx, tx, "system", "system", "transfer.failed", "transfer", t.ID, "",
			map[string]any{"amount": t.Amount, "reason": reason})
		userID = t.UserID
		amount = t.Amount
		currency = t.Currency
		beneficiaryName = t.RecipientAccountName
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "settle_transfer_failure", err)
	}
	if userID != "" {
		s.notify(ctx, s.DB, userID, "transfer_failed", "Split transfer failed",
			money.Format(amount, currency)+" to "+beneficiaryName+" failed: "+reason+" The funds were returned to your salary account.")
		if user, err := store.GetUserByID(ctx, s.DB, userID); err == nil {
			s.mailUser(ctx, user, email.NoticeMessage("A split transfer failed",
				money.Format(amount, currency)+" to "+beneficiaryName+" could not be completed. The funds have been returned to your salary account. Reason: "+reason), false)
		}
	}
	return nil
}

// settleTransferReversed handles a provider reversal. If the payout had already
// succeeded, funds are pulled back to the salary account.
func (s *Service) settleTransferReversed(ctx context.Context, id, reason string) error {
	t, err := store.GetTransferByID(ctx, s.DB, id)
	if err != nil {
		return s.storeErr(ctx, "settle_reversed_lookup", err)
	}
	if t.Status == model.StatusReversed {
		return nil
	}
	if t.Status != model.StatusSuccessful {
		return s.settleTransferFailure(ctx, id, firstNonEmpty(reason, "The provider reversed the transfer."))
	}
	if strings.TrimSpace(reason) == "" {
		reason = "The provider reversed the transfer."
	}
	var userID string
	var amount int64
	var currency, beneficiaryName string
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		tr, err := store.GetTransferByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if tr.Status != model.StatusSuccessful {
			return nil
		}
		account, err := store.GetSalaryAccountByUser(ctx, tx, tr.UserID)
		if err != nil {
			return err
		}
		now := s.now()
		tr.Status = model.StatusReversed
		tr.FailureReason = reason
		tr.UpdatedAt = now
		if err := store.UpdateTransfer(ctx, tx, tr); err != nil {
			return err
		}
		original, err := store.GetTransactionByID(ctx, tx, tr.TransactionID)
		if err != nil {
			return err
		}
		original.Status = model.StatusReversed
		original.UpdatedAt = now
		if err := store.UpdateTransaction(ctx, tx, original); err != nil {
			return err
		}
		reversal := &model.Transaction{
			ID: ids.New(), Reference: ids.Reference("rev"), UserID: tr.UserID, Type: model.TxTransferReversal,
			Status: model.StatusSuccessful, Amount: tr.Amount, Currency: tr.Currency,
			Source: "provider_clearing", Destination: "salary_account", DestinationType: "salary_account",
			DestinationID: account.ID, Description: "Reversal of transfer to " + tr.RecipientAccountName,
			Provider: tr.Provider, ReversedTransactionID: original.ID, ExecutionID: tr.ExecutionID,
			ExecutionItemID: tr.ExecutionItemID, CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
		}
		if err := store.CreateTransaction(ctx, tx, reversal); err != nil {
			return err
		}
		if err := store.PostEntries(ctx, tx, reversal.ID, tr.Currency, []store.EntryInput{
			{AccountCode: model.AccountProviderClearing, Direction: store.Debit, Amount: tr.Amount},
			{AccountCode: store.SalaryAccountCode(account.ID), Direction: store.Credit, Amount: tr.Amount},
		}); err != nil {
			return err
		}
		if tr.ExecutionItemID != "" {
			item, err := store.GetExecutionItem(ctx, tx, tr.ExecutionItemID)
			if err == nil {
				item.Status = model.StatusFailed
				item.AllocatedAmount = 0
				item.SkipReason = reason
				if err := store.UpdateExecutionItem(ctx, tx, item); err != nil {
					return err
				}
			}
		}
		if tr.ExecutionID != "" {
			if err := s.recomputeExecutionTx(ctx, tx, tr.ExecutionID); err != nil {
				return err
			}
		}
		s.audit(ctx, tx, "system", "system", "transfer.reversed", "transfer", tr.ID, "",
			map[string]any{"amount": tr.Amount, "reason": reason})
		userID = tr.UserID
		amount = tr.Amount
		currency = tr.Currency
		beneficiaryName = tr.RecipientAccountName
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "settle_transfer_reversed", err)
	}
	if userID != "" {
		s.notify(ctx, s.DB, userID, "transfer_reversed", "Split transfer reversed",
			money.Format(amount, currency)+" to "+beneficiaryName+" was reversed by the provider. The funds were returned to your salary account.")
	}
	return nil
}

// ApplyTransferUpdate is used by webhooks when the provider pushes a status.
func (s *Service) ApplyTransferUpdate(ctx context.Context, providerRef, status, reason string) error {
	t, err := store.GetTransferByProviderRef(ctx, s.DB, s.pay.Name(), providerRef)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		t, err = store.GetTransferByIdempotencyKey(ctx, s.DB, providerRef)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
	}
	switch payment.NormalizeStatus(status) {
	case model.StatusSuccessful:
		return s.settleTransferSuccess(ctx, t.ID, &payment.TransferResult{ProviderRef: providerRef, Status: model.StatusSuccessful})
	case model.StatusFailed:
		return s.settleTransferFailure(ctx, t.ID, firstNonEmpty(reason, "The beneficiary bank rejected the transfer."))
	case model.StatusReversed:
		return s.settleTransferReversed(ctx, t.ID, reason)
	default:
		return s.recordTransferAttempt(ctx, t.ID, providerRef, payment.NormalizeStatus(status), reason, "", 0)
	}
}

// ReconcileTransfers asks the provider about every unsettled transfer.
func (s *Service) ReconcileTransfers(ctx context.Context, limit int) (int, error) {
	transfers, err := store.ListUnsettledTransfers(ctx, s.DB, limit)
	if err != nil {
		return 0, s.internal(ctx, "reconcile_list", err)
	}
	processed := 0
	for _, t := range transfers {
		processed++
		if t.Attempts == 0 {
			if _, err := s.DispatchTransfer(ctx, t.ID); err != nil {
				s.log.WarnContext(ctx, "reconcile dispatch failed", "transferId", t.ID, "error", err)
			}
			continue
		}
		result, err := s.pay.GetTransfer(ctx, t.ProviderRef)
		if err != nil {
			pe := payment.AsError(err)
			if pe.Retryable || pe.Code == "not_found" || pe.Code == "account_not_found" {
				s.log.WarnContext(ctx, "reconcile provider lookup failed", "transferId", t.ID, "error", pe.Message)
				continue
			}
			if err := s.settleTransferFailure(ctx, t.ID, pe.Message); err != nil {
				s.log.WarnContext(ctx, "reconcile settle failed", "transferId", t.ID, "error", err)
			}
			continue
		}
		switch result.Status {
		case model.StatusSuccessful:
			if err := s.settleTransferSuccess(ctx, t.ID, result); err != nil {
				s.log.WarnContext(ctx, "reconcile success settle failed", "transferId", t.ID, "error", err)
			}
		case model.StatusFailed:
			if err := s.settleTransferFailure(ctx, t.ID, result.FailureReason); err != nil {
				s.log.WarnContext(ctx, "reconcile failure settle failed", "transferId", t.ID, "error", err)
			}
		case model.StatusReversed:
			if err := s.settleTransferReversed(ctx, t.ID, result.FailureReason); err != nil {
				s.log.WarnContext(ctx, "reconcile reversal settle failed", "transferId", t.ID, "error", err)
			}
		default:
			_ = s.recordTransferAttempt(ctx, t.ID, "", model.StatusProcessing, "", "", result.Fee)
		}
	}
	return processed, nil
}

func (s *Service) GetTransfer(ctx context.Context, userID, id string) (*model.Transfer, error) {
	t, err := store.GetTransferForUser(ctx, s.DB, userID, id)
	if err != nil {
		return nil, s.storeErr(ctx, "get_transfer", err)
	}
	return t, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
