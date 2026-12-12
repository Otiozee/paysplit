package service

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/store"
)

type webhookEnvelope struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Event     string          `json:"event"`
	EventType string          `json:"eventType"`
	Data      json.RawMessage `json:"data"`
}

func (e webhookEnvelope) eventType() string {
	for _, v := range []string{e.Type, e.Event, e.EventType} {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return "unknown"
}

func (e webhookEnvelope) eventID() string {
	if strings.TrimSpace(e.ID) != "" {
		return strings.TrimSpace(e.ID)
	}
	return ids.New()
}

// ProcessPaymentWebhook verifies and applies a HePaid webhook. It is idempotent
// by provider event ID.
func (s *Service) ProcessPaymentWebhook(ctx context.Context, header string, body []byte) error {
	if err := s.pay.VerifyWebhook(header, body); err != nil {
		s.log.WarnContext(ctx, "payment webhook signature rejected", "error", err)
		return err
	}
	var env webhookEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return err
	}
	eventID := env.eventID()
	inserted, err := store.CreateWebhookEvent(ctx, s.DB, &model.WebhookEvent{
		ID: eventID, Provider: s.pay.Name(), Type: env.eventType(), Payload: string(body), CreatedAt: s.now(),
	})
	if err != nil {
		return err
	}
	if !inserted {
		return nil
	}
	if err := s.applyPaymentEvent(ctx, env.eventType(), env.Data); err != nil {
		s.log.ErrorContext(ctx, "payment webhook processing failed", "eventId", eventID, "type", env.eventType(), "error", err)
		return err
	}
	_ = store.MarkWebhookProcessed(ctx, s.DB, eventID, s.now())
	return nil
}

type payEventData struct {
	Transaction struct {
		ID        string            `json:"id"`
		Reference string            `json:"reference"`
		Status    string            `json:"status"`
		Amount    int64             `json:"amount"`
		Fee       int64             `json:"fee"`
		Currency  string            `json:"currency"`
		PaidAt    string            `json:"paidAt"`
		Metadata  map[string]string `json:"metadata"`
		Customer  struct {
			Name string `json:"name"`
		} `json:"customer"`
	} `json:"transaction"`
	Account struct {
		ID            string `json:"id"`
		Reference     string `json:"reference"`
		AccountNumber string `json:"accountNumber"`
	} `json:"account"`
	ID            string            `json:"id"`
	Reference     string            `json:"reference"`
	Status        string            `json:"status"`
	Amount        int64             `json:"amount"`
	Fee           int64             `json:"fee"`
	Currency      string            `json:"currency"`
	Metadata      map[string]string `json:"metadata"`
	AccountNumber string            `json:"accountNumber"`
	SenderName    string            `json:"senderName"`
}

func (s *Service) applyPaymentEvent(ctx context.Context, eventType string, raw json.RawMessage) error {
	switch eventType {
	case "ping":
		return nil
	case "virtual_account.credited", "wallet.credited":
		var d payEventData
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		ref := firstNonEmpty(d.Transaction.Reference, d.Transaction.ID, d.Reference, d.ID)
		if ref == "" {
			return errors.New("missing transaction reference")
		}
		accountNumber := firstNonEmpty(d.Account.AccountNumber, d.AccountNumber)
		if accountNumber == "" {
			return errors.New("missing virtual account number")
		}
		amount := d.Transaction.Amount
		if amount == 0 {
			amount = d.Amount
		}
		sender := firstNonEmpty(d.SenderName, d.Transaction.Customer.Name)
		paidAt := parseProviderTime(d.Transaction.PaidAt)
		if _, err := s.RecordVirtualAccountCredit(ctx, s.pay.Name(), accountNumber, ref, sender, amount, paidAt); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				s.log.WarnContext(ctx, "virtual account credit for unknown account", "accountNumber", accountNumber, "ref", ref)
				return nil
			}
			return err
		}
		return nil
	case "payment.succeeded":
		var d payEventData
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		ref := firstNonEmpty(d.Transaction.Reference, d.Reference, d.ID)
		meta := d.Transaction.Metadata
		if meta == nil {
			meta = d.Metadata
		}
		amount := d.Transaction.Amount
		if amount == 0 {
			amount = d.Amount
		}
		return s.confirmPayInByReference(ctx, ref, amount, meta)
	case "payment.failed":
		var d payEventData
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		return s.failPayInByReference(ctx, firstNonEmpty(d.Transaction.Reference, d.Reference, d.ID))
	case "transfer.succeeded":
		var d transferEventData
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		return s.ApplyTransferUpdate(ctx, d.reference(), model.StatusSuccessful, "")
	case "transfer.failed":
		var d transferEventData
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		return s.ApplyTransferUpdate(ctx, d.reference(), model.StatusFailed, d.reason())
	case "transfer.reversed":
		var d transferEventData
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		return s.ApplyTransferUpdate(ctx, d.reference(), model.StatusReversed, d.reason())
	default:
		s.log.InfoContext(ctx, "ignored payment webhook event", "type", eventType)
		return nil
	}
}

type transferEventData struct {
	Transfer struct {
		Reference string `json:"reference"`
		Status    string `json:"status"`
		Reason    string `json:"reason"`
	} `json:"transfer"`
	Reference string `json:"reference"`
	Reason    string `json:"reason"`
}

func (d transferEventData) reference() string {
	return firstNonEmpty(d.Transfer.Reference, d.Reference)
}

func (d transferEventData) reason() string {
	return firstNonEmpty(d.Transfer.Reason, d.Reason)
}

func (s *Service) confirmPayInByReference(ctx context.Context, ref string, amount int64, meta map[string]string) error {
	if ref == "" {
		return nil
	}
	paymentRecord, err := store.GetSalaryPaymentByProviderRef(ctx, s.DB, s.pay.Name(), ref)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if paymentRecord.Status == model.StatusConfirmed {
		return nil
	}
	paid := amount
	if paid <= 0 {
		paid = paymentRecord.Amount
	}
	confirmed, err := s.ConfirmSalaryPayment(ctx, paymentRecord.ID, SalaryConfirmation{
		AmountPaid: paid, Source: firstNonEmpty(paymentRecord.Source, "admin_payin"), SenderName: "HePaid pay-in",
	})
	if err != nil {
		return err
	}
	runID := paymentRecord.AdminRunID
	if meta != nil && meta["adminRunId"] != "" {
		runID = meta["adminRunId"]
	}
	if runID == "" {
		return nil
	}
	run, err := store.GetAdminRun(ctx, s.DB, runID)
	if err != nil {
		return nil
	}
	run.Status = "confirmed"
	run.SalaryPaymentID = confirmed.ID
	run.Result = "confirmed"
	if exec, err := store.GetExecutionByPayment(ctx, s.DB, confirmed.ID, "automatic"); err == nil {
		run.ExecutionID = exec.ID
		run.Status = "completed"
		run.Result = exec.Status
	}
	run.UpdatedAt = s.now()
	return store.UpdateAdminRun(ctx, s.DB, run)
}

func (s *Service) failPayInByReference(ctx context.Context, ref string) error {
	if ref == "" {
		return nil
	}
	paymentRecord, err := store.GetSalaryPaymentByProviderRef(ctx, s.DB, s.pay.Name(), ref)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if paymentRecord.Status == model.StatusConfirmed {
		return nil
	}
	paymentRecord.Status = model.StatusFailed
	paymentRecord.UpdatedAt = s.now()
	return store.UpdateSalaryPayment(ctx, s.DB, paymentRecord)
}

// ProcessKYCWebhook applies an asynchronous Dojah KYC decision.
func (s *Service) ProcessKYCWebhook(ctx context.Context, header string, body []byte) error {
	if secret := strings.TrimSpace(s.cfg.KYCWebhookSecret); secret != "" {
		sig := strings.TrimSpace(header)
		if subtle.ConstantTimeCompare([]byte(sig), []byte(secret)) != 1 {
			return errWebhookUnauthorized
		}
	}
	var payload struct {
		Reference   string `json:"reference"`
		ProviderRef string `json:"providerReference"`
		Status      string `json:"status"`
		Reason      string `json:"reason"`
		Data        struct {
			Reference   string `json:"reference"`
			ProviderRef string `json:"providerReference"`
			Status      string `json:"status"`
			Reason      string `json:"reason"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	ref := firstNonEmpty(payload.Reference, payload.ProviderRef, payload.Data.Reference, payload.Data.ProviderRef)
	status := firstNonEmpty(payload.Status, payload.Data.Status)
	reason := firstNonEmpty(payload.Reason, payload.Data.Reason)
	if ref == "" {
		return errors.New("missing KYC reference")
	}
	verification, err := store.GetKYCByProviderRef(ctx, s.DB, s.kyc.Name(), ref)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	normalized := model.KYCApproved
	switch strings.ToLower(status) {
	case "approved", "successful", "success", "verified":
		normalized = model.KYCApproved
	case "rejected", "failed", "declined":
		normalized = model.KYCRejected
	case "pending", "in_review", "processing":
		normalized = model.KYCPendingReview
	default:
		return nil
	}
	now := s.now()
	verification.Status = normalized
	verification.Reason = reason
	if normalized == model.KYCApproved {
		verification.NextStep = "ready"
	} else {
		verification.NextStep = "contact_support"
	}
	verification.UpdatedAt = now
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.UpdateKYC(ctx, tx, verification); err != nil {
			return err
		}
		return store.SetKYCStatus(ctx, tx, verification.UserID, normalized, now)
	})
}

var errWebhookUnauthorized = errors.New("webhook signature rejected")

func parseProviderTime(raw string) *int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			ms := t.UTC().UnixMilli()
			return &ms
		}
	}
	return nil
}
