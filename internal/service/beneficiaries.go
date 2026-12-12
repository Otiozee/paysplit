package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/payment"
	"paysplit/internal/store"
)

type CreateBeneficiaryInput struct {
	Name          string `json:"name"`
	Category      string `json:"category"`
	BankCode      string `json:"bankCode"`
	AccountNumber string `json:"accountNumber"`
	Narration     string `json:"narration"`
}

type UpdateBeneficiaryInput struct {
	Name          string `json:"name"`
	Category      string `json:"category"`
	BankCode      string `json:"bankCode"`
	AccountNumber string `json:"accountNumber"`
	Narration     string `json:"narration"`
	Status        string `json:"status"`
}

type ResolveResult struct {
	AccountNumber string `json:"accountNumber"`
	AccountName   string `json:"accountName"`
	BankCode      string `json:"bankCode"`
	BankName      string `json:"bankName"`
}

func normalizeBeneficiaryCategory(raw string) (string, *httpx.APIError) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "", httpx.BadRequest("invalid_category", "Beneficiary category is required.")
	}
	if len([]rune(v)) > 40 {
		return "", httpx.BadRequest("invalid_category", "Category must be 40 characters or fewer.")
	}
	return v, nil
}

func validateBeneficiaryFields(name, bankCode, accountNumber, narration string) (string, string, string, *httpx.APIError) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return "", "", "", httpx.BadRequest("invalid_name", "Beneficiary name is required and must be 80 characters or fewer.")
	}
	bankCode = strings.TrimSpace(bankCode)
	if bankCode == "" || len(bankCode) > 12 {
		return "", "", "", httpx.BadRequest("invalid_bank_code", "A valid bank is required.")
	}
	accountNumber = strings.TrimSpace(accountNumber)
	if len(accountNumber) != 10 || !digitsOnly(accountNumber) {
		return "", "", "", httpx.BadRequest("invalid_account_number", "Account number must be 10 digits.")
	}
	narration = strings.TrimSpace(narration)
	if len([]rune(narration)) > 100 {
		return "", "", "", httpx.BadRequest("invalid_narration", "Narration must be 100 characters or fewer.")
	}
	return name, bankCode, accountNumber, nil
}

func (s *Service) bankName(ctx context.Context, code string) string {
	banks, err := s.pay.ListBanks(ctx, s.cfg.Currency)
	if err != nil {
		return ""
	}
	for _, b := range banks {
		if b.Code == code {
			return b.Name
		}
	}
	return ""
}

func (s *Service) ResolveBankAccount(ctx context.Context, user *model.User, bankCode, accountNumber string) (*ResolveResult, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	bankCode = strings.TrimSpace(bankCode)
	accountNumber = strings.TrimSpace(accountNumber)
	if bankCode == "" || len(accountNumber) != 10 || !digitsOnly(accountNumber) {
		return nil, httpx.BadRequest("invalid_account", "Provide a bank and a 10-digit account number.")
	}
	resolved, err := s.pay.ResolveAccount(ctx, bankCode, accountNumber)
	if err != nil {
		return nil, s.paymentProviderErr(ctx, "resolve_account", err)
	}
	return &ResolveResult{
		AccountNumber: resolved.AccountNumber, AccountName: resolved.AccountName,
		BankCode: resolved.BankCode, BankName: s.bankName(ctx, resolved.BankCode),
	}, nil
}

func (s *Service) ListBanks(ctx context.Context) ([]payment.Bank, error) {
	banks, err := s.pay.ListBanks(ctx, s.cfg.Currency)
	if err != nil {
		return nil, s.paymentProviderErr(ctx, "list_banks", err)
	}
	return banks, nil
}

func (s *Service) CreateBeneficiary(ctx context.Context, user *model.User, in CreateBeneficiaryInput, ip string) (*model.Beneficiary, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	name, bankCode, accountNumber, apiErr := validateBeneficiaryFields(in.Name, in.BankCode, in.AccountNumber, in.Narration)
	if apiErr != nil {
		return nil, apiErr
	}
	category, apiErr := normalizeBeneficiaryCategory(in.Category)
	if apiErr != nil {
		return nil, apiErr
	}
	if _, err := store.FindBeneficiaryByAccount(ctx, s.DB, user.ID, bankCode, accountNumber); err == nil {
		return nil, httpx.Conflict("beneficiary_exists", "This beneficiary has already been saved.")
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, s.internal(ctx, "beneficiary_duplicate_check", err)
	}
	resolved, err := s.pay.ResolveAccount(ctx, bankCode, accountNumber)
	if err != nil {
		return nil, s.paymentProviderErr(ctx, "resolve_beneficiary", err)
	}
	now := s.now()
	b := &model.Beneficiary{
		ID: ids.New(), UserID: user.ID, Name: name, Category: category, BankCode: bankCode,
		BankName: s.bankName(ctx, bankCode), AccountNumber: accountNumber, AccountName: resolved.AccountName,
		Narration: strings.TrimSpace(in.Narration), Status: model.StatusActive, CreatedAt: now, UpdatedAt: now,
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.CreateBeneficiary(ctx, tx, b); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "beneficiary.created", "beneficiary", b.ID, ip,
			map[string]string{"bankCode": b.BankCode, "accountNumber": b.AccountNumber})
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "create_beneficiary", err)
	}
	return b, nil
}

func (s *Service) ListBeneficiaries(ctx context.Context, userID string, includeArchived bool) ([]model.Beneficiary, error) {
	items, err := store.ListBeneficiaries(ctx, s.DB, userID, includeArchived)
	if err != nil {
		return nil, s.internal(ctx, "list_beneficiaries", err)
	}
	return items, nil
}

func (s *Service) GetBeneficiary(ctx context.Context, userID, id string) (*model.Beneficiary, error) {
	b, err := store.GetBeneficiary(ctx, s.DB, userID, id)
	if err != nil {
		return nil, s.storeErr(ctx, "get_beneficiary", err)
	}
	return b, nil
}

func (s *Service) UpdateBeneficiary(ctx context.Context, user *model.User, id string, in UpdateBeneficiaryInput, ip string) (*model.Beneficiary, error) {
	b, err := store.GetBeneficiary(ctx, s.DB, user.ID, id)
	if err != nil {
		return nil, s.storeErr(ctx, "update_beneficiary_lookup", err)
	}
	name := b.Name
	if in.Name != "" {
		name = in.Name
	}
	bankCode := b.BankCode
	if in.BankCode != "" {
		bankCode = in.BankCode
	}
	accountNumber := b.AccountNumber
	if in.AccountNumber != "" {
		accountNumber = in.AccountNumber
	}
	narration := b.Narration
	if in.Narration != "" {
		narration = in.Narration
	}
	category := b.Category
	if in.Category != "" {
		category = in.Category
	}
	name, bankCode, accountNumber, apiErr := validateBeneficiaryFields(name, bankCode, accountNumber, narration)
	if apiErr != nil {
		return nil, apiErr
	}
	category, apiErr = normalizeBeneficiaryCategory(category)
	if apiErr != nil {
		return nil, apiErr
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = b.Status
	}
	switch status {
	case model.StatusActive, model.StatusArchived, model.StatusPaused:
	default:
		return nil, httpx.BadRequest("invalid_status", "Status must be active, paused or archived.")
	}
	changedAccount := bankCode != b.BankCode || accountNumber != b.AccountNumber
	accountName := b.AccountName
	bankName := b.BankName
	if changedAccount {
		resolved, err := s.pay.ResolveAccount(ctx, bankCode, accountNumber)
		if err != nil {
			return nil, s.paymentProviderErr(ctx, "resolve_beneficiary_update", err)
		}
		accountName = resolved.AccountName
		bankName = s.bankName(ctx, bankCode)
	}
	b.Name = name
	b.Category = category
	b.BankCode = bankCode
	b.BankName = bankName
	b.AccountNumber = accountNumber
	b.AccountName = accountName
	b.Narration = strings.TrimSpace(in.Narration)
	b.Status = status
	b.UpdatedAt = s.now()
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if status == model.StatusArchived {
			rule, err := store.RuleForDestination(ctx, tx, user.ID, model.DestBeneficiary, b.ID)
			if err == nil && rule.Status == model.StatusActive {
				return httpx.Conflict("beneficiary_in_use", "Pause or delete the split rule that uses this beneficiary before archiving them.")
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if err := store.UpdateBeneficiary(ctx, tx, b); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "beneficiary.updated", "beneficiary", b.ID, ip, map[string]string{"status": status})
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "update_beneficiary", err)
	}
	return b, nil
}

// ArchiveBeneficiary is the DELETE semantics: history is preserved.
func (s *Service) ArchiveBeneficiary(ctx context.Context, user *model.User, id, ip string) error {
	b, err := store.GetBeneficiary(ctx, s.DB, user.ID, id)
	if err != nil {
		return s.storeErr(ctx, "archive_beneficiary_lookup", err)
	}
	if b.Status == model.StatusArchived {
		return nil
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		rule, err := store.RuleForDestination(ctx, tx, user.ID, model.DestBeneficiary, b.ID)
		if err == nil && rule.Status == model.StatusActive {
			return httpx.Conflict("beneficiary_in_use", "Pause or delete the split rule that uses this beneficiary first.")
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		b.Status = model.StatusArchived
		b.UpdatedAt = s.now()
		if err := store.UpdateBeneficiary(ctx, tx, b); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "beneficiary.archived", "beneficiary", b.ID, ip, nil)
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "archive_beneficiary", err)
	}
	return nil
}

func (s *Service) BeneficiaryTransfers(ctx context.Context, userID, beneficiaryID string, limit, offset int) ([]model.Transfer, int64, error) {
	if _, err := store.GetBeneficiary(ctx, s.DB, userID, beneficiaryID); err != nil {
		return nil, 0, s.storeErr(ctx, "beneficiary_transfers_lookup", err)
	}
	items, total, err := store.ListTransfersByBeneficiary(ctx, s.DB, userID, beneficiaryID, limit, offset)
	if err != nil {
		return nil, 0, s.internal(ctx, "beneficiary_transfers", err)
	}
	return items, total, nil
}
