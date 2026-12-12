package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/model"
)

// ---- Admin pay-in runs ----

const adminRunColumns = `id,admin_id,user_id,salary_payment_id,execution_id,amount,trigger_type,
	provider,provider_ref,status,result,created_at,updated_at`

func scanAdminRun(s scanner) (*model.AdminRun, error) {
	var r model.AdminRun
	err := s.Scan(&r.ID, &r.AdminID, &r.UserID, &r.SalaryPaymentID, &r.ExecutionID, &r.Amount,
		&r.Trigger, &r.Provider, &r.ProviderRef, &r.Status, &r.Result, &r.CreatedAt, &r.UpdatedAt)
	return &r, err
}

func CreateAdminRun(ctx context.Context, q Q, r *model.AdminRun) error {
	_, err := q.ExecContext(ctx, `INSERT INTO admin_runs (`+adminRunColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.AdminID, r.UserID, r.SalaryPaymentID,
		r.ExecutionID, r.Amount, r.Trigger, r.Provider, r.ProviderRef, r.Status, r.Result, r.CreatedAt, r.UpdatedAt)
	return err
}

func GetAdminRun(ctx context.Context, q Q, id string) (*model.AdminRun, error) {
	r, err := scanAdminRun(q.QueryRowContext(ctx, `SELECT `+adminRunColumns+` FROM admin_runs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func UpdateAdminRun(ctx context.Context, q Q, r *model.AdminRun) error {
	_, err := q.ExecContext(ctx, `UPDATE admin_runs SET salary_payment_id=?, execution_id=?, provider=?,
		provider_ref=?, status=?, result=?, updated_at=? WHERE id=?`,
		r.SalaryPaymentID, r.ExecutionID, r.Provider, r.ProviderRef, r.Status, r.Result, r.UpdatedAt, r.ID)
	return err
}

func ListAdminRuns(ctx context.Context, q Q, limit, offset int) ([]model.AdminRun, int64, error) {
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_runs`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, `SELECT `+adminRunColumns+` FROM admin_runs ORDER BY created_at DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.AdminRun
	for rows.Next() {
		r, err := scanAdminRun(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *r)
	}
	return out, total, rows.Err()
}

func ListAdminRunsByUser(ctx context.Context, q Q, userID string, limit int) ([]model.AdminRun, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+adminRunColumns+` FROM admin_runs WHERE user_id=?
		ORDER BY created_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AdminRun
	for rows.Next() {
		r, err := scanAdminRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ---- Notifications ----

const notificationColumns = `id,user_id,kind,title,body,channel,read_at,created_at`

func scanNotification(s scanner) (*model.Notification, error) {
	var n model.Notification
	var readAt sql.NullInt64
	err := s.Scan(&n.ID, &n.UserID, &n.Kind, &n.Title, &n.Body, &n.Channel, &readAt, &n.CreatedAt)
	if err != nil {
		return nil, err
	}
	n.ReadAt = nullableInt(readAt)
	return &n, nil
}

func CreateNotification(ctx context.Context, q Q, n *model.Notification) error {
	_, err := q.ExecContext(ctx, `INSERT INTO notifications (`+notificationColumns+`)
		VALUES (?,?,?,?,?,?,NULL,?)`, n.ID, n.UserID, n.Kind, n.Title, n.Body, n.Channel, n.CreatedAt)
	return err
}

func ListNotifications(ctx context.Context, q Q, userID string, limit, offset int) ([]model.Notification, int64, error) {
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id=?`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, `SELECT `+notificationColumns+` FROM notifications WHERE user_id=?
		ORDER BY created_at DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.Notification
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *n)
	}
	return out, total, rows.Err()
}

func MarkNotificationRead(ctx context.Context, q Q, userID, id string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE notifications SET read_at=? WHERE id=? AND user_id=? AND read_at IS NULL`, now, id, userID)
	return err
}

func MarkAllNotificationsRead(ctx context.Context, q Q, userID string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE notifications SET read_at=? WHERE user_id=? AND read_at IS NULL`, now, userID)
	return err
}

func UnreadNotifications(ctx context.Context, q Q, userID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id=? AND read_at IS NULL`, userID).Scan(&n)
	return n, err
}

func NotificationSince(ctx context.Context, q Q, userID, kind string, since int64) (bool, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id=? AND kind=? AND created_at>=?`, userID, kind, since).Scan(&n)
	return n > 0, err
}

// ---- Audit log ----

const auditColumns = `id,actor_id,actor_role,action,resource_type,resource_id,ip,metadata,created_at`

func scanAudit(s scanner) (*model.AuditLog, error) {
	var a model.AuditLog
	err := s.Scan(&a.ID, &a.ActorID, &a.ActorRole, &a.Action, &a.ResourceType, &a.ResourceID, &a.IP, &a.Metadata, &a.CreatedAt)
	return &a, err
}

func CreateAuditLog(ctx context.Context, q Q, a *model.AuditLog) error {
	_, err := q.ExecContext(ctx, `INSERT INTO audit_logs (`+auditColumns+`) VALUES (?,?,?,?,?,?,?,?,?)`,
		a.ID, a.ActorID, a.ActorRole, a.Action, a.ResourceType, a.ResourceID, a.IP, a.Metadata, a.CreatedAt)
	return err
}

func ListAuditLogs(ctx context.Context, q Q, action, actorID string, from, to *int64, limit, offset int) ([]model.AuditLog, int64, error) {
	where := "WHERE 1=1"
	args := []any{}
	if action = strings.TrimSpace(action); action != "" {
		where += " AND action LIKE ?"
		args = append(args, "%"+action+"%")
	}
	if actorID != "" {
		where += " AND actor_id=?"
		args = append(args, actorID)
	}
	if from != nil {
		where += " AND created_at >= ?"
		args = append(args, *from)
	}
	if to != nil {
		where += " AND created_at <= ?"
		args = append(args, *to)
	}
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := q.QueryContext(ctx, `SELECT `+auditColumns+` FROM audit_logs `+where+`
		ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.AuditLog
	for rows.Next() {
		a, err := scanAudit(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *a)
	}
	return out, total, rows.Err()
}

// ---- Webhook events ----

func CreateWebhookEvent(ctx context.Context, q Q, e *model.WebhookEvent) (bool, error) {
	res, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO webhook_events (id,provider,type,payload,processed_at,created_at)
		VALUES (?,?,?,?,NULL,?)`, e.ID, e.Provider, e.Type, e.Payload, e.CreatedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func GetWebhookEvent(ctx context.Context, q Q, id string) (*model.WebhookEvent, error) {
	var e model.WebhookEvent
	var processed sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id,provider,type,payload,processed_at,created_at FROM webhook_events WHERE id=?`, id).
		Scan(&e.ID, &e.Provider, &e.Type, &e.Payload, &processed, &e.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.ProcessedAt = nullableInt(processed)
	return &e, nil
}

func MarkWebhookProcessed(ctx context.Context, q Q, id string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE webhook_events SET processed_at=? WHERE id=?`, now, id)
	return err
}

// ---- Idempotency ----

type IdempotencyRecord struct {
	Scope       string
	Key         string
	RequestHash string
	StatusCode  int
	Response    string
	ResourceID  string
	CreatedAt   int64
}

func GetIdempotency(ctx context.Context, q Q, scope, key string) (*IdempotencyRecord, error) {
	var r IdempotencyRecord
	err := q.QueryRowContext(ctx, `SELECT scope,key,request_hash,status_code,response,resource_id,created_at
		FROM idempotency_keys WHERE scope=? AND key=?`, scope, key).
		Scan(&r.Scope, &r.Key, &r.RequestHash, &r.StatusCode, &r.Response, &r.ResourceID, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &r, err
}

func PutIdempotency(ctx context.Context, q Q, r *IdempotencyRecord) error {
	_, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO idempotency_keys
		(scope,key,request_hash,status_code,response,resource_id,created_at) VALUES (?,?,?,?,?,?,?)`,
		r.Scope, r.Key, r.RequestHash, r.StatusCode, r.Response, r.ResourceID, r.CreatedAt)
	return err
}

// ---- Distributed job locks (single-node today, portable to SQL later) ----

// AcquireJobLock attempts to take named lock until the given timestamp. It
// returns true when this caller may run the job.
func AcquireJobLock(ctx context.Context, q Q, name string, now, until int64) (bool, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO job_locks (name,locked_until) VALUES (?,?)
		ON CONFLICT(name) DO UPDATE SET locked_until=excluded.locked_until
		WHERE job_locks.locked_until < ?`, name, until, now)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
