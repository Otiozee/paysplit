package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"paysplit/internal/secret"
)

// HePaid is the live payments integration.
type HePaid struct {
	baseURL       string
	secretKey     string
	webhookSecret string
	client        *http.Client
}

func NewHePaid(baseURL, secretKey, webhookSecret string) *HePaid {
	return &HePaid{
		baseURL:       strings.TrimRight(baseURL, "/"),
		secretKey:     secretKey,
		webhookSecret: webhookSecret,
		client:        &http.Client{Timeout: 25 * time.Second},
	}
}

func (h *HePaid) Name() string { return "hepaid" }

type apiEnvelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   json.RawMessage `json:"error"`
}

func (h *HePaid) do(ctx context.Context, method, path string, body any, idem string, out any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return &Error{Code: "encode_error", Message: err.Error()}
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.secretKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "paysplit/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return &Error{Code: "network_error", Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return &Error{Code: "read_error", Message: err.Error(), Retryable: true}
	}
	var env apiEnvelope
	_ = json.Unmarshal(raw, &env)
	if resp.StatusCode >= 400 || (len(env.Data) == 0 && len(env.Error) > 0) {
		code, msg := parseAPIError(env.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		return &Error{
			Code:      code,
			Message:   msg,
			Status:    resp.StatusCode,
			Retryable: resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests,
		}
	}
	if out == nil {
		return nil
	}
	data := env.Data
	if len(data) == 0 || string(data) == "null" {
		data = raw
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &Error{Code: "decode_error", Message: fmt.Sprintf("unexpected provider response: %v", err)}
	}
	return nil
}

func parseAPIError(raw json.RawMessage) (code, message string) {
	if len(raw) == 0 || string(raw) == "null" {
		return "provider_error", ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return "provider_error", s
	}
	var obj struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		msg := obj.Message
		if msg == "" {
			msg = obj.Detail
		}
		if obj.Code == "" {
			obj.Code = "provider_error"
		}
		return obj.Code, msg
	}
	return "provider_error", string(raw)
}

func pascalIdentity(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "bvn":
		return "Bvn"
	case "nin":
		return "Nin"
	default:
		return "Bvn"
	}
}

func (h *HePaid) CreateVirtualAccount(ctx context.Context, req VirtualAccountRequest) (*VirtualAccount, error) {
	customer := map[string]any{"name": req.CustomerName, "email": req.CustomerEmail}
	if req.Phone != "" {
		customer["phone"] = req.Phone
	}
	payload := map[string]any{
		"reference":   req.Reference,
		"customer":    customer,
		"currency":    req.Currency,
		"accountName": req.AccountName,
		"identity": map[string]any{
			"type":   pascalIdentity(req.IDType),
			"number": req.IDNumber,
		},
	}
	var data struct {
		ID            string `json:"id"`
		Reference     string `json:"reference"`
		Status        string `json:"status"`
		AccountNumber string `json:"accountNumber"`
		AccountName   string `json:"accountName"`
		BankName      string `json:"bankName"`
		BankCode      string `json:"bankCode"`
		Accounts      []struct {
			AccountNumber string `json:"accountNumber"`
			AccountName   string `json:"accountName"`
			BankName      string `json:"bankName"`
			BankCode      string `json:"bankCode"`
		} `json:"accounts"`
	}
	if err := h.do(ctx, http.MethodPost, "/virtual-accounts", payload, req.Reference, &data); err != nil {
		return nil, err
	}
	va := &VirtualAccount{
		ProviderRef:   data.ID,
		Reference:     data.Reference,
		Status:        NormalizeStatus(data.Status),
		AccountNumber: data.AccountNumber,
		AccountName:   data.AccountName,
		BankName:      data.BankName,
		BankCode:      data.BankCode,
	}
	if va.Reference == "" {
		va.Reference = req.Reference
	}
	if va.ProviderRef == "" {
		va.ProviderRef = va.Reference
	}
	if va.AccountNumber == "" && len(data.Accounts) > 0 {
		a := data.Accounts[0]
		va.AccountNumber = a.AccountNumber
		va.AccountName = a.AccountName
		va.BankName = a.BankName
		va.BankCode = a.BankCode
	}
	if va.AccountNumber == "" {
		return nil, &Error{Code: "provider_error", Message: "provider did not return an account number"}
	}
	if va.AccountName == "" {
		va.AccountName = req.AccountName
	}
	return va, nil
}

func (h *HePaid) ResolveAccount(ctx context.Context, bankCode, accountNumber string) (*AccountResolution, error) {
	q := url.Values{}
	q.Set("currency", "NGN")
	q.Set("bankCode", bankCode)
	q.Set("accountNumber", accountNumber)
	var data struct {
		AccountNumber string `json:"accountNumber"`
		AccountName   string `json:"accountName"`
		BankCode      string `json:"bankCode"`
	}
	if err := h.do(ctx, http.MethodGet, "/banks/resolve?"+q.Encode(), nil, "", &data); err != nil {
		return nil, err
	}
	if data.AccountName == "" {
		return nil, &Error{Code: "account_not_found", Message: "the account could not be resolved"}
	}
	if data.AccountNumber == "" {
		data.AccountNumber = accountNumber
	}
	if data.BankCode == "" {
		data.BankCode = bankCode
	}
	return &AccountResolution{AccountNumber: data.AccountNumber, AccountName: data.AccountName, BankCode: data.BankCode}, nil
}

func (h *HePaid) ListBanks(ctx context.Context, currency string) ([]Bank, error) {
	q := url.Values{}
	q.Set("currency", currency)
	var raw json.RawMessage
	if err := h.do(ctx, http.MethodGet, "/banks?"+q.Encode(), nil, "", &raw); err != nil {
		return nil, err
	}
	var arr []Bank
	if err := json.Unmarshal(raw, &arr); err == nil && arr != nil {
		return arr, nil
	}
	var obj struct {
		Banks []Bank `json:"banks"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Banks != nil {
		return obj.Banks, nil
	}
	return nil, &Error{Code: "decode_error", Message: "unexpected bank list response"}
}

type transferData struct {
	ID            string `json:"id"`
	Reference     string `json:"reference"`
	Status        string `json:"status"`
	Amount        int64  `json:"amount"`
	Fee           int64  `json:"fee"`
	FailureReason string `json:"failureReason"`
	Reason        string `json:"reason"`
}

func (t transferData) result() *TransferResult {
	reason := t.FailureReason
	if reason == "" {
		reason = t.Reason
	}
	ref := t.Reference
	if ref == "" {
		ref = t.ID
	}
	return &TransferResult{
		ProviderRef:   ref,
		Status:        NormalizeStatus(t.Status),
		FailureReason: reason,
		Amount:        t.Amount,
		Fee:           t.Fee,
	}
}

func (h *HePaid) InitiateTransfer(ctx context.Context, req TransferRequest) (*TransferResult, error) {
	payload := map[string]any{
		"reference": req.Reference,
		"amount":    req.Amount,
		"currency":  req.Currency,
		"narration": req.Narration,
		"recipient": map[string]any{
			"bankCode":      req.BankCode,
			"accountNumber": req.AccountNumber,
			"accountName":   req.AccountName,
		},
	}
	var data transferData
	if err := h.do(ctx, http.MethodPost, "/transfers", payload, req.IdempotencyKey, &data); err != nil {
		return nil, err
	}
	return data.result(), nil
}

func (h *HePaid) GetTransfer(ctx context.Context, reference string) (*TransferResult, error) {
	var data transferData
	if err := h.do(ctx, http.MethodGet, "/transfers/"+url.PathEscape(reference), nil, "", &data); err != nil {
		return nil, err
	}
	return data.result(), nil
}

func (h *HePaid) CreatePayIn(ctx context.Context, req PayInRequest) (*PayInResult, error) {
	payload := map[string]any{
		"reference":   req.Reference,
		"amount":      req.Amount,
		"currency":    req.Currency,
		"description": req.Description,
		"customer":    map[string]any{"name": req.CustomerName, "email": req.CustomerEmail},
	}
	if req.CallbackURL != "" {
		payload["callbackUrl"] = req.CallbackURL
	}
	if len(req.Metadata) > 0 {
		payload["metadata"] = req.Metadata
	}
	var data struct {
		ID          string `json:"id"`
		Reference   string `json:"reference"`
		Status      string `json:"status"`
		CheckoutURL string `json:"checkoutUrl"`
		Transaction struct {
			ID          string `json:"id"`
			Reference   string `json:"reference"`
			Status      string `json:"status"`
			CheckoutURL string `json:"checkoutUrl"`
		} `json:"transaction"`
	}
	if err := h.do(ctx, http.MethodPost, "/transactions", payload, req.IdempotencyKey, &data); err != nil {
		return nil, err
	}
	if data.CheckoutURL == "" && data.Transaction.CheckoutURL != "" {
		data.CheckoutURL = data.Transaction.CheckoutURL
	}
	if data.Reference == "" && data.Transaction.Reference != "" {
		data.Reference = data.Transaction.Reference
	}
	if data.Status == "" && data.Transaction.Status != "" {
		data.Status = data.Transaction.Status
	}
	if data.ID == "" && data.Transaction.ID != "" {
		data.ID = data.Transaction.ID
	}
	return &PayInResult{
		ProviderRef: data.ID,
		Reference:   data.Reference,
		CheckoutURL: data.CheckoutURL,
		Status:      NormalizeStatus(data.Status),
	}, nil
}

func (h *HePaid) GetPayIn(ctx context.Context, reference string) (*PayInStatus, error) {
	var data struct {
		ID        string `json:"id"`
		Reference string `json:"reference"`
		Status    string `json:"status"`
		Amount    int64  `json:"amount"`
		Fee       int64  `json:"fee"`
	}
	if err := h.do(ctx, http.MethodGet, "/transactions/"+url.PathEscape(reference), nil, "", &data); err != nil {
		return nil, err
	}
	return &PayInStatus{
		ProviderRef: data.ID,
		Reference:   data.Reference,
		Status:      NormalizeStatus(data.Status),
		Amount:      data.Amount,
		Fee:         data.Fee,
	}, nil
}

func (h *HePaid) VerifyWebhook(header string, body []byte) error {
	if err := secret.VerifyWebhookSignature(h.webhookSecret, header, body, 5*time.Minute); err != nil {
		return &Error{Code: "invalid_signature", Message: err.Error()}
	}
	return nil
}
