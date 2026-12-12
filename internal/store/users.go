package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"paysplit/internal/model"
)

const userColumns = `id, first_name, last_name, email, password_hash, role, country, phone,
	email_verified_at, kyc_status, expected_salary_day, email_notifications, security_notifications,
	status, created_at, updated_at`

type scanner interface{ Scan(dest ...any) error }

func scanUser(s scanner) (*model.User, error) {
	var u model.User
	var emailVerified sql.NullInt64
	var expectedDay sql.NullInt64
	var emailNotif, secNotif int64
	err := s.Scan(&u.ID, &u.FirstName, &u.LastName, &u.Email, &u.PasswordHash, &u.Role,
		&u.Country, &u.Phone, &emailVerified, &u.KYCStatus, &expectedDay,
		&emailNotif, &secNotif, &u.Status, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.EmailVerifiedAt = nullableInt(emailVerified)
	if expectedDay.Valid {
		d := int(expectedDay.Int64)
		u.ExpectedSalaryDay = &d
	}
	u.EmailNotifications = intToBool(emailNotif)
	u.SecurityNotifications = intToBool(secNotif)
	return &u, nil
}

func CreateUser(ctx context.Context, q Q, u *model.User) error {
	_, err := q.ExecContext(ctx, `INSERT INTO users (`+userColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, u.FirstName, u.LastName, u.Email, u.PasswordHash, u.Role, u.Country, u.Phone,
		nullableIntFrom(u.EmailVerifiedAt), u.KYCStatus, u.ExpectedSalaryDay,
		boolToInt(u.EmailNotifications), boolToInt(u.SecurityNotifications), u.Status, u.CreatedAt, u.UpdatedAt)
	return err
}

func GetUserByID(ctx context.Context, q Q, id string) (*model.User, error) {
	row := q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func GetUserByEmail(ctx context.Context, q Q, email string) (*model.User, error) {
	row := q.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE email = ?`, strings.ToLower(strings.TrimSpace(email)))
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func UpdateUserProfile(ctx context.Context, q Q, id, first, last, country, phone string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET first_name=?, last_name=?, country=?, phone=?, updated_at=? WHERE id=?`,
		first, last, country, phone, now, id)
	return err
}

func UpdateUserPassword(ctx context.Context, q Q, id, hash string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET password_hash=?, updated_at=? WHERE id=?`, hash, now, id)
	return err
}

func SetEmailVerified(ctx context.Context, q Q, id string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET email_verified_at=?, updated_at=? WHERE id=?`, now, now, id)
	return err
}

func SetKYCStatus(ctx context.Context, q Q, id, status string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET kyc_status=?, updated_at=? WHERE id=?`, status, now, id)
	return err
}

func SetExpectedSalaryDay(ctx context.Context, q Q, id string, day int, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET expected_salary_day=?, updated_at=? WHERE id=?`, day, now, id)
	return err
}

func UpdateNotificationPrefs(ctx context.Context, q Q, id string, email, security bool, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET email_notifications=?, security_notifications=?, updated_at=? WHERE id=?`,
		boolToInt(email), boolToInt(security), now, id)
	return err
}

// UserCounts powers the admin overview.
func UserCounts(ctx context.Context, q Q) (total, verified, unverified int64, err error) {
	row := q.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN kyc_status='approved' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN kyc_status!='approved' THEN 1 ELSE 0 END),0)
		FROM users WHERE role='user'`)
	err = row.Scan(&total, &verified, &unverified)
	return
}

func SearchUsers(ctx context.Context, q Q, search string, limit, offset int) ([]model.User, int64, error) {
	where := "WHERE role='user'"
	args := []any{}
	if search = strings.TrimSpace(search); search != "" {
		where += " AND (first_name LIKE ? OR last_name LIKE ? OR email LIKE ?)"
		like := "%" + search + "%"
		args = append(args, like, like, like)
	}
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := q.QueryContext(ctx, `SELECT `+userColumns+` FROM users `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *u)
	}
	return out, total, rows.Err()
}

// ---- Sessions ----

func CreateSession(ctx context.Context, q Q, s *model.Session) error {
	_, err := q.ExecContext(ctx, `INSERT INTO sessions (id,user_id,token_hash,ip,user_agent,created_at,expires_at)
		VALUES (?,?,?,?,?,?,?)`, s.ID, s.UserID, s.TokenHash, s.IP, s.UserAgent, s.CreatedAt, s.ExpiresAt)
	return err
}

func GetUserBySession(ctx context.Context, q Q, tokenHash string, now int64) (*model.User, *model.Session, error) {
	var sess model.Session
	var revoked sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id,user_id,token_hash,ip,user_agent,created_at,expires_at,revoked_at
		FROM sessions WHERE token_hash=?`, tokenHash).Scan(&sess.ID, &sess.UserID, &sess.TokenHash,
		&sess.IP, &sess.UserAgent, &sess.CreatedAt, &sess.ExpiresAt, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	sess.RevokedAt = nullableInt(revoked)
	if sess.RevokedAt != nil || sess.ExpiresAt <= now {
		return nil, &sess, ErrNotFound
	}
	u, err := GetUserByID(ctx, q, sess.UserID)
	if err != nil {
		return nil, nil, err
	}
	return u, &sess, nil
}

func RevokeSession(ctx context.Context, q Q, id string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=?`, now, id)
	return err
}

func RevokeSessionByHash(ctx context.Context, q Q, tokenHash string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE token_hash=? AND revoked_at IS NULL`, now, tokenHash)
	return err
}

func RevokeAllSessions(ctx context.Context, q Q, userID string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, now, userID)
	return err
}

func DeleteExpiredSessions(ctx context.Context, q Q, now int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now)
	return err
}

// ---- Email verification / password reset tokens ----

func CreateEmailToken(ctx context.Context, q Q, t *model.EmailToken) error {
	_, err := q.ExecContext(ctx, `INSERT INTO email_tokens (id,user_id,kind,token_hash,expires_at,used_at,created_at)
		VALUES (?,?,?,?,?,NULL,?)`, t.ID, t.UserID, t.Kind, t.TokenHash, t.ExpiresAt, t.CreatedAt)
	return err
}

func GetEmailToken(ctx context.Context, q Q, hash, kind string) (*model.EmailToken, error) {
	var t model.EmailToken
	var used sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id,user_id,kind,token_hash,expires_at,used_at,created_at
		FROM email_tokens WHERE token_hash=? AND kind=?`, hash, kind).
		Scan(&t.ID, &t.UserID, &t.Kind, &t.TokenHash, &t.ExpiresAt, &used, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.UsedAt = nullableInt(used)
	return &t, nil
}

func MarkEmailTokenUsed(ctx context.Context, q Q, id string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE email_tokens SET used_at=? WHERE id=?`, now, id)
	return err
}

func InvalidateEmailTokens(ctx context.Context, q Q, userID, kind string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE email_tokens SET used_at=? WHERE user_id=? AND kind=? AND used_at IS NULL`, now, userID, kind)
	return err
}

func DeleteExpiredEmailTokens(ctx context.Context, q Q, now int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM email_tokens WHERE expires_at < ?`, now)
	return err
}

// ---- KYC ----

const kycColumns = `id,user_id,provider,provider_ref,id_type,id_last4,id_ciphertext,status,
	liveness_status,reason,next_step,created_at,updated_at`

func scanKYC(s scanner) (*model.KYCVerification, error) {
	var k model.KYCVerification
	err := s.Scan(&k.ID, &k.UserID, &k.Provider, &k.ProviderRef, &k.IDType, &k.IDLast4,
		&k.IDCiphertext, &k.Status, &k.LivenessStatus, &k.Reason, &k.NextStep, &k.CreatedAt, &k.UpdatedAt)
	return &k, err
}

func CreateKYC(ctx context.Context, q Q, k *model.KYCVerification) error {
	_, err := q.ExecContext(ctx, `INSERT INTO kyc_verifications (`+kycColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, k.ID, k.UserID, k.Provider, k.ProviderRef, k.IDType,
		k.IDLast4, k.IDCiphertext, k.Status, k.LivenessStatus, k.Reason, k.NextStep, k.CreatedAt, k.UpdatedAt)
	return err
}

func GetLatestKYC(ctx context.Context, q Q, userID string) (*model.KYCVerification, error) {
	row := q.QueryRowContext(ctx, `SELECT `+kycColumns+` FROM kyc_verifications WHERE user_id=? ORDER BY created_at DESC LIMIT 1`, userID)
	k, err := scanKYC(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return k, err
}

func GetKYCByProviderRef(ctx context.Context, q Q, provider, ref string) (*model.KYCVerification, error) {
	row := q.QueryRowContext(ctx, `SELECT `+kycColumns+` FROM kyc_verifications WHERE provider=? AND provider_ref=? ORDER BY created_at DESC LIMIT 1`, provider, ref)
	k, err := scanKYC(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return k, err
}

func UpdateKYC(ctx context.Context, q Q, k *model.KYCVerification) error {
	_, err := q.ExecContext(ctx, `UPDATE kyc_verifications SET provider_ref=?, status=?, liveness_status=?,
		reason=?, next_step=?, updated_at=? WHERE id=?`,
		k.ProviderRef, k.Status, k.LivenessStatus, k.Reason, k.NextStep, k.UpdatedAt, k.ID)
	return err
}

func CountAdmins(ctx context.Context, q Q) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&n)
	return n, err
}

func MustString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
