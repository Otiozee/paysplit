package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/ids"
	"paysplit/internal/model"
)

// Ledger directions.
const (
	Debit  = "debit"
	Credit = "credit"
)

// EntryInput is one leg of a balanced journal posting.
type EntryInput struct {
	AccountCode string
	Direction   string
	Amount      int64
}

// SalaryAccountCode / WalletAccountCode are the stable ledger account codes for
// user-owned funds.
func SalaryAccountCode(id string) string { return "salary:" + id }
func WalletAccountCode(id string) string { return "wallet:" + id }

// EnsureAccount returns the account for code, creating it if required. It must
// be called inside a transaction when creating.
func EnsureAccount(ctx context.Context, q Q, code, typ, ownerType, ownerID, currency string) (*model.LedgerAccount, error) {
	a, err := GetAccountByCode(ctx, q, code)
	if err == nil {
		return a, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	a = &model.LedgerAccount{
		ID: ids.New(), Code: code, Type: typ, OwnerType: ownerType,
		OwnerID: ownerID, Currency: currency, CreatedAt: Now(),
	}
	_, err = q.ExecContext(ctx, `INSERT INTO ledger_accounts (id,code,type,owner_type,owner_id,currency,created_at)
		VALUES (?,?,?,?,?,?,?)`, a.ID, a.Code, a.Type, a.OwnerType, a.OwnerID, a.Currency, a.CreatedAt)
	if err != nil {
		if IsUniqueViolation(err) {
			return GetAccountByCode(ctx, q, code)
		}
		return nil, err
	}
	return a, nil
}

func GetAccountByCode(ctx context.Context, q Q, code string) (*model.LedgerAccount, error) {
	var a model.LedgerAccount
	err := q.QueryRowContext(ctx, `SELECT id,code,type,owner_type,owner_id,currency,created_at
		FROM ledger_accounts WHERE code=?`, code).
		Scan(&a.ID, &a.Code, &a.Type, &a.OwnerType, &a.OwnerID, &a.Currency, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &a, err
}

// PostEntries validates and writes a balanced set of ledger legs for a
// transaction. Debits must equal credits.
func PostEntries(ctx context.Context, q Q, txID, currency string, entries []EntryInput) error {
	if len(entries) < 2 {
		return errors.New("ledger posting requires at least two entries")
	}
	var debits, credits int64
	for _, e := range entries {
		if e.Amount <= 0 {
			return errors.New("ledger entry amount must be positive")
		}
		switch e.Direction {
		case Debit:
			debits += e.Amount
		case Credit:
			credits += e.Amount
		default:
			return errors.New("invalid ledger direction")
		}
	}
	if debits != credits {
		return errors.New("unbalanced ledger posting")
	}
	now := Now()
	for _, e := range entries {
		acc, err := GetAccountByCode(ctx, q, e.AccountCode)
		if err != nil {
			return err
		}
		_, err = q.ExecContext(ctx, `INSERT INTO ledger_entries
			(id,transaction_id,account_id,account_code,direction,amount,currency,created_at)
			VALUES (?,?,?,?,?,?,?,?)`,
			ids.New(), txID, acc.ID, e.AccountCode, e.Direction, e.Amount, currency, now)
		if err != nil {
			return err
		}
	}
	return nil
}

// AccountBalance returns the balance in minor units using the account's normal
// side: debit-normal for assets/expenses, credit-normal for liabilities/income.
func AccountBalance(ctx context.Context, q Q, code string) (int64, error) {
	var bal int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE
			WHEN a.type IN ('asset','expense') THEN
				CASE WHEN e.direction='debit' THEN e.amount ELSE -e.amount END
			ELSE
				CASE WHEN e.direction='credit' THEN e.amount ELSE -e.amount END
		END),0)
		FROM ledger_entries e JOIN ledger_accounts a ON a.code=e.account_code
		WHERE e.account_code=?`, code).Scan(&bal)
	return bal, err
}

func SalaryBalance(ctx context.Context, q Q, salaryAccountID string) (int64, error) {
	return AccountBalance(ctx, q, SalaryAccountCode(salaryAccountID))
}

func WalletBalance(ctx context.Context, q Q, walletID string) (int64, error) {
	return AccountBalance(ctx, q, WalletAccountCode(walletID))
}

func PlatformTotal(ctx context.Context, q Q, accountCode string) (int64, error) {
	return AccountBalance(ctx, q, accountCode)
}

// ---- Transactions ----

const txColumns = `id,reference,user_id,type,status,amount,fee,currency,source,destination,
	destination_type,destination_id,description,provider,provider_ref,salary_payment_id,execution_id,
	execution_item_id,reversed_transaction_id,idempotency_key,metadata,created_at,updated_at,completed_at`

func scanTransaction(s scanner) (*model.Transaction, error) {
	var t model.Transaction
	var idem sql.NullString
	var completed sql.NullInt64
	err := s.Scan(&t.ID, &t.Reference, &t.UserID, &t.Type, &t.Status, &t.Amount, &t.Fee, &t.Currency,
		&t.Source, &t.Destination, &t.DestinationType, &t.DestinationID, &t.Description, &t.Provider,
		&t.ProviderRef, &t.SalaryPaymentID, &t.ExecutionID, &t.ExecutionItemID, &t.ReversedTransactionID,
		&idem, &t.Metadata, &t.CreatedAt, &t.UpdatedAt, &completed)
	if err != nil {
		return nil, err
	}
	t.IdempotencyKey = idem.String
	t.CompletedAt = nullableInt(completed)
	return &t, nil
}

func CreateTransaction(ctx context.Context, q Q, t *model.Transaction) error {
	var idem any
	if t.IdempotencyKey != "" {
		idem = t.IdempotencyKey
	}
	_, err := q.ExecContext(ctx, `INSERT INTO transactions (`+txColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.Reference, t.UserID, t.Type, t.Status, t.Amount, t.Fee, t.Currency, t.Source,
		t.Destination, t.DestinationType, t.DestinationID, t.Description, t.Provider, t.ProviderRef,
		t.SalaryPaymentID, t.ExecutionID, t.ExecutionItemID, t.ReversedTransactionID, idem, t.Metadata,
		t.CreatedAt, t.UpdatedAt, nullableIntFrom(t.CompletedAt))
	return err
}

func GetTransactionByID(ctx context.Context, q Q, id string) (*model.Transaction, error) {
	t, err := scanTransaction(q.QueryRowContext(ctx, `SELECT `+txColumns+` FROM transactions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func GetTransactionByReference(ctx context.Context, q Q, ref string) (*model.Transaction, error) {
	t, err := scanTransaction(q.QueryRowContext(ctx, `SELECT `+txColumns+` FROM transactions WHERE reference=?`, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func GetTransactionByIdempotencyKey(ctx context.Context, q Q, key string) (*model.Transaction, error) {
	t, err := scanTransaction(q.QueryRowContext(ctx, `SELECT `+txColumns+` FROM transactions WHERE idempotency_key=?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func UpdateTransaction(ctx context.Context, q Q, t *model.Transaction) error {
	_, err := q.ExecContext(ctx, `UPDATE transactions SET status=?, provider_ref=?, metadata=?, updated_at=?, completed_at=? WHERE id=?`,
		t.Status, t.ProviderRef, t.Metadata, t.UpdatedAt, nullableIntFrom(t.CompletedAt), t.ID)
	return err
}

// TxFilter drives both user statements and admin transaction listings.
type TxFilter struct {
	UserID        string
	Type          string
	Status        string
	Search        string
	DestinationID string
	From          *int64
	To            *int64
	Limit         int
	Offset        int
}

func ListTransactions(ctx context.Context, q Q, f TxFilter) ([]model.Transaction, int64, error) {
	where := "WHERE 1=1"
	args := []any{}
	if f.UserID != "" {
		where += " AND user_id=?"
		args = append(args, f.UserID)
	}
	if f.Type != "" {
		where += " AND type=?"
		args = append(args, f.Type)
	}
	if f.Status != "" {
		where += " AND status=?"
		args = append(args, f.Status)
	}
	if f.DestinationID != "" {
		where += " AND destination_id=?"
		args = append(args, f.DestinationID)
	}
	if f.Search = strings.TrimSpace(f.Search); f.Search != "" {
		where += " AND (reference LIKE ? OR description LIKE ? OR provider_ref LIKE ?)"
		like := "%" + f.Search + "%"
		args = append(args, like, like, like)
	}
	if f.From != nil {
		where += " AND created_at >= ?"
		args = append(args, *f.From)
	}
	if f.To != nil {
		where += " AND created_at <= ?"
		args = append(args, *f.To)
	}
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM transactions `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.Limit, f.Offset)
	rows, err := q.QueryContext(ctx, `SELECT `+txColumns+` FROM transactions `+where+`
		ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.Transaction
	for rows.Next() {
		t, err := scanTransaction(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, rows.Err()
}

func GetTransactionBySalaryPayment(ctx context.Context, q Q, paymentID, txType string) (*model.Transaction, error) {
	t, err := scanTransaction(q.QueryRowContext(ctx, `SELECT `+txColumns+` FROM transactions
		WHERE salary_payment_id=? AND type=? ORDER BY created_at ASC LIMIT 1`, paymentID, txType))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func TotalWalletBalances(ctx context.Context, q Q) (int64, error) {
	var bal int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN e.direction='credit' THEN e.amount ELSE -e.amount END),0)
		FROM ledger_entries e JOIN ledger_accounts a ON a.id=e.account_id
		WHERE a.owner_type='wallet'`).Scan(&bal)
	return bal, err
}

// UserWalletBalance sums every wallet account owned by the user.
func UserWalletBalance(ctx context.Context, q Q, userID string) (int64, error) {
	var bal int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN e.direction='credit' THEN e.amount ELSE -e.amount END),0)
		FROM ledger_entries e JOIN ledger_accounts a ON a.id=e.account_id
		WHERE a.owner_type='wallet' AND a.owner_id IN (SELECT id FROM wallets WHERE user_id=?)`, userID).Scan(&bal)
	return bal, err
}

func TotalSalaryBalances(ctx context.Context, q Q) (int64, error) {
	var bal int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN e.direction='credit' THEN e.amount ELSE -e.amount END),0)
		FROM ledger_entries e JOIN ledger_accounts a ON a.id=e.account_id
		WHERE a.owner_type='salary'`).Scan(&bal)
	return bal, err
}

func ListLedgerEntries(ctx context.Context, q Q, txID string) ([]model.LedgerEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,transaction_id,account_id,account_code,direction,amount,currency,created_at
		FROM ledger_entries WHERE transaction_id=? ORDER BY created_at ASC`, txID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.LedgerEntry
	for rows.Next() {
		var e model.LedgerEntry
		if err := rows.Scan(&e.ID, &e.TransactionID, &e.AccountID, &e.AccountCode, &e.Direction,
			&e.Amount, &e.Currency, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
