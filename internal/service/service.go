// Package service contains the domain use-cases. Handlers stay thin: they
// decode, call one service method and serialise the result.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"paysplit/internal/config"
	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/email"
	"paysplit/internal/provider/kyc"
	"paysplit/internal/provider/payment"
	"paysplit/internal/secret"
	"paysplit/internal/store"
)

// Service bundles dependencies for all use-cases.
type Service struct {
	cfg  *config.Config
	DB   *store.Store
	pay  payment.Provider
	kyc  kyc.Provider
	mail email.Sender
	box  *secret.Box
	log  *slog.Logger
}

type Options struct {
	Config  *config.Config
	Store   *store.Store
	Payment payment.Provider
	KYC     kyc.Provider
	Email   email.Sender
	Logger  *slog.Logger
}

func New(opts Options) (*Service, error) {
	if opts.Config == nil || opts.Store == nil || opts.Payment == nil || opts.KYC == nil || opts.Email == nil {
		return nil, errors.New("service: missing required dependency")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	box, err := secret.NewBox(opts.Config.EncryptionKey)
	if err != nil {
		return nil, err
	}
	return &Service{
		cfg:  opts.Config,
		DB:   opts.Store,
		pay:  opts.Payment,
		kyc:  opts.KYC,
		mail: opts.Email,
		box:  box,
		log:  logger,
	}, nil
}

func (s *Service) Config() *config.Config            { return s.cfg }
func (s *Service) PaymentProvider() payment.Provider { return s.pay }
func (s *Service) KYCProvider() kyc.Provider         { return s.kyc }
func (s *Service) Mailer() email.Sender              { return s.mail }

func (s *Service) now() int64 { return store.Now() }

// internal logs the underlying failure and returns a safe API error.
func (s *Service) internal(ctx context.Context, action string, err error) *httpx.APIError {
	s.log.ErrorContext(ctx, "service failure", slog.String("action", action), slog.Any("error", err))
	return httpx.Internal("Something went wrong. Please try again.")
}

func (s *Service) storeErr(ctx context.Context, action string, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return httpx.NotFound("not_found", "The requested resource was not found.")
	}
	return s.internal(ctx, action, err)
}

// ---- audit & notifications ----

func (s *Service) audit(ctx context.Context, q store.Q, actorID, role, action, resType, resID, ip string, meta any) {
	var raw string
	if meta != nil {
		if b, err := json.Marshal(meta); err == nil {
			raw = string(b)
		}
	}
	err := store.CreateAuditLog(ctx, q, &model.AuditLog{
		ID: ids.New(), ActorID: actorID, ActorRole: role, Action: action,
		ResourceType: resType, ResourceID: resID, IP: ip, Metadata: raw, CreatedAt: s.now(),
	})
	if err != nil {
		s.log.ErrorContext(ctx, "audit write failed", slog.String("action", action), slog.Any("error", err))
	}
}

func (s *Service) notify(ctx context.Context, q store.Q, userID, kind, title, body string) {
	if err := store.CreateNotification(ctx, q, &model.Notification{
		ID: ids.New(), UserID: userID, Kind: kind, Title: title, Body: body,
		Channel: "in_app", CreatedAt: s.now(),
	}); err != nil {
		s.log.ErrorContext(ctx, "notification write failed", slog.String("kind", kind), slog.Any("error", err))
	}
}

// mailUser sends transactional email best-effort. force bypasses the user's
// marketing preference for security messages.
func (s *Service) mailUser(ctx context.Context, u *model.User, msg email.Message, force bool) {
	if err := s.mailUserResult(ctx, u, msg, force); err != nil {
		return
	}
}

func (s *Service) mailUserResult(ctx context.Context, u *model.User, msg email.Message, force bool) error {
	if u == nil || u.Email == "" {
		return nil
	}
	if !force && !u.EmailNotifications {
		return nil
	}
	msg.To = u.Email
	if err := s.mail.Send(ctx, msg); err != nil {
		s.log.WarnContext(ctx, "email delivery failed", slog.String("to", u.Email), slog.String("subject", msg.Subject), slog.Any("error", err))
		return err
	}
	s.log.InfoContext(ctx, "email delivered", slog.String("to", u.Email), slog.String("subject", msg.Subject))
	return nil
}

// ---- validation helpers ----

func normalizeEmail(raw string) (string, *httpx.APIError) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", httpx.BadRequest("invalid_email", "Email is required.")
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil || !strings.EqualFold(addr.Address, raw) || len(raw) > 254 {
		return "", httpx.BadRequest("invalid_email", "Enter a valid email address.")
	}
	return strings.ToLower(raw), nil
}

func validateName(field, raw string) (string, *httpx.APIError) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", httpx.BadRequest("invalid_"+field, "This field is required.")
	}
	if len([]rune(v)) > 80 {
		return "", httpx.BadRequest("invalid_"+field, "This field must be 80 characters or fewer.")
	}
	return v, nil
}

func validatePassword(pw string) *httpx.APIError {
	if len(pw) < 8 {
		return httpx.BadRequest("weak_password", "Password must be at least 8 characters.")
	}
	if len(pw) > 72 {
		return httpx.BadRequest("weak_password", "Password must be 72 bytes or fewer.")
	}
	var hasLetter, hasDigit bool
	for _, r := range pw {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return httpx.BadRequest("weak_password", "Password must include at least one letter and one number.")
	}
	return nil
}

func normalizeCountry(raw string) string {
	v := strings.ToUpper(strings.TrimSpace(raw))
	if len(v) != 2 {
		return "NG"
	}
	return v
}

func normalizePhone(raw string) (string, *httpx.APIError) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	var b strings.Builder
	for i, r := range v {
		if r == '+' && i == 0 {
			b.WriteRune(r)
			continue
		}
		if r < '0' || r > '9' {
			return "", httpx.BadRequest("invalid_phone", "Phone number may only contain digits and an optional leading +.")
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len(out) < 7 || len(out) > 20 {
		return "", httpx.BadRequest("invalid_phone", "Enter a valid phone number.")
	}
	return out, nil
}

// ---- shared domain helpers ----

func (s *Service) hashToken(raw string) string {
	return secret.TokenHash(s.cfg.TokenPepper, raw)
}

func (s *Service) requireVerified(u *model.User) *httpx.APIError {
	if u == nil || !u.EmailVerified() {
		return httpx.Forbidden("email_not_verified", "Verify your email address to continue.")
	}
	if u.Status != model.StatusActive {
		return httpx.Forbidden("account_inactive", "Your account is not active. Contact support.")
	}
	return nil
}

func (s *Service) requireKYC(u *model.User) *httpx.APIError {
	if err := s.requireVerified(u); err != nil {
		return err
	}
	if u.KYCStatus != model.KYCApproved && u.KYCStatus != model.KYCReVerificationRequired {
		return httpx.Forbidden("kyc_required", "Complete identity verification to continue.")
	}
	if u.KYCStatus == model.KYCReVerificationRequired {
		return httpx.Forbidden("kyc_required", "Your identity needs to be re-verified.")
	}
	return nil
}

func isoDateRange(from, to string) (start, end *int64, err *httpx.APIError) {
	parse := func(raw string, endOfDay bool) (*int64, *httpx.APIError) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil, nil
		}
		t, e := time.Parse("2006-01-02", raw)
		if e != nil {
			return nil, httpx.BadRequest("invalid_date", "Dates must use YYYY-MM-DD.")
		}
		if endOfDay {
			t = t.Add(24*time.Hour - time.Millisecond)
		}
		ms := t.UTC().UnixMilli()
		return &ms, nil
	}
	start, apiErr := parse(from, false)
	if apiErr != nil {
		return nil, nil, apiErr
	}
	end, apiErr = parse(to, true)
	if apiErr != nil {
		return nil, nil, apiErr
	}
	return start, end, nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
