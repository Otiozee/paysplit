package service

import (
	"context"
	"encoding/json"
	"errors"

	"paysplit/internal/model"
	"paysplit/internal/store"
)

type PersonalDataExport struct {
	ExportedAt      int64                  `json:"exportedAt"`
	User            *model.User            `json:"user"`
	KYC             *model.KYCVerification `json:"kyc,omitempty"`
	SalaryAccount   *SalaryAccountView     `json:"salaryAccount,omitempty"`
	Wallets         []WalletView           `json:"wallets"`
	Beneficiaries   []model.Beneficiary    `json:"beneficiaries"`
	SplitRules      []model.SplitRule      `json:"splitRules"`
	SplitExecutions []ExecutionView        `json:"splitExecutions"`
	Transactions    []model.Transaction    `json:"transactions"`
	Notifications   []model.Notification   `json:"notifications"`
}

// ExportPersonalData creates an ownership-safe JSON snapshot of the user's
// application data. Password hashes, session tokens, reset tokens and encrypted
// identity numbers are not included.
func (s *Service) ExportPersonalData(ctx context.Context, user *model.User) ([]byte, error) {
	kycView, err := s.KYCStatus(ctx, user)
	_ = kycView
	if err != nil {
		return nil, err
	}

	var kycRecord *model.KYCVerification
	record, err := store.GetLatestKYC(ctx, s.DB, user.ID)
	switch {
	case err == nil:
		kycRecord = record
	case errors.Is(err, store.ErrNotFound):
		kycRecord = nil
	default:
		return nil, s.internal(ctx, "export_kyc", err)
	}

	var salaryAccount *SalaryAccountView
	account, err := store.GetSalaryAccountByUser(ctx, s.DB, user.ID)
	switch {
	case err == nil:
		salaryAccount, err = s.salaryView(ctx, account)
		if err != nil {
			return nil, err
		}
	case errors.Is(err, store.ErrNotFound):
		salaryAccount = nil
	default:
		return nil, s.internal(ctx, "export_salary_account", err)
	}

	wallets, err := s.ListWallets(ctx, user.ID, true)
	if err != nil {
		return nil, err
	}
	beneficiaries, err := store.ListBeneficiaries(ctx, s.DB, user.ID, true)
	if err != nil {
		return nil, s.internal(ctx, "export_beneficiaries", err)
	}
	rules, err := store.ListRules(ctx, s.DB, user.ID, "")
	if err != nil {
		return nil, s.internal(ctx, "export_rules", err)
	}
	executions, _, err := s.ListExecutions(ctx, user.ID, 5000, 0)
	if err != nil {
		return nil, err
	}
	transactions, _, err := s.ListTransactions(ctx, user.ID, "", "", "", "", "", "", 5000, 0)
	if err != nil {
		return nil, err
	}
	notifications, _, _, err := s.ListNotifications(ctx, user.ID, 5000, 0)
	if err != nil {
		return nil, err
	}

	export := PersonalDataExport{
		ExportedAt:      s.now(),
		User:            user,
		KYC:             kycRecord,
		SalaryAccount:   salaryAccount,
		Wallets:         wallets,
		Beneficiaries:   beneficiaries,
		SplitRules:      rules,
		SplitExecutions: executions,
		Transactions:    transactions,
		Notifications:   notifications,
	}
	data, err := json.MarshalIndent(export, "", "  ")
	if err != nil {
		return nil, s.internal(ctx, "export_personal_data", err)
	}
	return append(data, '\n'), nil
}
