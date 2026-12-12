package payment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"paysplit/internal/model"
	"paysplit/internal/secret"
)

// Sandbox is a deterministic, in-process payments provider. Account numbers are
// derived from references, and the last digit of a beneficiary account selects
// the transfer outcome: 0 = pending then settled, 9 = failure, anything else =
// immediate success. This lets tests drive every state without a network.
type Sandbox struct {
	webhookSecret string
}

func NewSandbox(webhookSecret string) *Sandbox { return &Sandbox{webhookSecret: webhookSecret} }

func (s *Sandbox) Name() string { return "sandbox" }

func shortHash(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}

func sandboxAccount(reference string) string {
	h := shortHash(reference)
	digits := make([]byte, 8)
	for i := 0; i < 8; i++ {
		b, _ := hex.DecodeString(h[i*2 : i*2+2])
		digits[i] = '0' + (b[0] % 10)
	}
	return "90" + string(digits)
}

func (s *Sandbox) CreateVirtualAccount(_ context.Context, req VirtualAccountRequest) (*VirtualAccount, error) {
	if req.CustomerName == "" || req.IDNumber == "" {
		return nil, &Error{Code: "validation_error", Message: "customer name and identity number are required"}
	}
	return &VirtualAccount{
		ProviderRef:   "sbx_va_" + shortHash(req.Reference)[:16],
		Reference:     req.Reference,
		Status:        model.StatusActive,
		AccountNumber: sandboxAccount(req.Reference),
		AccountName:   req.AccountName,
		BankName:      "PaySplit Sandbox Bank",
		BankCode:      "999",
	}, nil
}

func (s *Sandbox) ResolveAccount(_ context.Context, bankCode, accountNumber string) (*AccountResolution, error) {
	accountNumber = strings.TrimSpace(accountNumber)
	if len(accountNumber) != 10 || !allDigits(accountNumber) {
		return nil, &Error{Code: "invalid_account", Message: "account number must be 10 digits"}
	}
	if strings.HasPrefix(accountNumber, "000") {
		return nil, &Error{Code: "account_not_found", Message: "no account found"}
	}
	last4 := accountNumber[len(accountNumber)-4:]
	return &AccountResolution{
		AccountNumber: accountNumber,
		AccountName:   "SANDBOX " + last4,
		BankCode:      bankCode,
	}, nil
}

func (s *Sandbox) ListBanks(_ context.Context, currency string) ([]Bank, error) {
	return []Bank{
		{Code: "999", Name: "PaySplit Sandbox Bank"},
		{Code: "044", Name: "Access Bank"},
		{Code: "058", Name: "Guaranty Trust Bank"},
		{Code: "057", Name: "Zenith Bank"},
		{Code: "033", Name: "United Bank for Africa"},
		{Code: "011", Name: "First Bank of Nigeria"},
		{Code: "50211", Name: "Kuda Bank"},
		{Code: "50515", Name: "Moniepoint MFB"},
		{Code: "999992", Name: "OPay Digital Services"},
	}, nil
}

func sandboxOutcome(accountNumber string) string {
	switch {
	case strings.HasSuffix(accountNumber, "9"):
		return "failed"
	case strings.HasSuffix(accountNumber, "0"):
		return "pending"
	default:
		return "successful"
	}
}

func providerRefForOutcome(reference, outcome string) string {
	switch outcome {
	case "failed":
		return reference + "#f"
	case "pending":
		return reference + "#p"
	default:
		return reference + "#s"
	}
}

func (s *Sandbox) InitiateTransfer(_ context.Context, req TransferRequest) (*TransferResult, error) {
	outcome := sandboxOutcome(req.AccountNumber)
	status := model.StatusSuccessful
	switch outcome {
	case "failed":
		status = model.StatusFailed
	case "pending":
		status = model.StatusPending
	}
	return &TransferResult{
		ProviderRef: providerRefForOutcome(req.Reference, outcome),
		Status:      status,
		Amount:      req.Amount,
		FailureReason: func() string {
			if status == model.StatusFailed {
				return "Sandbox: simulated beneficiary bank rejection"
			}
			return ""
		}(),
	}, nil
}

func (s *Sandbox) GetTransfer(_ context.Context, reference string) (*TransferResult, error) {
	switch {
	case strings.HasSuffix(reference, "#f"):
		return &TransferResult{ProviderRef: reference, Status: model.StatusFailed, FailureReason: "Sandbox: simulated beneficiary bank rejection"}, nil
	default:
		return &TransferResult{ProviderRef: reference, Status: model.StatusSuccessful}, nil
	}
}

func (s *Sandbox) CreatePayIn(_ context.Context, req PayInRequest) (*PayInResult, error) {
	return &PayInResult{
		ProviderRef: "sbx_tx_" + shortHash(req.Reference)[:16],
		Reference:   req.Reference,
		CheckoutURL: "https://sandbox.paysplit.local/checkout?reference=" + url.QueryEscape(req.Reference),
		Status:      model.StatusPending,
	}, nil
}

func (s *Sandbox) GetPayIn(_ context.Context, reference string) (*PayInStatus, error) {
	return &PayInStatus{ProviderRef: "sbx_tx_" + shortHash(reference)[:16], Reference: reference, Status: model.StatusSuccessful}, nil
}

func (s *Sandbox) VerifyWebhook(header string, body []byte) error {
	if s.webhookSecret == "" {
		return nil
	}
	if err := secret.VerifyWebhookSignature(s.webhookSecret, header, body, 0); err == nil {
		return nil
	}
	if err := secret.VerifyHMACBody(s.webhookSecret, body, header); err != nil {
		return &Error{Code: "invalid_signature", Message: err.Error()}
	}
	return nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

var _ Provider = (*Sandbox)(nil)
var _ Provider = (*HePaid)(nil)

func Describe(p Provider) string { return fmt.Sprintf("payment provider %s", p.Name()) }
