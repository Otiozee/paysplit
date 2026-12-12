package service_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"paysplit/internal/config"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/provider/email"
	"paysplit/internal/provider/kyc"
	"paysplit/internal/provider/payment"
	"paysplit/internal/service"
	"paysplit/internal/store"
)

func newTestService(t *testing.T) (*service.Service, *store.Store) {
	t.Helper()
	cfg := &config.Config{
		Env: "test", Port: "0", BaseURL: "http://localhost", ResetBaseURL: "http://localhost/reset",
		DataDir: t.TempDir(), DBPath: filepath.Join(t.TempDir(), "test.db"),
		EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
		TokenPepper:   "test-pepper", PaymentProvider: "sandbox", KYCProvider: "sandbox",
		Currency: "NGN", EmailProvider: "log",
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc, err := service.New(service.Options{
		Config: cfg, Store: db, Payment: payment.NewSandbox(""), KYC: kyc.NewSandbox(false, ""),
		Email: email.NewLogSender(logger, false), Logger: logger,
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc, db
}

func verifiedUser(t *testing.T, svc *service.Service, emailAddr string) *model.User {
	t.Helper()
	ctx := context.Background()
	now := store.Now()
	u := &model.User{
		ID: ids.New(), FirstName: "Ada", LastName: "Okafor", Email: emailAddr,
		PasswordHash: "x", Role: model.RoleUser, Country: "NG", Phone: "+2348012345678",
		EmailVerifiedAt: &now, KYCStatus: model.KYCNotStarted,
		EmailNotifications: true, SecurityNotifications: true, Status: model.StatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateUser(ctx, svc.DB, u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

func onboard(t *testing.T, svc *service.Service, u *model.User) *service.SalaryAccountView {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.SubmitKYC(ctx, u, service.SubmitKYCInput{
		IDType: "bvn", IDNumber: "12345678901", FirstName: u.FirstName, LastName: u.LastName, DOB: "1990-01-01",
	}, "127.0.0.1"); err != nil {
		t.Fatalf("submit kyc: %v", err)
	}
	if _, err := svc.ConfirmKYCOTP(ctx, u, "123456", "127.0.0.1"); err != nil {
		t.Fatalf("confirm kyc otp: %v", err)
	}
	u.KYCStatus = model.KYCApproved
	acct, err := svc.EnsureSalaryAccount(ctx, u, "127.0.0.1")
	if err != nil {
		t.Fatalf("ensure salary account: %v", err)
	}
	return acct
}

func TestAutomaticSplitCreditsWalletAndPaysBeneficiary(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	u := verifiedUser(t, svc, "ada@example.com")
	acct := onboard(t, svc, u)

	wallet, err := svc.CreateWallet(ctx, u, service.CreateWalletInput{Name: "Rent", Category: "needs"}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create wallet: %v", err)
	}
	ben, err := svc.CreateBeneficiary(ctx, u, service.CreateBeneficiaryInput{
		Name: "Landlord", Category: "housing", BankCode: "999", AccountNumber: "0123456788",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create beneficiary: %v", err)
	}
	if _, err := svc.CreateRule(ctx, u, service.CreateRuleInput{
		Name: "Rent", DestinationType: model.DestWallet, DestinationID: wallet.ID,
		AllocationMethod: model.MethodPercentage, Percentage: floatPtr(30), Status: model.StatusActive,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("create wallet rule: %v", err)
	}
	if _, err := svc.CreateRule(ctx, u, service.CreateRuleInput{
		Name: "Landlord", DestinationType: model.DestBeneficiary, DestinationID: ben.ID,
		AllocationMethod: model.MethodFixed, FixedAmount: int64Ptr(50000), Status: model.StatusActive,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("create beneficiary rule: %v", err)
	}

	if _, err := svc.RecordVirtualAccountCredit(ctx, "sandbox", acct.Account.AccountNumber, "credit-1", "Employer", 100000, nil); err != nil {
		t.Fatalf("record salary credit: %v", err)
	}

	walletBal, err := store.WalletBalance(ctx, db, wallet.ID)
	if err != nil {
		t.Fatalf("wallet balance: %v", err)
	}
	if walletBal != 30000 {
		t.Fatalf("wallet balance = %d, want 30000", walletBal)
	}
	salaryBal, err := store.SalaryBalance(ctx, db, acct.Account.ID)
	if err != nil {
		t.Fatalf("salary balance: %v", err)
	}
	if salaryBal != 20000 {
		t.Fatalf("salary balance = %d, want 20000", salaryBal)
	}

	execs, total, err := svc.ListExecutions(ctx, u.ID, 10, 0)
	if err != nil || total != 1 {
		t.Fatalf("executions total=%d err=%v", total, err)
	}
	if execs[0].Execution.Status != model.StatusSuccessful {
		t.Fatalf("execution status = %q, want successful (reason: %s)", execs[0].Execution.Status, execs[0].Execution.Reason)
	}
	if len(execs[0].Items) != 2 {
		t.Fatalf("items = %d, want 2", len(execs[0].Items))
	}
	for _, item := range execs[0].Items {
		if item.Status != model.StatusSuccessful {
			t.Fatalf("item %s status = %q, want successful", item.RuleName, item.Status)
		}
	}

	clearing, _ := store.AccountBalance(ctx, db, model.AccountProviderClearing)
	payable, _ := store.AccountBalance(ctx, db, model.AccountBeneficiaryPayable)
	salaryLiability, _ := store.SalaryBalance(ctx, db, acct.Account.ID)
	walletLiability, _ := store.WalletBalance(ctx, db, wallet.ID)
	if clearing != salaryLiability+walletLiability+payable {
		t.Fatalf("ledger imbalance: clearing=%d salary=%d wallet=%d payable=%d", clearing, salaryLiability, walletLiability, payable)
	}

	dash, err := svc.Dashboard(ctx, u)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	summary, ok := dash["summary"].(map[string]any)
	if !ok {
		t.Fatalf("dashboard summary missing: %+v", dash)
	}
	if summary["salaryReceived"] != int64(100000) {
		t.Fatalf("dashboard salaryReceived = %v, want 100000", summary["salaryReceived"])
	}
	if summary["totalAllocated"] != int64(80000) {
		t.Fatalf("dashboard totalAllocated = %v, want 80000", summary["totalAllocated"])
	}
	if summary["totalWalletBalance"] != int64(30000) {
		t.Fatalf("dashboard totalWalletBalance = %v, want 30000", summary["totalWalletBalance"])
	}
	if summary["salaryRemaining"] != int64(20000) {
		t.Fatalf("dashboard salaryRemaining = %v, want 20000", summary["salaryRemaining"])
	}
}

func TestFailedBeneficiaryTransferRefundsSalary(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	u := verifiedUser(t, svc, "refund@example.com")
	acct := onboard(t, svc, u)

	ben, err := svc.CreateBeneficiary(ctx, u, service.CreateBeneficiaryInput{
		Name: "Bad Bank", Category: "other", BankCode: "999", AccountNumber: "0123456789",
	}, "127.0.0.1")
	if err != nil {
		t.Fatalf("create beneficiary: %v", err)
	}
	if _, err := svc.CreateRule(ctx, u, service.CreateRuleInput{
		Name: "Payout", DestinationType: model.DestBeneficiary, DestinationID: ben.ID,
		AllocationMethod: model.MethodFixed, FixedAmount: int64Ptr(40000), Status: model.StatusActive,
	}, "127.0.0.1"); err != nil {
		t.Fatalf("create rule: %v", err)
	}

	if _, err := svc.RecordVirtualAccountCredit(ctx, "sandbox", acct.Account.AccountNumber, "credit-2", "Employer", 100000, nil); err != nil {
		t.Fatalf("record salary credit: %v", err)
	}

	salaryBal, err := store.SalaryBalance(ctx, db, acct.Account.ID)
	if err != nil {
		t.Fatalf("salary balance: %v", err)
	}
	if salaryBal != 100000 {
		t.Fatalf("salary balance = %d, want refunded 100000", salaryBal)
	}
	execs, _, err := svc.ListExecutions(ctx, u.ID, 10, 0)
	if err != nil {
		t.Fatalf("executions: %v", err)
	}
	if execs[0].Execution.Status != model.StatusFailed {
		t.Fatalf("execution status = %q, want failed", execs[0].Execution.Status)
	}
	transfers, err := store.ListTransfersByExecution(ctx, db, execs[0].Execution.ID)
	if err != nil {
		t.Fatalf("list transfers: %v", err)
	}
	if len(transfers) != 1 || transfers[0].Status != model.StatusFailed {
		t.Fatalf("transfer state = %+v, want one failed transfer", transfers)
	}
}

func TestLedgerRejectsUnbalancedPosting(t *testing.T) {
	_, db := newTestService(t)
	ctx := context.Background()
	if _, err := store.EnsureAccount(ctx, db, model.AccountProviderClearing, "asset", "platform", "", "NGN"); err != nil {
		t.Fatalf("ensure clearing: %v", err)
	}
	if _, err := store.EnsureAccount(ctx, db, model.AccountFeeExpense, "expense", "platform", "", "NGN"); err != nil {
		t.Fatalf("ensure fee: %v", err)
	}
	now := store.Now()
	tx := &model.Transaction{
		ID: ids.New(), Reference: ids.Reference("test"), UserID: "u", Type: model.TxSalaryReceipt,
		Status: model.StatusSuccessful, Amount: 100, Currency: "NGN", CreatedAt: now, UpdatedAt: now,
	}
	if err := store.CreateTransaction(ctx, db, tx); err != nil {
		t.Fatalf("create transaction: %v", err)
	}
	err := store.PostEntries(ctx, db, tx.ID, "NGN", []store.EntryInput{
		{AccountCode: model.AccountProviderClearing, Direction: store.Debit, Amount: 100},
		{AccountCode: model.AccountFeeExpense, Direction: store.Credit, Amount: 90},
	})
	if err == nil {
		t.Fatal("expected unbalanced posting to fail")
	}
}

func floatPtr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64     { return &v }
