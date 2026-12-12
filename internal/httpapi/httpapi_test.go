package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"paysplit/internal/config"
	"paysplit/internal/httpapi"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/email"
	"paysplit/internal/provider/kyc"
	"paysplit/internal/provider/payment"
	"paysplit/internal/secret"
	"paysplit/internal/service"
	"paysplit/internal/store"
)

type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func newTestServer(t *testing.T) *httptest.Server {
	srv, _ := newTestServerWithService(t)
	return srv
}

func newTestServerWithService(t *testing.T) (*httptest.Server, *service.Service) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Env: "test", Port: "0", BaseURL: "http://example.test", ResetBaseURL: "http://example.test/reset",
		DataDir: dir, DBPath: filepath.Join(dir, "test.db"),
		EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
		TokenPepper:   "pepper", SessionTTL: time.Hour, VerifyTTL: time.Hour, ResetTTL: time.Hour,
		PaymentProvider: "sandbox", KYCProvider: "sandbox", Currency: "NGN", EmailProvider: "log",
		CORSOrigins: []string{"*"}, RateLimitIP: 1000, RateLimitAuth: 1000,
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc, err := service.New(service.Options{
		Config: cfg, Store: db, Payment: payment.NewSandbox(""), KYC: kyc.NewSandbox(false, ""),
		Email: email.NewLogSender(logger, false), Logger: logger,
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	srv := httptest.NewServer(httpapi.New(svc, logger).Handler())
	t.Cleanup(srv.Close)
	return srv, svc
}

func doJSON(t *testing.T, method, url, token string, body any) (*http.Response, envelope) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	var env envelope
	_ = json.NewDecoder(resp.Body).Decode(&env)
	return resp, env
}

func TestAuthFlow(t *testing.T) {
	srv := newTestServer(t)
	creds := map[string]string{
		"firstName": "Zedick", "lastName": "Otokpa", "email": "zedick@example.com",
		"password": "Passw0rd123", "country": "NG", "phone": "+2348012345678",
	}
	resp, env := doJSON(t, http.MethodPost, srv.URL+"/v1/auth/register", "", creds)
	if resp.StatusCode != http.StatusCreated || !env.Success {
		t.Fatalf("register status=%d env=%+v", resp.StatusCode, env)
	}

	resp, env = doJSON(t, http.MethodPost, srv.URL+"/v1/auth/login", "", map[string]string{
		"email": "zedick@example.com", "password": "Passw0rd123",
	})
	if resp.StatusCode != http.StatusOK || !env.Success {
		t.Fatalf("login status=%d env=%+v", resp.StatusCode, env)
	}
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &login); err != nil || login.Token == "" {
		t.Fatalf("login token missing: %v", err)
	}

	resp, env = doJSON(t, http.MethodGet, srv.URL+"/v1/me", login.Token, nil)
	if resp.StatusCode != http.StatusOK || !env.Success {
		t.Fatalf("me status=%d env=%+v", resp.StatusCode, env)
	}

	resp, env = doJSON(t, http.MethodPost, srv.URL+"/v1/wallets", login.Token, map[string]any{
		"name": "Rent", "category": "needs",
	})
	if resp.StatusCode != http.StatusForbidden || env.Error == nil || env.Error.Code != "email_not_verified" {
		t.Fatalf("gated wallet create status=%d env=%+v", resp.StatusCode, env)
	}

	resp, _ = doJSON(t, http.MethodGet, srv.URL+"/v1/me", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated me status=%d, want 401", resp.StatusCode)
	}
}

func TestGetSplitExecutionRouteReturnsListedExecution(t *testing.T) {
	srv, svc := newTestServerWithService(t)
	ctx := context.Background()
	now := store.Now()
	passwordHash, err := secret.HashPassword("Passw0rd123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user := &model.User{
		ID: ids.New(), FirstName: "Ada", LastName: "Okafor", Email: "execution@example.com",
		PasswordHash: passwordHash, Role: model.RoleUser, Country: "NG", Phone: "+2348012345678",
		EmailVerifiedAt: &now, KYCStatus: model.KYCNotStarted,
		EmailNotifications: true, SecurityNotifications: true, Status: model.StatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateUser(ctx, svc.DB, user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	login, err := svc.Login(ctx, user.Email, "Passw0rd123", "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := svc.SubmitKYC(ctx, user, service.SubmitKYCInput{
		IDType: "bvn", IDNumber: "12345678901", FirstName: user.FirstName, LastName: user.LastName,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("submit KYC: %v", err)
	}
	if _, err := svc.ConfirmKYCOTP(ctx, user, "123456", "127.0.0.1"); err != nil {
		t.Fatalf("confirm KYC OTP: %v", err)
	}
	user.KYCStatus = model.KYCApproved
	account, err := svc.EnsureSalaryAccount(ctx, user, "127.0.0.1")
	if err != nil {
		t.Fatalf("ensure salary account: %v", err)
	}
	wallet, err := svc.CreateWallet(ctx, user, service.CreateWalletInput{
		Name: "Savings", Category: "savings",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create wallet: %v", err)
	}
	if _, err := svc.CreateRule(ctx, user, service.CreateRuleInput{
		Name: "Savings", DestinationType: model.DestWallet, DestinationID: wallet.ID,
		AllocationMethod: model.MethodPercentage, Percentage: float64Ptr(10), Status: model.StatusActive,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("create split rule: %v", err)
	}
	if _, err := svc.RecordVirtualAccountCredit(ctx, "sandbox", account.Account.AccountNumber,
		"execution-route-credit", "Employer", 100000, nil); err != nil {
		t.Fatalf("record salary credit: %v", err)
	}
	executions, total, err := svc.ListExecutions(ctx, user.ID, 10, 0)
	if err != nil || total != 1 {
		t.Fatalf("list executions total=%d err=%v", total, err)
	}

	resp, env := doJSON(t, http.MethodGet,
		srv.URL+"/v1/splits/executions/"+executions[0].Execution.ID, login.Token, nil)
	if resp.StatusCode != http.StatusOK || !env.Success {
		t.Fatalf("execution detail status=%d env=%+v", resp.StatusCode, env)
	}
}

func float64Ptr(v float64) *float64 { return &v }
