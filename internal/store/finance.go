package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/model"
)

// ---- Salary accounts ----

const salaryAccountColumns = `id,user_id,provider,provider_ref,status,currency,account_number,
	account_name,bank_name,bank_code,failure_reason,created_at,updated_at`

func scanSalaryAccount(s scanner) (*model.SalaryAccount, error) {
	var a model.SalaryAccount
	err := s.Scan(&a.ID, &a.UserID, &a.Provider, &a.ProviderRef, &a.Status, &a.Currency,
		&a.AccountNumber, &a.AccountName, &a.BankName, &a.BankCode, &a.FailureReason, &a.CreatedAt, &a.UpdatedAt)
	return &a, err
}

func CreateSalaryAccount(ctx context.Context, q Q, a *model.SalaryAccount) error {
	_, err := q.ExecContext(ctx, `INSERT INTO salary_accounts (`+salaryAccountColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.UserID, a.Provider, a.ProviderRef, a.Status,
		a.Currency, a.AccountNumber, a.AccountName, a.BankName, a.BankCode, a.FailureReason, a.CreatedAt, a.UpdatedAt)
	return err
}

func GetSalaryAccountByID(ctx context.Context, q Q, id string) (*model.SalaryAccount, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryAccountColumns+` FROM salary_accounts WHERE id=?`, id)
	a, err := scanSalaryAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

func GetSalaryAccountByUser(ctx context.Context, q Q, userID string) (*model.SalaryAccount, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryAccountColumns+` FROM salary_accounts WHERE user_id=?`, userID)
	a, err := scanSalaryAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

func GetSalaryAccountByProviderRef(ctx context.Context, q Q, provider, ref string) (*model.SalaryAccount, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryAccountColumns+` FROM salary_accounts WHERE provider=? AND provider_ref=?`, provider, ref)
	a, err := scanSalaryAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

func GetSalaryAccountByAccountNumber(ctx context.Context, q Q, provider, accountNumber string) (*model.SalaryAccount, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryAccountColumns+` FROM salary_accounts WHERE provider=? AND account_number=?`, provider, accountNumber)
	a, err := scanSalaryAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

func UpdateSalaryAccount(ctx context.Context, q Q, a *model.SalaryAccount) error {
	_, err := q.ExecContext(ctx, `UPDATE salary_accounts SET provider_ref=?, status=?, currency=?,
		account_number=?, account_name=?, bank_name=?, bank_code=?, failure_reason=?, updated_at=? WHERE id=?`,
		a.ProviderRef, a.Status, a.Currency, a.AccountNumber, a.AccountName, a.BankName,
		a.BankCode, a.FailureReason, a.UpdatedAt, a.ID)
	return err
}

// ---- Salary payments ----

const salaryPaymentColumns = `id,user_id,salary_account_id,provider,provider_ref,idempotency_key,
	amount,amount_paid,fee,currency,status,source,admin_run_id,sender_name,paid_at,created_at,updated_at`

func scanSalaryPayment(s scanner) (*model.SalaryPayment, error) {
	var p model.SalaryPayment
	var idem sql.NullString
	var paidAt sql.NullInt64
	err := s.Scan(&p.ID, &p.UserID, &p.SalaryAccountID, &p.Provider, &p.ProviderRef, &idem,
		&p.Amount, &p.AmountPaid, &p.Fee, &p.Currency, &p.Status, &p.Source, &p.AdminRunID,
		&p.SenderName, &paidAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	p.IdempotencyKey = idem.String
	p.PaidAt = nullableInt(paidAt)
	return &p, nil
}

func CreateSalaryPayment(ctx context.Context, q Q, p *model.SalaryPayment) error {
	var idem any
	if p.IdempotencyKey != "" {
		idem = p.IdempotencyKey
	}
	_, err := q.ExecContext(ctx, `INSERT INTO salary_payments (`+salaryPaymentColumns+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.UserID, p.SalaryAccountID, p.Provider, p.ProviderRef, idem, p.Amount, p.AmountPaid,
		p.Fee, p.Currency, p.Status, p.Source, p.AdminRunID, p.SenderName, nullableIntFrom(p.PaidAt),
		p.CreatedAt, p.UpdatedAt)
	return err
}

func GetSalaryPaymentByID(ctx context.Context, q Q, id string) (*model.SalaryPayment, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryPaymentColumns+` FROM salary_payments WHERE id=?`, id)
	p, err := scanSalaryPayment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

func GetSalaryPaymentByProviderRef(ctx context.Context, q Q, provider, ref string) (*model.SalaryPayment, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryPaymentColumns+` FROM salary_payments WHERE provider=? AND provider_ref=?`, provider, ref)
	p, err := scanSalaryPayment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

func GetSalaryPaymentByIdempotencyKey(ctx context.Context, q Q, key string) (*model.SalaryPayment, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryPaymentColumns+` FROM salary_payments WHERE idempotency_key=?`, key)
	p, err := scanSalaryPayment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

func UpdateSalaryPayment(ctx context.Context, q Q, p *model.SalaryPayment) error {
	_, err := q.ExecContext(ctx, `UPDATE salary_payments SET amount=?, amount_paid=?, fee=?, status=?,
		admin_run_id=?, sender_name=?, paid_at=?, updated_at=? WHERE id=?`,
		p.Amount, p.AmountPaid, p.Fee, p.Status, p.AdminRunID, p.SenderName,
		nullableIntFrom(p.PaidAt), p.UpdatedAt, p.ID)
	return err
}

func ListSalaryPaymentsByUser(ctx context.Context, q Q, userID string, limit, offset int) ([]model.SalaryPayment, int64, error) {
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM salary_payments WHERE user_id=?`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, `SELECT `+salaryPaymentColumns+` FROM salary_payments WHERE user_id=?
		ORDER BY created_at DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.SalaryPayment
	for rows.Next() {
		p, err := scanSalaryPayment(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, rows.Err()
}

func LatestConfirmedSalaryPayment(ctx context.Context, q Q, userID string) (*model.SalaryPayment, error) {
	row := q.QueryRowContext(ctx, `SELECT `+salaryPaymentColumns+` FROM salary_payments
		WHERE user_id=? AND status='confirmed' ORDER BY paid_at DESC, created_at DESC LIMIT 1`, userID)
	p, err := scanSalaryPayment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// PaymentsAwaitingAuto returns confirmed payments that still have no automatic
// execution. It is the scheduler's catch-up query and is safe to run repeatedly.
func PaymentsAwaitingAuto(ctx context.Context, q Q, limit int) ([]model.SalaryPayment, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+salaryPaymentColumns+` FROM salary_payments p
		WHERE p.status='confirmed'
		AND NOT EXISTS (SELECT 1 FROM split_executions e WHERE e.salary_payment_id=p.id AND e.trigger_type='automatic')
		ORDER BY p.paid_at ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.SalaryPayment
	for rows.Next() {
		p, err := scanSalaryPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func TotalConfirmedSalary(ctx context.Context, q Q) (int64, error) {
	var total int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_paid),0) FROM salary_payments WHERE status='confirmed'`).Scan(&total)
	return total, err
}

// ConfirmedSalaryTotalBetween totals confirmed salary credits for one user in a
// half-open [from,to) millisecond window, using the paid time when available.
func ConfirmedSalaryTotalBetween(ctx context.Context, q Q, userID string, from, to int64) (int64, error) {
	var total int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_paid),0) FROM salary_payments
		WHERE user_id=? AND status='confirmed'
		AND COALESCE(paid_at, created_at)>=? AND COALESCE(paid_at, created_at)<?`,
		userID, from, to).Scan(&total)
	return total, err
}

// UsersWithConfirmedSalaryBetween returns active users with at least one
// confirmed salary credit in the window. It powers the monthly summary job.
func UsersWithConfirmedSalaryBetween(ctx context.Context, q Q, from, to int64) ([]model.User, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+prefixColumns(userColumns, "u")+` FROM users u
		WHERE u.status='active' AND EXISTS (
			SELECT 1 FROM salary_payments p WHERE p.user_id=u.id AND p.status='confirmed'
			AND COALESCE(p.paid_at, p.created_at)>=? AND COALESCE(p.paid_at, p.created_at)<?)
		ORDER BY u.created_at ASC`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func HasAutomaticExecution(ctx context.Context, q Q, paymentID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM split_executions WHERE salary_payment_id=? AND trigger_type='automatic'`, paymentID).Scan(&n)
	return n > 0, err
}

// AdminSalaryTransaction is a salary payment joined with its owner for the
// platform-wide admin view.
type AdminSalaryTransaction struct {
	Payment   model.SalaryPayment
	UserEmail string
	UserName  string
}

func AdminListSalaryPayments(ctx context.Context, q Q, search, status string, from, to *int64, limit, offset int) ([]AdminSalaryTransaction, int64, error) {
	where := "WHERE 1=1"
	args := []any{}
	if search = strings.TrimSpace(search); search != "" {
		where += " AND (u.email LIKE ? OR u.first_name LIKE ? OR u.last_name LIKE ? OR p.provider_ref LIKE ?)"
		like := "%" + search + "%"
		args = append(args, like, like, like, like)
	}
	if status != "" {
		where += " AND p.status=?"
		args = append(args, status)
	}
	if from != nil {
		where += " AND p.created_at >= ?"
		args = append(args, *from)
	}
	if to != nil {
		where += " AND p.created_at <= ?"
		args = append(args, *to)
	}
	base := ` FROM salary_payments p JOIN users u ON u.id=p.user_id ` + where
	var total int64
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*)`+base, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := q.QueryContext(ctx, `SELECT `+prefixColumns(salaryPaymentColumns, "p")+`, u.email, u.first_name || ' ' || u.last_name`+base+`
		ORDER BY p.created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AdminSalaryTransaction
	for rows.Next() {
		var p model.SalaryPayment
		var idem sql.NullString
		var paidAt sql.NullInt64
		var email, name string
		if err := rows.Scan(&p.ID, &p.UserID, &p.SalaryAccountID, &p.Provider, &p.ProviderRef, &idem,
			&p.Amount, &p.AmountPaid, &p.Fee, &p.Currency, &p.Status, &p.Source, &p.AdminRunID, &p.SenderName,
			&paidAt, &p.CreatedAt, &p.UpdatedAt, &email, &name); err != nil {
			return nil, 0, err
		}
		p.IdempotencyKey = idem.String
		p.PaidAt = nullableInt(paidAt)
		out = append(out, AdminSalaryTransaction{Payment: p, UserEmail: email, UserName: name})
	}
	return out, total, rows.Err()
}

func prefixColumns(cols, alias string) string {
	parts := strings.Split(cols, ",")
	for i := range parts {
		parts[i] = alias + "." + strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ",")
}

// ---- Wallets ----

const walletColumns = `id,user_id,name,category,target_amount,description,status,created_at,updated_at`

func scanWallet(s scanner) (*model.Wallet, error) {
	var w model.Wallet
	var target sql.NullInt64
	err := s.Scan(&w.ID, &w.UserID, &w.Name, &w.Category, &target, &w.Description, &w.Status, &w.CreatedAt, &w.UpdatedAt)
	if err != nil {
		return nil, err
	}
	w.TargetAmount = nullableInt(target)
	return &w, nil
}

func CreateWallet(ctx context.Context, q Q, w *model.Wallet) error {
	_, err := q.ExecContext(ctx, `INSERT INTO wallets (`+walletColumns+`) VALUES (?,?,?,?,?,?,?,?,?)`,
		w.ID, w.UserID, w.Name, w.Category, nullableIntFrom(w.TargetAmount), w.Description, w.Status, w.CreatedAt, w.UpdatedAt)
	return err
}

func GetWallet(ctx context.Context, q Q, userID, id string) (*model.Wallet, error) {
	row := q.QueryRowContext(ctx, `SELECT `+walletColumns+` FROM wallets WHERE id=? AND user_id=?`, id, userID)
	w, err := scanWallet(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

func ListWallets(ctx context.Context, q Q, userID string, includeArchived bool) ([]model.Wallet, error) {
	query := `SELECT ` + walletColumns + ` FROM wallets WHERE user_id=?`
	if !includeArchived {
		query += ` AND status!='archived'`
	}
	query += ` ORDER BY created_at ASC`
	rows, err := q.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Wallet
	for rows.Next() {
		w, err := scanWallet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

func UpdateWallet(ctx context.Context, q Q, w *model.Wallet) error {
	_, err := q.ExecContext(ctx, `UPDATE wallets SET name=?, category=?, target_amount=?, description=?, status=?, updated_at=? WHERE id=? AND user_id=?`,
		w.Name, w.Category, nullableIntFrom(w.TargetAmount), w.Description, w.Status, w.UpdatedAt, w.ID, w.UserID)
	return err
}

func CountWallets(ctx context.Context, q Q, userID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM wallets WHERE user_id=? AND status!='archived'`, userID).Scan(&n)
	return n, err
}

// ---- Beneficiaries ----

const beneficiaryColumns = `id,user_id,name,category,bank_code,bank_name,account_number,account_name,narration,status,created_at,updated_at`

func scanBeneficiary(s scanner) (*model.Beneficiary, error) {
	var b model.Beneficiary
	err := s.Scan(&b.ID, &b.UserID, &b.Name, &b.Category, &b.BankCode, &b.BankName, &b.AccountNumber,
		&b.AccountName, &b.Narration, &b.Status, &b.CreatedAt, &b.UpdatedAt)
	return &b, err
}

func CreateBeneficiary(ctx context.Context, q Q, b *model.Beneficiary) error {
	_, err := q.ExecContext(ctx, `INSERT INTO beneficiaries (`+beneficiaryColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.UserID, b.Name, b.Category, b.BankCode, b.BankName, b.AccountNumber, b.AccountName,
		b.Narration, b.Status, b.CreatedAt, b.UpdatedAt)
	return err
}

func GetBeneficiary(ctx context.Context, q Q, userID, id string) (*model.Beneficiary, error) {
	row := q.QueryRowContext(ctx, `SELECT `+beneficiaryColumns+` FROM beneficiaries WHERE id=? AND user_id=?`, id, userID)
	b, err := scanBeneficiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func FindBeneficiaryByAccount(ctx context.Context, q Q, userID, bankCode, accountNumber string) (*model.Beneficiary, error) {
	row := q.QueryRowContext(ctx, `SELECT `+beneficiaryColumns+` FROM beneficiaries
		WHERE user_id=? AND bank_code=? AND account_number=? AND status!='archived'`, userID, bankCode, accountNumber)
	b, err := scanBeneficiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func ListBeneficiaries(ctx context.Context, q Q, userID string, includeArchived bool) ([]model.Beneficiary, error) {
	query := `SELECT ` + beneficiaryColumns + ` FROM beneficiaries WHERE user_id=?`
	if !includeArchived {
		query += ` AND status!='archived'`
	}
	query += ` ORDER BY created_at ASC`
	rows, err := q.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Beneficiary
	for rows.Next() {
		b, err := scanBeneficiary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func UpdateBeneficiary(ctx context.Context, q Q, b *model.Beneficiary) error {
	_, err := q.ExecContext(ctx, `UPDATE beneficiaries SET name=?, category=?, bank_code=?, bank_name=?,
		account_number=?, account_name=?, narration=?, status=?, updated_at=? WHERE id=? AND user_id=?`,
		b.Name, b.Category, b.BankCode, b.BankName, b.AccountNumber, b.AccountName, b.Narration,
		b.Status, b.UpdatedAt, b.ID, b.UserID)
	return err
}

func CountBeneficiaries(ctx context.Context, q Q, userID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM beneficiaries WHERE user_id=? AND status!='archived'`, userID).Scan(&n)
	return n, err
}

// ---- Split rules ----

const ruleColumns = `id,user_id,name,destination_type,destination_id,allocation_method,fixed_amount,percentage_bps,priority,status,created_at,updated_at`

func scanRule(s scanner) (*model.SplitRule, error) {
	var r model.SplitRule
	var fixed, pct sql.NullInt64
	err := s.Scan(&r.ID, &r.UserID, &r.Name, &r.DestinationType, &r.DestinationID, &r.AllocationMethod,
		&fixed, &pct, &r.Priority, &r.Status, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	r.FixedAmount = nullableInt(fixed)
	r.PercentageBPS = nullableInt(pct)
	return &r, nil
}

func CreateRule(ctx context.Context, q Q, r *model.SplitRule) error {
	_, err := q.ExecContext(ctx, `INSERT INTO split_rules (`+ruleColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.UserID, r.Name, r.DestinationType, r.DestinationID, r.AllocationMethod,
		nullableIntFrom(r.FixedAmount), nullableIntFrom(r.PercentageBPS), r.Priority, r.Status, r.CreatedAt, r.UpdatedAt)
	return err
}

func GetRule(ctx context.Context, q Q, userID, id string) (*model.SplitRule, error) {
	row := q.QueryRowContext(ctx, `SELECT `+ruleColumns+` FROM split_rules WHERE id=? AND user_id=?`, id, userID)
	r, err := scanRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func RuleForDestination(ctx context.Context, q Q, userID, destType, destID string) (*model.SplitRule, error) {
	row := q.QueryRowContext(ctx, `SELECT `+ruleColumns+` FROM split_rules WHERE user_id=? AND destination_type=? AND destination_id=?`,
		userID, destType, destID)
	r, err := scanRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func ListRules(ctx context.Context, q Q, userID, status string) ([]model.SplitRule, error) {
	query := `SELECT ` + ruleColumns + ` FROM split_rules WHERE user_id=?`
	args := []any{userID}
	if status != "" {
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY priority ASC, created_at ASC`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.SplitRule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func ActiveRules(ctx context.Context, q Q, userID string) ([]model.SplitRule, error) {
	return ListRules(ctx, q, userID, model.StatusActive)
}

func UpdateRule(ctx context.Context, q Q, r *model.SplitRule) error {
	_, err := q.ExecContext(ctx, `UPDATE split_rules SET name=?, allocation_method=?, fixed_amount=?,
		percentage_bps=?, priority=?, status=?, updated_at=? WHERE id=? AND user_id=?`,
		r.Name, r.AllocationMethod, nullableIntFrom(r.FixedAmount), nullableIntFrom(r.PercentageBPS),
		r.Priority, r.Status, r.UpdatedAt, r.ID, r.UserID)
	return err
}

func DeleteRule(ctx context.Context, q Q, userID, id string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM split_rules WHERE id=? AND user_id=?`, id, userID)
	return err
}

func CountRules(ctx context.Context, q Q, userID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM split_rules WHERE user_id=?`, userID).Scan(&n)
	return n, err
}
