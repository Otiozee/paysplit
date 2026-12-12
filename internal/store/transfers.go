package store

import (
	"context"
	"database/sql"
	"errors"

	"paysplit/internal/model"
)

const transferColumns = `id,user_id,beneficiary_id,execution_id,execution_item_id,transaction_id,
	provider,provider_ref,idempotency_key,amount,fee,currency,status,recipient_bank_code,recipient_bank_name,
	recipient_account_number,recipient_account_name,narration,failure_reason,attempts,last_attempt_at,
	provider_payload,created_at,updated_at,completed_at`

func scanTransfer(s scanner) (*model.Transfer, error) {
	var t model.Transfer
	var lastAttempt, completed sql.NullInt64
	err := s.Scan(&t.ID, &t.UserID, &t.BeneficiaryID, &t.ExecutionID, &t.ExecutionItemID, &t.TransactionID,
		&t.Provider, &t.ProviderRef, &t.IdempotencyKey, &t.Amount, &t.Fee, &t.Currency, &t.Status,
		&t.RecipientBankCode, &t.RecipientBankName, &t.RecipientAccountNumber, &t.RecipientAccountName,
		&t.Narration, &t.FailureReason, &t.Attempts, &lastAttempt, &t.ProviderPayload, &t.CreatedAt,
		&t.UpdatedAt, &completed)
	if err != nil {
		return nil, err
	}
	t.LastAttemptAt = nullableInt(lastAttempt)
	t.CompletedAt = nullableInt(completed)
	return &t, nil
}

func CreateTransfer(ctx context.Context, q Q, t *model.Transfer) error {
	_, err := q.ExecContext(ctx, `INSERT INTO transfers (`+transferColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.UserID, t.BeneficiaryID, t.ExecutionID, t.ExecutionItemID, t.TransactionID,
		t.Provider, t.ProviderRef, t.IdempotencyKey, t.Amount, t.Fee, t.Currency, t.Status,
		t.RecipientBankCode, t.RecipientBankName, t.RecipientAccountNumber, t.RecipientAccountName,
		t.Narration, t.FailureReason, t.Attempts, nullableIntFrom(t.LastAttemptAt), t.ProviderPayload,
		t.CreatedAt, t.UpdatedAt, nullableIntFrom(t.CompletedAt))
	return err
}

func GetTransferByID(ctx context.Context, q Q, id string) (*model.Transfer, error) {
	t, err := scanTransfer(q.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM transfers WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func GetTransferForUser(ctx context.Context, q Q, userID, id string) (*model.Transfer, error) {
	t, err := scanTransfer(q.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM transfers WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func GetTransferByProviderRef(ctx context.Context, q Q, provider, ref string) (*model.Transfer, error) {
	t, err := scanTransfer(q.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM transfers WHERE provider=? AND provider_ref=?`, provider, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func GetTransferByIdempotencyKey(ctx context.Context, q Q, key string) (*model.Transfer, error) {
	t, err := scanTransfer(q.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM transfers WHERE idempotency_key=?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func GetTransferByExecutionItem(ctx context.Context, q Q, itemID string) (*model.Transfer, error) {
	t, err := scanTransfer(q.QueryRowContext(ctx, `SELECT `+transferColumns+` FROM transfers WHERE execution_item_id=? ORDER BY created_at DESC LIMIT 1`, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func UpdateTransfer(ctx context.Context, q Q, t *model.Transfer) error {
	_, err := q.ExecContext(ctx, `UPDATE transfers SET status=?, failure_reason=?, attempts=?, last_attempt_at=?,
		provider_payload=?, fee=?, updated_at=?, completed_at=? WHERE id=?`,
		t.Status, t.FailureReason, t.Attempts, nullableIntFrom(t.LastAttemptAt), t.ProviderPayload,
		t.Fee, t.UpdatedAt, nullableIntFrom(t.CompletedAt), t.ID)
	return err
}

// ListUnsettledTransfers returns transfers the reconciler should check.
func ListUnsettledTransfers(ctx context.Context, q Q, limit int) ([]model.Transfer, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+transferColumns+` FROM transfers
		WHERE status IN ('pending','processing') ORDER BY created_at ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Transfer
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func ListTransfersByExecution(ctx context.Context, q Q, executionID string) ([]model.Transfer, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+transferColumns+` FROM transfers WHERE execution_id=? ORDER BY created_at ASC`, executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Transfer
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func CountTransfersByStatus(ctx context.Context, q Q, status string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM transfers WHERE status=?`, status).Scan(&n)
	return n, err
}

func ListTransfersByBeneficiary(ctx context.Context, q Q, userID, beneficiaryID string, limit, offset int) ([]model.Transfer, int64, error) {
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM transfers WHERE user_id=? AND beneficiary_id=?`,
		userID, beneficiaryID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, `SELECT `+transferColumns+` FROM transfers
		WHERE user_id=? AND beneficiary_id=? ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		userID, beneficiaryID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.Transfer
	for rows.Next() {
		t, err := scanTransfer(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, rows.Err()
}
