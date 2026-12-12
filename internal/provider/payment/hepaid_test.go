package payment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHePaidAdaptersUseAuthIdempotencyAndMapProviderResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("Authorization = %q, want configured bearer key", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/virtual-accounts":
			if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "va-ref" {
				t.Errorf("virtual account request method=%s idempotency=%q", r.Method, r.Header.Get("Idempotency-Key"))
			}
			var body struct {
				Identity struct {
					Type   string `json:"type"`
					Number string `json:"number"`
				} `json:"identity"`
				Currency string `json:"currency"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode virtual account request: %v", err)
			}
			if body.Identity.Type != "Nin" || body.Identity.Number != "70123456789" || body.Currency != "NGN" {
				t.Errorf("virtual account payload = %+v", body)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":"provider-va","reference":"va-ref","status":"active","accounts":[{"accountNumber":"9012345678","accountName":"Ada Okafor","bankName":"Sandbox Bank","bankCode":"999"}]}}`))
		case "/transactions":
			if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "payin-idem" {
				t.Errorf("pay-in request method=%s idempotency=%q", r.Method, r.Header.Get("Idempotency-Key"))
			}
			var body struct {
				Amount   int64  `json:"amount"`
				Currency string `json:"currency"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode pay-in request: %v", err)
			}
			if body.Amount != 600000 || body.Currency != "NGN" {
				t.Errorf("pay-in payload = %+v", body)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"transaction":{"id":"provider-payin","reference":"payin-ref","status":"pending","checkoutUrl":"https://sandbox.example/checkout"}}}`))
		case "/transfers":
			if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "transfer-idem" {
				t.Errorf("transfer request method=%s idempotency=%q", r.Method, r.Header.Get("Idempotency-Key"))
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":"provider-transfer","status":"successful","amount":50000,"fee":100}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := NewHePaid(server.URL, "test-secret", "test-webhook-secret")
	provider.client = server.Client()
	ctx := context.Background()

	account, err := provider.CreateVirtualAccount(ctx, VirtualAccountRequest{
		Reference: "va-ref", CustomerName: "Ada Okafor", CustomerEmail: "ada@example.com",
		Currency: "NGN", AccountName: "Ada Okafor", IDType: "nin", IDNumber: "70123456789",
	})
	if err != nil {
		t.Fatalf("CreateVirtualAccount: %v", err)
	}
	if account.ProviderRef != "provider-va" || account.AccountNumber != "9012345678" || account.BankCode != "999" {
		t.Fatalf("CreateVirtualAccount result = %+v", account)
	}

	payIn, err := provider.CreatePayIn(ctx, PayInRequest{
		Reference: "payin-ref", IdempotencyKey: "payin-idem", Amount: 600000,
		Currency: "NGN", CustomerName: "Ada Okafor", CustomerEmail: "ada@example.com",
	})
	if err != nil {
		t.Fatalf("CreatePayIn: %v", err)
	}
	if payIn.ProviderRef != "provider-payin" || payIn.Reference != "payin-ref" ||
		payIn.Status != "pending" || payIn.CheckoutURL != "https://sandbox.example/checkout" {
		t.Fatalf("CreatePayIn result = %+v", payIn)
	}

	transfer, err := provider.InitiateTransfer(ctx, TransferRequest{
		Reference: "transfer-ref", IdempotencyKey: "transfer-idem", Amount: 50000,
		Currency: "NGN", BankCode: "999", AccountNumber: "0123456789",
	})
	if err != nil {
		t.Fatalf("InitiateTransfer: %v", err)
	}
	if transfer.ProviderRef != "provider-transfer" || transfer.Status != "successful" ||
		transfer.Amount != 50000 || transfer.Fee != 100 {
		t.Fatalf("InitiateTransfer result = %+v", transfer)
	}
}

func TestHePaidMarksServerErrorsRetryable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":"unavailable","message":"try again"}}`))
	}))
	defer server.Close()

	provider := NewHePaid(server.URL, "test-secret", "test-webhook-secret")
	provider.client = server.Client()
	_, err := provider.ListBanks(context.Background(), "NGN")
	providerErr, ok := err.(*Error)
	if !ok || !providerErr.Retryable || providerErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("ListBanks error = %#v, want retryable HTTP 503 provider error", err)
	}
}
