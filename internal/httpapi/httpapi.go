// Package httpapi wires the domain services to the HTTP surface.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/model"
	"paysplit/internal/service"
	"paysplit/internal/store"
)

type API struct {
	svc       *service.Service
	log       *slog.Logger
	limiter   *httpx.IPRateLimiter
	authLimit *httpx.IPRateLimiter
}

func New(svc *service.Service, log *slog.Logger) *API {
	cfg := svc.Config()
	return &API{
		svc:       svc,
		log:       log,
		limiter:   httpx.NewIPRateLimiter(cfg.RateLimitIP),
		authLimit: httpx.NewIPRateLimiter(cfg.RateLimitAuth),
	}
}

// Handler builds the fully wrapped HTTP handler.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	a.routes(mux)

	var h http.Handler = mux
	h = httpx.SecurityHeadersMiddleware(h)
	h = httpx.CORSMiddleware(a.svc.Config().CORSOrigins)(h)
	h = httpx.AccessLogMiddleware(a.log)(h)
	h = httpx.RecoverMiddleware(a.log)(h)
	h = httpx.RequestIDMiddleware(h)
	return h
}

func (a *API) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /readyz", a.ready)

	// Authentication (rate limited).
	auth := func(h http.HandlerFunc) http.Handler {
		return a.authLimit.Middleware(http.HandlerFunc(h))
	}
	mux.Handle("POST /v1/auth/register", auth(a.register))
	mux.Handle("GET /v1/auth/verify-email", auth(a.verifyEmailGET))
	mux.Handle("POST /v1/auth/verify-email", auth(a.verifyEmailPOST))
	mux.Handle("POST /v1/auth/resend-verification", auth(a.resendVerification))
	mux.Handle("POST /v1/auth/login", auth(a.login))
	mux.Handle("POST /v1/auth/forgot-password", auth(a.forgotPassword))
	mux.Handle("POST /v1/auth/reset-password", auth(a.resetPassword))
	mux.Handle("POST /v1/auth/logout", a.authenticated(a.logout))

	// Profile.
	mux.Handle("GET /v1/me", a.authenticated(a.me))
	mux.Handle("PATCH /v1/me", a.authenticated(a.updateProfile))
	mux.Handle("POST /v1/me/password", a.authenticated(a.changePassword))
	mux.Handle("PUT /v1/me/salary-day", a.authenticated(a.setSalaryDay))
	mux.Handle("PATCH /v1/me/notifications", a.authenticated(a.updateNotificationPrefs))
	mux.Handle("GET /v1/me/export", a.authenticated(a.exportPersonalData))
	mux.Handle("GET /v1/dashboard", a.authenticated(a.dashboard))

	// KYC.
	mux.Handle("GET /v1/kyc", a.authenticated(a.kycStatus))
	mux.Handle("GET /v1/kyc/liveness", a.authenticated(a.kycLiveness))
	mux.Handle("POST /v1/kyc", a.authenticated(a.submitKYC))
	mux.Handle("POST /v1/kyc/verify-otp", a.authenticated(a.confirmKYCOTP))

	// Salary account.
	mux.Handle("GET /v1/salary-account", a.authenticated(a.getSalaryAccount))
	mux.Handle("POST /v1/salary-account", a.authenticated(a.ensureSalaryAccount))
	mux.Handle("GET /v1/salary-account/payments", a.authenticated(a.listSalaryPayments))

	// Wallets.
	mux.Handle("GET /v1/wallets", a.authenticated(a.listWallets))
	mux.Handle("POST /v1/wallets", a.authenticated(a.createWallet))
	mux.Handle("GET /v1/wallets/{id}", a.authenticated(a.getWallet))
	mux.Handle("PATCH /v1/wallets/{id}", a.authenticated(a.updateWallet))
	mux.Handle("GET /v1/wallets/{id}/transactions", a.authenticated(a.walletTransactions))
	mux.Handle("POST /v1/wallets/{id}/move-to-salary", a.authenticated(a.walletToSalary))

	// Beneficiaries and banks.
	mux.Handle("GET /v1/banks", a.authenticated(a.listBanks))
	mux.Handle("GET /v1/beneficiaries/resolve", a.authenticated(a.resolveAccount))
	mux.Handle("GET /v1/beneficiaries", a.authenticated(a.listBeneficiaries))
	mux.Handle("POST /v1/beneficiaries", a.authenticated(a.createBeneficiary))
	mux.Handle("GET /v1/beneficiaries/{id}", a.authenticated(a.getBeneficiary))
	mux.Handle("PATCH /v1/beneficiaries/{id}", a.authenticated(a.updateBeneficiary))
	mux.Handle("DELETE /v1/beneficiaries/{id}", a.authenticated(a.archiveBeneficiary))
	mux.Handle("GET /v1/beneficiaries/{id}/transfers", a.authenticated(a.beneficiaryTransfers))

	// Split rules and executions.
	mux.Handle("GET /v1/split-rules", a.authenticated(a.listRules))
	mux.Handle("POST /v1/split-rules", a.authenticated(a.createRule))
	mux.Handle("GET /v1/split-rules/{id}", a.authenticated(a.getRule))
	mux.Handle("PATCH /v1/split-rules/{id}", a.authenticated(a.updateRule))
	mux.Handle("DELETE /v1/split-rules/{id}", a.authenticated(a.deleteRule))
	mux.Handle("POST /v1/splits/preview", a.authenticated(a.previewSplit))
	mux.Handle("POST /v1/splits/run-now", a.authenticated(a.runNow))
	mux.Handle("GET /v1/splits/executions", a.authenticated(a.listExecutions))
	mux.Handle("GET /v1/splits/executions/{id}", a.authenticated(a.getExecution))

	// Transfers and transactions.
	mux.Handle("GET /v1/transfers/{id}", a.authenticated(a.getTransfer))
	mux.Handle("GET /v1/transactions", a.authenticated(a.listTransactions))
	mux.Handle("GET /v1/transactions/{id}", a.authenticated(a.getTransaction))
	mux.Handle("GET /v1/transactions/{id}/receipt", a.authenticated(a.receiptPDF))
	mux.Handle("GET /v1/statements", a.authenticated(a.statementCSV))
	mux.Handle("GET /v1/statements/pdf", a.authenticated(a.statementPDF))

	// Notifications.
	mux.Handle("GET /v1/notifications", a.authenticated(a.listNotifications))
	mux.Handle("POST /v1/notifications/{id}/read", a.authenticated(a.readNotification))
	mux.Handle("POST /v1/notifications/read-all", a.authenticated(a.readAllNotifications))

	// Admin.
	mux.Handle("GET /v1/admin/me", a.admin(a.adminMe))
	mux.Handle("GET /v1/admin/overview", a.admin(a.adminOverview))
	mux.Handle("GET /v1/admin/users", a.admin(a.adminListUsers))
	mux.Handle("GET /v1/admin/users/{id}", a.admin(a.adminGetUser))
	mux.Handle("POST /v1/admin/users/{id}/run-split", a.admin(a.adminRunSplit))
	mux.Handle("GET /v1/admin/salary-transactions", a.admin(a.adminSalaryTransactions))
	mux.Handle("GET /v1/admin/executions", a.admin(a.adminExecutions))
	mux.Handle("GET /v1/admin/audit-logs", a.admin(a.adminAuditLogs))
	mux.Handle("POST /v1/admin/payins", a.admin(a.adminCreatePayIn))
	mux.Handle("GET /v1/admin/payins/{id}", a.admin(a.adminGetPayIn))

	// Webhooks are unauthenticated but signature-verified inside the service.
	mux.HandleFunc("POST /v1/webhooks/hepaid", a.hepaidWebhook)
	mux.HandleFunc("GET /v1/webhooks/hepaid/return", a.hepaidReturn)
	mux.HandleFunc("POST /v1/webhooks/kyc", a.kycWebhook)
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	httpx.OK(w, r, map[string]string{"status": "ok", "service": "paysplit"})
}

func (a *API) ready(w http.ResponseWriter, r *http.Request) {
	if err := a.svc.DB.PingContext(r.Context()); err != nil {
		httpx.Fail(w, r, httpx.NewError(http.StatusServiceUnavailable, "not_ready", "Database is unavailable."))
		return
	}
	httpx.OK(w, r, map[string]string{"status": "ready"})
}

func (a *API) authenticated(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := httpx.Bearer(r)
		if !ok {
			httpx.Fail(w, r, httpx.Unauthorized("authentication_required", "A bearer token is required."))
			return
		}
		user, _, err := a.svc.Authenticate(r.Context(), token)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		next(w, httpx.WithIdentity(r, user.ID, user.Role))
	})
}

func (a *API) admin(next http.HandlerFunc) http.Handler {
	return a.authenticated(func(w http.ResponseWriter, r *http.Request) {
		_, role := httpx.Identity(r)
		if role != model.RoleAdmin {
			httpx.Fail(w, r, httpx.Forbidden("admin_required", "Administrator access is required."))
			return
		}
		next(w, r)
	})
}

func (a *API) currentUser(r *http.Request) (*model.User, error) {
	userID, _ := httpx.Identity(r)
	return store.GetUserByID(r.Context(), a.svc.DB, userID)
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeLimit(w, r, dst, 1<<20)
}

func decodeLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	if apiErr := httpx.DecodeJSON(w, r, dst, maxBytes); apiErr != nil {
		httpx.Fail(w, r, apiErr)
		return false
	}
	return true
}

func ip(r *http.Request) string { return httpx.ClientIP(r) }

func idempotencyKey(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("Idempotency-Key"))
}

func firstQuery(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		a.log.WarnContext(r.Context(), "request failed", "error", err)
	}
	httpx.Fail(w, r, err)
}

var _ = context.Background
