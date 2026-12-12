package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/model"
)

const executionColumns = `id,user_id,salary_payment_id,trigger_type,status,base_amount,total_requested,
	total_allocated,remainder,currency,admin_run_id,idempotency_key,reason,created_at,completed_at`

func scanExecution(s scanner) (*model.SplitExecution, error) {
	var e model.SplitExecution
	var idem sql.NullString
	var completed sql.NullInt64
	err := s.Scan(&e.ID, &e.UserID, &e.SalaryPaymentID, &e.Trigger, &e.Status, &e.BaseAmount,
		&e.TotalRequested, &e.TotalAllocated, &e.Remainder, &e.Currency, &e.AdminRunID, &idem,
		&e.Reason, &e.CreatedAt, &completed)
	if err != nil {
		return nil, err
	}
	e.IdempotencyKey = idem.String
	e.CompletedAt = nullableInt(completed)
	return &e, nil
}

func CreateExecution(ctx context.Context, q Q, e *model.SplitExecution) error {
	var idem any
	if e.IdempotencyKey != "" {
		idem = e.IdempotencyKey
	}
	_, err := q.ExecContext(ctx, `INSERT INTO split_executions (`+executionColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.UserID, e.SalaryPaymentID, e.Trigger, e.Status, e.BaseAmount, e.TotalRequested,
		e.TotalAllocated, e.Remainder, e.Currency, e.AdminRunID, idem, e.Reason, e.CreatedAt,
		nullableIntFrom(e.CompletedAt))
	return err
}

func GetExecutionByID(ctx context.Context, q Q, id string) (*model.SplitExecution, error) {
	e, err := scanExecution(q.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM split_executions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

func GetExecution(ctx context.Context, q Q, userID, id string) (*model.SplitExecution, error) {
	e, err := scanExecution(q.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM split_executions WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

func GetExecutionByPayment(ctx context.Context, q Q, paymentID, trigger string) (*model.SplitExecution, error) {
	e, err := scanExecution(q.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM split_executions
		WHERE salary_payment_id=? AND trigger_type=? ORDER BY created_at DESC LIMIT 1`, paymentID, trigger))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

func GetExecutionByIdempotencyKey(ctx context.Context, q Q, key string) (*model.SplitExecution, error) {
	e, err := scanExecution(q.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM split_executions WHERE idempotency_key=?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

func UpdateExecution(ctx context.Context, q Q, e *model.SplitExecution) error {
	_, err := q.ExecContext(ctx, `UPDATE split_executions SET status=?, total_requested=?, total_allocated=?,
		remainder=?, reason=?, completed_at=? WHERE id=?`,
		e.Status, e.TotalRequested, e.TotalAllocated, e.Remainder, e.Reason,
		nullableIntFrom(e.CompletedAt), e.ID)
	return err
}

func ListExecutionsByUser(ctx context.Context, q Q, userID string, limit, offset int) ([]model.SplitExecution, int64, error) {
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM split_executions WHERE user_id=?`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, `SELECT `+executionColumns+` FROM split_executions WHERE user_id=?
		ORDER BY created_at DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.SplitExecution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *e)
	}
	return out, total, rows.Err()
}

func ExecutionsForPayment(ctx context.Context, q Q, paymentID string) ([]model.SplitExecution, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+executionColumns+` FROM split_executions
		WHERE salary_payment_id=? ORDER BY created_at ASC`, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.SplitExecution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// AdminExecution joins an execution with owner identity.
type AdminExecution struct {
	Execution model.SplitExecution
	UserEmail string
	UserName  string
}

func AdminListExecutions(ctx context.Context, q Q, search, status string, from, to *int64, limit, offset int) ([]AdminExecution, int64, error) {
	where := "WHERE 1=1"
	args := []any{}
	if search = strings.TrimSpace(search); search != "" {
		where += " AND (u.email LIKE ? OR u.first_name LIKE ? OR u.last_name LIKE ?)"
		like := "%" + search + "%"
		args = append(args, like, like, like)
	}
	if status != "" {
		where += " AND e.status=?"
		args = append(args, status)
	}
	if from != nil {
		where += " AND e.created_at >= ?"
		args = append(args, *from)
	}
	if to != nil {
		where += " AND e.created_at <= ?"
		args = append(args, *to)
	}
	base := ` FROM split_executions e JOIN users u ON u.id=e.user_id ` + where
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*)`+base, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := q.QueryContext(ctx, `SELECT `+prefixColumns(executionColumns, "e")+`, u.email, u.first_name || ' ' || u.last_name`+base+`
		ORDER BY e.created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AdminExecution
	for rows.Next() {
		var e model.SplitExecution
		var idem sql.NullString
		var completed sql.NullInt64
		var email, name string
		if err := rows.Scan(&e.ID, &e.UserID, &e.SalaryPaymentID, &e.Trigger, &e.Status, &e.BaseAmount,
			&e.TotalRequested, &e.TotalAllocated, &e.Remainder, &e.Currency, &e.AdminRunID, &idem,
			&e.Reason, &e.CreatedAt, &completed, &email, &name); err != nil {
			return nil, 0, err
		}
		e.IdempotencyKey = idem.String
		e.CompletedAt = nullableInt(completed)
		out = append(out, AdminExecution{Execution: e, UserEmail: email, UserName: name})
	}
	return out, total, rows.Err()
}

func ExecutionStatusCounts(ctx context.Context, q Q) (map[string]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT status, COUNT(*) FROM split_executions GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var s string
		var n int64
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

// ExecutionTotalsBetween aggregates a user's split activity in a half-open
// [from,to) millisecond window.
func ExecutionTotalsBetween(ctx context.Context, q Q, userID string, from, to int64) (count, allocated, remainder int64, err error) {
	err = q.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(total_allocated),0), COALESCE(SUM(remainder),0)
		FROM split_executions WHERE user_id=? AND created_at>=? AND created_at<?`,
		userID, from, to).Scan(&count, &allocated, &remainder)
	return count, allocated, remainder, err
}

// ---- Execution items ----

const itemColumns = `id,execution_id,rule_id,rule_name,destination_type,destination_id,destination_name,
	allocation_method,requested_amount,available_amount,allocated_amount,priority,status,skip_reason,
	transaction_id,provider_ref,created_at`

func scanItem(s scanner) (*model.SplitExecutionItem, error) {
	var it model.SplitExecutionItem
	err := s.Scan(&it.ID, &it.ExecutionID, &it.RuleID, &it.RuleName, &it.DestinationType, &it.DestinationID,
		&it.DestinationName, &it.AllocationMethod, &it.RequestedAmount, &it.AvailableAmount,
		&it.AllocatedAmount, &it.Priority, &it.Status, &it.SkipReason, &it.TransactionID, &it.ProviderRef, &it.CreatedAt)
	return &it, err
}

func AddExecutionItem(ctx context.Context, q Q, it *model.SplitExecutionItem) error {
	_, err := q.ExecContext(ctx, `INSERT INTO split_execution_items (`+itemColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		it.ID, it.ExecutionID, it.RuleID, it.RuleName, it.DestinationType, it.DestinationID,
		it.DestinationName, it.AllocationMethod, it.RequestedAmount, it.AvailableAmount,
		it.AllocatedAmount, it.Priority, it.Status, it.SkipReason, it.TransactionID, it.ProviderRef, it.CreatedAt)
	return err
}

func UpdateExecutionItem(ctx context.Context, q Q, it *model.SplitExecutionItem) error {
	_, err := q.ExecContext(ctx, `UPDATE split_execution_items SET status=?, allocated_amount=?,
		skip_reason=?, transaction_id=?, provider_ref=? WHERE id=?`,
		it.Status, it.AllocatedAmount, it.SkipReason, it.TransactionID, it.ProviderRef, it.ID)
	return err
}

func ListExecutionItems(ctx context.Context, q Q, executionID string) ([]model.SplitExecutionItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+itemColumns+` FROM split_execution_items
		WHERE execution_id=? ORDER BY priority ASC, created_at ASC`, executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.SplitExecutionItem
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

func GetExecutionItem(ctx context.Context, q Q, id string) (*model.SplitExecutionItem, error) {
	it, err := scanItem(q.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM split_execution_items WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return it, err
}
