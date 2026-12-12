// Package payment abstracts the money-movement provider. HePaid is the default
// integration; the sandbox implementation keeps the platform fully runnable
// without live credentials and exercises the same code paths.
package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"paysplit/internal/model"
)

type VirtualAccountRequest struct {
	Reference     string
	CustomerName  string
	CustomerEmail string
	Phone         string
	Currency      string
	AccountName   string
	IDType        string
	IDNumber      string
}

type VirtualAccount struct {
	ProviderRef   string
	Reference     string
	Status        string
	AccountNumber string
	AccountName   string
	BankName      string
	BankCode      string
}

type AccountResolution struct {
	AccountNumber string
	AccountName   string
	BankCode      string
}

type Bank struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type TransferRequest struct {
	Reference      string
	IdempotencyKey string
	Amount         int64
	Currency       string
	Narration      string
	BankCode       string
	AccountNumber  string
	AccountName    string
}

type TransferResult struct {
	ProviderRef   string
	Status        string
	FailureReason string
	Amount        int64
	Fee           int64
	Raw           json.RawMessage
}

type PayInRequest struct {
	Reference      string
	IdempotencyKey string
	Amount         int64
	Currency       string
	CustomerName   string
	CustomerEmail  string
	Description    string
	CallbackURL    string
	Metadata       map[string]string
}

type PayInResult struct {
	ProviderRef string
	Reference   string
	CheckoutURL string
	Status      string
	Raw         json.RawMessage
}

type PayInStatus struct {
	ProviderRef string
	Reference   string
	Status      string
	Amount      int64
	Fee         int64
	Raw         json.RawMessage
}

// Provider is the payment boundary. All methods must be safe to retry with the
// same idempotency key.
type Provider interface {
	Name() string
	CreateVirtualAccount(ctx context.Context, req VirtualAccountRequest) (*VirtualAccount, error)
	ResolveAccount(ctx context.Context, bankCode, accountNumber string) (*AccountResolution, error)
	ListBanks(ctx context.Context, currency string) ([]Bank, error)
	InitiateTransfer(ctx context.Context, req TransferRequest) (*TransferResult, error)
	GetTransfer(ctx context.Context, reference string) (*TransferResult, error)
	CreatePayIn(ctx context.Context, req PayInRequest) (*PayInResult, error)
	GetPayIn(ctx context.Context, reference string) (*PayInStatus, error)
	VerifyWebhook(header string, body []byte) error
}

// Error is a provider failure with a retry hint.
type Error struct {
	Code      string
	Message   string
	Status    int
	Retryable bool
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Code
}

func AsError(err error) *Error {
	if e, ok := err.(*Error); ok {
		return e
	}
	return &Error{Code: "provider_error", Message: err.Error()}
}

// NormalizeStatus maps provider status strings onto platform statuses.
func NormalizeStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pending", "queued", "initiated", "new":
		return model.StatusPending
	case "processing", "in_progress", "inprogress":
		return model.StatusProcessing
	case "succeeded", "successful", "success", "completed", "paid":
		return model.StatusSuccessful
	case "failed", "failure", "declined":
		return model.StatusFailed
	case "reversed", "refunded":
		return model.StatusReversed
	case "":
		return model.StatusPending
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}
