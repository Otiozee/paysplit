package service

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/email"
	"paysplit/internal/secret"
	"paysplit/internal/store"
)

type RegisterInput struct {
	FirstName       string `json:"firstName"`
	LastName        string `json:"lastName"`
	Email           string `json:"email"`
	Password        string `json:"password"`
	ConfirmPassword string `json:"confirmPassword"`
	Country         string `json:"country"`
	Phone           string `json:"phone"`
}

type AuthResult struct {
	Token     string      `json:"token"`
	ExpiresAt int64       `json:"expiresAt"`
	User      *model.User `json:"user"`
}

var dummyOnce sync.Once
var dummyHash string

func (s *Service) txErr(ctx context.Context, action string, err error) error {
	var api *httpx.APIError
	if errors.As(err, &api) {
		return api
	}
	if errors.Is(err, store.ErrNotFound) {
		return httpx.NotFound("not_found", "The requested resource was not found.")
	}
	return s.internal(ctx, action, err)
}

func (s *Service) verifyLink(token string) string {
	return strings.TrimRight(s.cfg.BaseURL, "/") + "/v1/auth/verify-email?token=" + url.QueryEscape(token)
}

func (s *Service) resetLink(token string) string {
	base := s.cfg.ResetBaseURL
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "token=" + url.QueryEscape(token)
}

// Register creates an unverified user and emails a verification link.
func (s *Service) Register(ctx context.Context, in RegisterInput, ip string) (*model.User, error) {
	first, apiErr := validateName("first_name", in.FirstName)
	if apiErr != nil {
		return nil, apiErr
	}
	last, apiErr := validateName("last_name", in.LastName)
	if apiErr != nil {
		return nil, apiErr
	}
	emailAddr, apiErr := normalizeEmail(in.Email)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := validatePassword(in.Password); apiErr != nil {
		return nil, apiErr
	}
	if in.ConfirmPassword != "" && in.Password != in.ConfirmPassword {
		return nil, httpx.BadRequest("password_mismatch", "Password and confirm password must match.")
	}
	phone, apiErr := normalizePhone(in.Phone)
	if apiErr != nil {
		return nil, apiErr
	}
	hash, err := secret.HashPassword(in.Password)
	if err != nil {
		return nil, s.internal(ctx, "hash_password", err)
	}
	now := s.now()
	u := &model.User{
		ID: ids.New(), FirstName: first, LastName: last, Email: emailAddr, PasswordHash: hash,
		Role: model.RoleUser, Country: normalizeCountry(in.Country), Phone: phone,
		KYCStatus: model.KYCNotStarted, EmailNotifications: true, SecurityNotifications: true,
		Status: model.StatusActive, CreatedAt: now, UpdatedAt: now,
	}
	rawToken := ids.Token(32)
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.CreateUser(ctx, tx, u); err != nil {
			return err
		}
		if err := store.CreateEmailToken(ctx, tx, &model.EmailToken{
			ID: ids.New(), UserID: u.ID, Kind: "verify", TokenHash: s.hashToken(rawToken),
			ExpiresAt: now + s.cfg.VerifyTTL.Milliseconds(), CreatedAt: now,
		}); err != nil {
			return err
		}
		s.audit(ctx, tx, u.ID, u.Role, "auth.register", "user", u.ID, ip, map[string]string{"email": u.Email})
		s.notify(ctx, tx, u.ID, "welcome", "Welcome to PaySplit", "Verify your email, complete KYC and then create split rules to automate your salary.")
		return nil
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return nil, httpx.Conflict("email_taken", "An account with this email already exists.")
		}
		return nil, s.txErr(ctx, "register", err)
	}
	s.mailUser(ctx, u, email.VerificationMessage(u.FirstName, s.verifyLink(rawToken)), true)
	return u, nil
}

// VerifyEmail consumes a verification token. It is idempotent for already
// verified users holding a valid unused token.
func (s *Service) VerifyEmail(ctx context.Context, token, ip string) (*model.User, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, httpx.BadRequest("invalid_token", "Verification token is required.")
	}
	now := s.now()
	var user *model.User
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		t, err := store.GetEmailToken(ctx, tx, s.hashToken(token), "verify")
		if err != nil {
			return httpx.BadRequest("invalid_token", "This verification link is invalid or has expired.")
		}
		if t.UsedAt != nil || t.ExpiresAt <= now {
			return httpx.BadRequest("invalid_token", "This verification link is invalid or has expired.")
		}
		u, err := store.GetUserByID(ctx, tx, t.UserID)
		if err != nil {
			return err
		}
		if err := store.MarkEmailTokenUsed(ctx, tx, t.ID, now); err != nil {
			return err
		}
		if !u.EmailVerified() {
			if err := store.SetEmailVerified(ctx, tx, u.ID, now); err != nil {
				return err
			}
			u.EmailVerifiedAt = &now
			u.UpdatedAt = now
			s.audit(ctx, tx, u.ID, u.Role, "auth.email_verified", "user", u.ID, ip, nil)
		}
		user = u
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "verify_email", err)
	}
	return user, nil
}

// ResendVerification is deliberately silent about unknown or verified accounts.
func (s *Service) ResendVerification(ctx context.Context, rawEmail, ip string) error {
	emailAddr, apiErr := normalizeEmail(rawEmail)
	if apiErr != nil {
		return apiErr
	}
	u, err := store.GetUserByEmail(ctx, s.DB, emailAddr)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return s.internal(ctx, "resend_verification_lookup", err)
	}
	if u.EmailVerified() {
		return nil
	}
	now := s.now()
	rawToken := ids.Token(32)
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.InvalidateEmailTokens(ctx, tx, u.ID, "verify", now); err != nil {
			return err
		}
		if err := store.CreateEmailToken(ctx, tx, &model.EmailToken{
			ID: ids.New(), UserID: u.ID, Kind: "verify", TokenHash: s.hashToken(rawToken),
			ExpiresAt: now + s.cfg.VerifyTTL.Milliseconds(), CreatedAt: now,
		}); err != nil {
			return err
		}
		s.audit(ctx, tx, u.ID, u.Role, "auth.verification_resent", "user", u.ID, ip, nil)
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "resend_verification", err)
	}
	if err := s.mailUserResult(ctx, u, email.VerificationMessage(u.FirstName, s.verifyLink(rawToken)), true); err != nil {
		return s.internal(ctx, "resend_verification_email", err)
	}
	return nil
}

// Login verifies credentials and issues an opaque bearer token.
func (s *Service) Login(ctx context.Context, rawEmail, password, ip, ua string) (*AuthResult, error) {
	if strings.TrimSpace(password) == "" {
		return nil, httpx.BadRequest("invalid_credentials", "Email and password are required.")
	}
	emailAddr, apiErr := normalizeEmail(rawEmail)
	if apiErr != nil {
		return nil, httpx.BadRequest("invalid_credentials", "Invalid email or password.")
	}
	u, err := store.GetUserByEmail(ctx, s.DB, emailAddr)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			dummyOnce.Do(func() {
				dummyHash, _ = secret.HashPassword("dummy-password-1")
			})
			secret.CheckPassword(dummyHash, password)
			return nil, httpx.Unauthorized("invalid_credentials", "Invalid email or password.")
		}
		return nil, s.internal(ctx, "login_lookup", err)
	}
	if !secret.CheckPassword(u.PasswordHash, password) {
		return nil, httpx.Unauthorized("invalid_credentials", "Invalid email or password.")
	}
	if u.Status != model.StatusActive {
		return nil, httpx.Forbidden("account_inactive", "Your account is not active. Contact support.")
	}
	now := s.now()
	raw := ids.Token(32)
	sess := &model.Session{
		ID: ids.New(), UserID: u.ID, TokenHash: s.hashToken(raw), IP: ip, UserAgent: truncate(ua, 400),
		CreatedAt: now, ExpiresAt: now + s.cfg.SessionTTL.Milliseconds(),
	}
	if err := store.CreateSession(ctx, s.DB, sess); err != nil {
		return nil, s.internal(ctx, "create_session", err)
	}
	s.audit(ctx, s.DB, u.ID, u.Role, "auth.login", "session", sess.ID, ip, map[string]string{"userAgent": sess.UserAgent})
	return &AuthResult{Token: raw, ExpiresAt: sess.ExpiresAt, User: u}, nil
}

// Authenticate resolves a bearer token to an active user and session.
func (s *Service) Authenticate(ctx context.Context, token string) (*model.User, *model.Session, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil, httpx.Unauthorized("unauthorized", "Authentication required.")
	}
	u, sess, err := store.GetUserBySession(ctx, s.DB, s.hashToken(token), s.now())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, httpx.Unauthorized("invalid_session", "Your session has expired. Please sign in again.")
		}
		return nil, nil, s.internal(ctx, "authenticate", err)
	}
	if u.Status != model.StatusActive {
		return nil, nil, httpx.Forbidden("account_inactive", "Your account is not active. Contact support.")
	}
	return u, sess, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	if err := store.RevokeSessionByHash(ctx, s.DB, s.hashToken(token), s.now()); err != nil {
		return s.internal(ctx, "logout", err)
	}
	return nil
}

// ForgotPassword always reports success to avoid account enumeration.
func (s *Service) ForgotPassword(ctx context.Context, rawEmail, ip string) error {
	emailAddr, apiErr := normalizeEmail(rawEmail)
	if apiErr != nil {
		return apiErr
	}
	u, err := store.GetUserByEmail(ctx, s.DB, emailAddr)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return s.internal(ctx, "forgot_password_lookup", err)
	}
	now := s.now()
	raw := ids.Token(32)
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.InvalidateEmailTokens(ctx, tx, u.ID, "reset", now); err != nil {
			return err
		}
		if err := store.CreateEmailToken(ctx, tx, &model.EmailToken{
			ID: ids.New(), UserID: u.ID, Kind: "reset", TokenHash: s.hashToken(raw),
			ExpiresAt: now + s.cfg.ResetTTL.Milliseconds(), CreatedAt: now,
		}); err != nil {
			return err
		}
		s.audit(ctx, tx, u.ID, u.Role, "auth.password_reset_requested", "user", u.ID, ip, nil)
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "forgot_password", err)
	}
	s.mailUser(ctx, u, email.PasswordResetMessage(u.FirstName, s.resetLink(raw)), true)
	return nil
}

func (s *Service) ResetPassword(ctx context.Context, token, newPassword, ip string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return httpx.BadRequest("invalid_token", "Reset token is required.")
	}
	if apiErr := validatePassword(newPassword); apiErr != nil {
		return apiErr
	}
	hash, err := secret.HashPassword(newPassword)
	if err != nil {
		return s.internal(ctx, "hash_password", err)
	}
	now := s.now()
	var user *model.User
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		t, err := store.GetEmailToken(ctx, tx, s.hashToken(token), "reset")
		if err != nil {
			return httpx.BadRequest("invalid_token", "This reset link is invalid or has expired.")
		}
		if t.UsedAt != nil || t.ExpiresAt <= now {
			return httpx.BadRequest("invalid_token", "This reset link is invalid or has expired.")
		}
		u, err := store.GetUserByID(ctx, tx, t.UserID)
		if err != nil {
			return err
		}
		if err := store.MarkEmailTokenUsed(ctx, tx, t.ID, now); err != nil {
			return err
		}
		if err := store.UpdateUserPassword(ctx, tx, u.ID, hash, now); err != nil {
			return err
		}
		if err := store.RevokeAllSessions(ctx, tx, u.ID, now); err != nil {
			return err
		}
		s.audit(ctx, tx, u.ID, u.Role, "auth.password_reset", "user", u.ID, ip, nil)
		user = u
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "reset_password", err)
	}
	s.mailUser(ctx, user, email.NoticeMessage("Your password was changed", "Your PaySplit password was just reset. All existing sessions have been signed out. If this was not you, contact support immediately."), true)
	return nil
}

func (s *Service) ChangePassword(ctx context.Context, userID, current, next, ip string) error {
	u, err := store.GetUserByID(ctx, s.DB, userID)
	if err != nil {
		return s.storeErr(ctx, "change_password_lookup", err)
	}
	if !secret.CheckPassword(u.PasswordHash, current) {
		return httpx.BadRequest("invalid_current_password", "Your current password is incorrect.")
	}
	if apiErr := validatePassword(next); apiErr != nil {
		return apiErr
	}
	hash, err := secret.HashPassword(next)
	if err != nil {
		return s.internal(ctx, "hash_password", err)
	}
	now := s.now()
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.UpdateUserPassword(ctx, tx, u.ID, hash, now); err != nil {
			return err
		}
		if err := store.RevokeAllSessions(ctx, tx, u.ID, now); err != nil {
			return err
		}
		s.audit(ctx, tx, u.ID, u.Role, "auth.password_changed", "user", u.ID, ip, nil)
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "change_password", err)
	}
	s.mailUser(ctx, u, email.NoticeMessage("Your password was changed", "Your PaySplit password was changed and other devices were signed out. If this was not you, contact support immediately."), true)
	return nil
}

type ProfileInput struct {
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Country   string `json:"country"`
	Phone     string `json:"phone"`
}

func (s *Service) UpdateProfile(ctx context.Context, userID string, in ProfileInput, ip string) (*model.User, error) {
	first, apiErr := validateName("first_name", in.FirstName)
	if apiErr != nil {
		return nil, apiErr
	}
	last, apiErr := validateName("last_name", in.LastName)
	if apiErr != nil {
		return nil, apiErr
	}
	phone, apiErr := normalizePhone(in.Phone)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := store.UpdateUserProfile(ctx, s.DB, userID, first, last, normalizeCountry(in.Country), phone, s.now()); err != nil {
		return nil, s.internal(ctx, "update_profile", err)
	}
	s.audit(ctx, s.DB, userID, model.RoleUser, "profile.updated", "user", userID, ip, nil)
	return store.GetUserByID(ctx, s.DB, userID)
}

func (s *Service) SetExpectedSalaryDay(ctx context.Context, userID string, day *int) (*model.User, error) {
	if day != nil && (*day < 1 || *day > 31) {
		return nil, httpx.BadRequest("invalid_salary_day", "Expected salary day must be between 1 and 31.")
	}
	var value int
	if day != nil {
		value = *day
	} else {
		value = 0
	}
	if err := store.SetExpectedSalaryDay(ctx, s.DB, userID, value, s.now()); err != nil {
		return nil, s.internal(ctx, "set_salary_day", err)
	}
	return store.GetUserByID(ctx, s.DB, userID)
}

func (s *Service) UpdateNotificationPrefs(ctx context.Context, userID string, emailNotifications, securityNotifications bool) (*model.User, error) {
	if err := store.UpdateNotificationPrefs(ctx, s.DB, userID, emailNotifications, securityNotifications, s.now()); err != nil {
		return nil, s.internal(ctx, "update_prefs", err)
	}
	return store.GetUserByID(ctx, s.DB, userID)
}

// EnsureAdminBootstrap creates the configured administrator once.
func (s *Service) EnsureAdminBootstrap(ctx context.Context) error {
	rawEmail, password := s.cfg.AdminEmail, s.cfg.AdminPassword
	if rawEmail == "" || password == "" {
		return nil
	}
	emailAddr, apiErr := normalizeEmail(rawEmail)
	if apiErr != nil {
		s.log.Warn("ADMIN_EMAIL is invalid; skipping bootstrap", slog.String("email", rawEmail))
		return nil
	}
	if apiErr := validatePassword(password); apiErr != nil {
		s.log.Warn("ADMIN_PASSWORD does not meet password policy; skipping bootstrap", slog.String("reason", apiErr.Message))
		return nil
	}
	if _, err := store.GetUserByEmail(ctx, s.DB, emailAddr); err == nil {
		s.log.Info("admin bootstrap skipped: account already exists", slog.String("email", emailAddr))
		return nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	hash, err := secret.HashPassword(password)
	if err != nil {
		return err
	}
	now := s.now()
	admin := &model.User{
		ID: ids.New(), FirstName: s.cfg.AdminFirstName, LastName: s.cfg.AdminLastName,
		Email: emailAddr, PasswordHash: hash, Role: model.RoleAdmin, Country: "NG",
		Phone: s.cfg.AdminPhone, EmailVerifiedAt: &now, KYCStatus: model.KYCApproved,
		EmailNotifications: true, SecurityNotifications: true, Status: model.StatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateUser(ctx, s.DB, admin); err != nil {
		if store.IsUniqueViolation(err) {
			return nil
		}
		return err
	}
	s.log.Info("admin account created", slog.String("email", emailAddr))
	s.audit(ctx, s.DB, admin.ID, model.RoleAdmin, "admin.bootstrap", "user", admin.ID, "", nil)
	return nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
