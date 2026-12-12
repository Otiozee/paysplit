package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/money"
	"paysplit/internal/store"
)

type WalletView struct {
	*model.Wallet
	Balance     int64 `json:"balance"`
	ProgressBPS int64 `json:"progressBps"`
}

type CreateWalletInput struct {
	Name         string `json:"name"`
	Category     string `json:"category"`
	TargetAmount *int64 `json:"targetAmount"`
	Description  string `json:"description"`
}

type UpdateWalletInput struct {
	Name         string `json:"name"`
	Category     string `json:"category"`
	TargetAmount *int64 `json:"targetAmount"`
	Description  string `json:"description"`
	Status       string `json:"status"`
}

var walletCategories = map[string]bool{
	"savings": true, "emergency": true, "rent": true, "bills": true,
	"education": true, "travel": true, "investment": true, "other": true,
	"needs": true, "wants": true, "goals": true,
}

func normalizeCategory(raw string) (string, *httpx.APIError) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "", httpx.BadRequest("invalid_category", "Wallet category is required.")
	}
	if !walletCategories[v] {
		return "", httpx.BadRequest("invalid_category", "Category must be one of savings, emergency, rent, bills, education, travel, investment or other.")
	}
	return v, nil
}

func validateWalletFields(name, description string, target *int64) (string, string, *httpx.APIError) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return "", "", httpx.BadRequest("invalid_name", "Wallet name is required and must be 80 characters or fewer.")
	}
	description = strings.TrimSpace(description)
	if len([]rune(description)) > 500 {
		return "", "", httpx.BadRequest("invalid_description", "Description must be 500 characters or fewer.")
	}
	if target != nil && *target <= 0 {
		return "", "", httpx.BadRequest("invalid_target", "Target amount must be positive.")
	}
	return name, description, nil
}

func (s *Service) walletView(ctx context.Context, w *model.Wallet) (*WalletView, error) {
	balance, err := store.WalletBalance(ctx, s.DB, w.ID)
	if err != nil {
		return nil, s.internal(ctx, "wallet_balance", err)
	}
	view := &WalletView{Wallet: w, Balance: balance}
	if w.TargetAmount != nil && *w.TargetAmount > 0 {
		view.ProgressBPS = balance * 10000 / *w.TargetAmount
		if view.ProgressBPS > 10000 {
			view.ProgressBPS = 10000
		}
	}
	return view, nil
}

func (s *Service) CreateWallet(ctx context.Context, user *model.User, in CreateWalletInput, ip string) (*WalletView, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	name, description, apiErr := validateWalletFields(in.Name, in.Description, in.TargetAmount)
	if apiErr != nil {
		return nil, apiErr
	}
	category, apiErr := normalizeCategory(in.Category)
	if apiErr != nil {
		return nil, apiErr
	}
	now := s.now()
	w := &model.Wallet{
		ID: ids.New(), UserID: user.ID, Name: name, Category: category, TargetAmount: in.TargetAmount,
		Description: description, Status: model.StatusActive, CreatedAt: now, UpdatedAt: now,
	}
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.CreateWallet(ctx, tx, w); err != nil {
			return err
		}
		if _, err := store.EnsureAccount(ctx, tx, store.WalletAccountCode(w.ID), "liability", "wallet", w.ID, s.cfg.Currency); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "wallet.created", "wallet", w.ID, ip, map[string]string{"name": w.Name, "category": w.Category})
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "create_wallet", err)
	}
	return s.walletView(ctx, w)
}

func (s *Service) ListWallets(ctx context.Context, userID string, includeArchived bool) ([]WalletView, error) {
	wallets, err := store.ListWallets(ctx, s.DB, userID, includeArchived)
	if err != nil {
		return nil, s.internal(ctx, "list_wallets", err)
	}
	out := make([]WalletView, 0, len(wallets))
	for i := range wallets {
		view, err := s.walletView(ctx, &wallets[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *view)
	}
	return out, nil
}

func (s *Service) GetWallet(ctx context.Context, userID, walletID string) (*WalletView, error) {
	w, err := store.GetWallet(ctx, s.DB, userID, walletID)
	if err != nil {
		return nil, s.storeErr(ctx, "get_wallet", err)
	}
	return s.walletView(ctx, w)
}

func (s *Service) UpdateWallet(ctx context.Context, user *model.User, walletID string, in UpdateWalletInput, ip string) (*WalletView, error) {
	w, err := store.GetWallet(ctx, s.DB, user.ID, walletID)
	if err != nil {
		return nil, s.storeErr(ctx, "update_wallet_lookup", err)
	}
	name := w.Name
	description := w.Description
	target := w.TargetAmount
	if in.Name != "" {
		name = in.Name
	}
	if in.Category == "" {
		in.Category = w.Category
	}
	if in.Description != "" {
		description = in.Description
	}
	if in.TargetAmount != nil {
		target = in.TargetAmount
	}
	name, description, apiErr := validateWalletFields(name, description, target)
	if apiErr != nil {
		return nil, apiErr
	}
	category, apiErr := normalizeCategory(in.Category)
	if apiErr != nil {
		return nil, apiErr
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = w.Status
	}
	switch status {
	case model.StatusActive, model.StatusArchived, model.StatusPaused:
	default:
		return nil, httpx.BadRequest("invalid_status", "Status must be active, paused or archived.")
	}
	w.Name = name
	w.Category = category
	w.TargetAmount = target
	w.Description = description
	w.Status = status
	w.UpdatedAt = s.now()
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if status == model.StatusArchived {
			balance, err := store.WalletBalance(ctx, tx, w.ID)
			if err != nil {
				return err
			}
			if balance != 0 {
				return httpx.Conflict("wallet_in_use", "A wallet with a non-zero balance cannot be archived.")
			}
			rule, err := store.RuleForDestination(ctx, tx, user.ID, model.DestWallet, w.ID)
			if err == nil && rule.Status == model.StatusActive {
				return httpx.Conflict("wallet_in_use", "Pause or delete the split rule that uses this wallet before archiving it.")
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if err := store.UpdateWallet(ctx, tx, w); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "wallet.updated", "wallet", w.ID, ip, map[string]string{"status": status})
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "update_wallet", err)
	}
	return s.walletView(ctx, w)
}

func (s *Service) WalletTransactions(ctx context.Context, userID, walletID string, limit, offset int) ([]model.Transaction, int64, error) {
	if _, err := store.GetWallet(ctx, s.DB, userID, walletID); err != nil {
		return nil, 0, s.storeErr(ctx, "wallet_transactions_lookup", err)
	}
	items, total, err := store.ListTransactions(ctx, s.DB, store.TxFilter{
		UserID: userID, DestinationID: walletID, Limit: limit, Offset: offset,
	})
	if err != nil {
		return nil, 0, s.internal(ctx, "wallet_transactions", err)
	}
	return items, total, nil
}

type WalletToSalaryInput struct {
	Amount int64 `json:"amount"`
}

// MoveWalletToSalary returns money from a wallet to the salary account.
func (s *Service) MoveWalletToSalary(ctx context.Context, user *model.User, walletID string, amount int64, idempotencyKey, ip string) (*model.Transaction, error) {
	if apiErr := s.requireKYC(user); apiErr != nil {
		return nil, apiErr
	}
	if amount <= 0 {
		return nil, httpx.BadRequest("invalid_amount", "Amount must be positive.")
	}
	w, err := store.GetWallet(ctx, s.DB, user.ID, walletID)
	if err != nil {
		return nil, s.storeErr(ctx, "wallet_to_salary_lookup", err)
	}
	if w.Status != model.StatusActive {
		return nil, httpx.Conflict("wallet_inactive", "Only active wallets can be moved.")
	}
	account, err := store.GetSalaryAccountByUser(ctx, s.DB, user.ID)
	if err != nil {
		return nil, httpx.Conflict("salary_account_required", "Create a salary account first.")
	}
	if account.Status != model.StatusActive {
		return nil, httpx.Conflict("salary_account_inactive", "Your salary account is not active.")
	}
	now := s.now()
	var txRecord *model.Transaction
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if idempotencyKey != "" {
			if existing, err := store.GetTransactionByIdempotencyKey(ctx, tx, idempotencyKey); err == nil {
				if existing.UserID != user.ID {
					return httpx.Conflict("idempotency_conflict", "This idempotency key belongs to another request.")
				}
				txRecord = existing
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		balance, err := store.WalletBalance(ctx, tx, w.ID)
		if err != nil {
			return err
		}
		if balance < amount {
			return httpx.Unprocessable("insufficient_funds", "The wallet does not have enough funds.").
				WithDetails(map[string]any{"available": balance, "requested": amount})
		}
		txRecord = &model.Transaction{
			ID: ids.New(), Reference: ids.Reference("w2s"), UserID: user.ID, Type: model.TxWalletToSalary,
			Status: model.StatusSuccessful, Amount: amount, Currency: s.cfg.Currency,
			Source: w.Name, Destination: account.AccountName, DestinationType: "salary_account",
			DestinationID: account.ID, Description: "Moved from " + w.Name + " to salary account",
			Provider: "internal", CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
			IdempotencyKey: idempotencyKey,
		}
		if err := store.CreateTransaction(ctx, tx, txRecord); err != nil {
			return err
		}
		if err := store.PostEntries(ctx, tx, txRecord.ID, txRecord.Currency, []store.EntryInput{
			{AccountCode: store.WalletAccountCode(w.ID), Direction: store.Debit, Amount: amount},
			{AccountCode: store.SalaryAccountCode(account.ID), Direction: store.Credit, Amount: amount},
		}); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "wallet.moved_to_salary", "wallet", w.ID, ip,
			map[string]any{"amount": amount, "transactionId": txRecord.ID})
		s.notify(ctx, tx, user.ID, "wallet_to_salary", "Funds moved to salary account",
			money.Format(amount, txRecord.Currency)+" moved from "+w.Name+" to your salary account.")
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "move_wallet_to_salary", err)
	}
	return txRecord, nil
}
