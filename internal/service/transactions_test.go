package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"paysplit/internal/model"
	"paysplit/internal/store"
)

func TestStatementPDFShowsCurrencyReferencesAndReconciledTotals(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	u := verifiedUser(t, svc, "statement@example.com")
	createdAt := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC).UnixMilli()
	transactions := []*model.Transaction{
		{
			ID: "salary-tx", Reference: "sal-test-reference", UserID: u.ID,
			Type: "salary_receipt", Status: "successful", Amount: 600000,
			Currency: "NGN", Source: "admin_payin", Destination: "9060000000",
			CreatedAt: createdAt, UpdatedAt: createdAt,
		},
		{
			ID: "wallet-tx", Reference: "wal-test-reference", UserID: u.ID,
			Type: "wallet_allocation", Status: "successful", Amount: 60000,
			Fee: 100, Currency: "NGN", Source: "salary", Destination: "Savings",
			CreatedAt: createdAt + 1000, UpdatedAt: createdAt + 1000,
		},
	}
	for _, tx := range transactions {
		if err := store.CreateTransaction(ctx, db, tx); err != nil {
			t.Fatalf("create transaction %q: %v", tx.ID, err)
		}
	}

	data, _, err := svc.StatementPDF(ctx, u.ID, "", "", "", "")
	if err != nil {
		t.Fatalf("create statement PDF: %v", err)
	}
	document := string(data)
	for _, want := range []string{
		"Period: 2026-12-12 to 2026-12-12",
		"Transactions: 2",
		"Totals by transaction type and currency:",
		"salary_receipt",
		"wallet_allocation",
		"NGN 6,000.00",
		"NGN 600.00",
		"NGN 1.00",
		"Reference: sal-test-reference",
		"Reference: wal-test-reference",
		"Source: admin_payin",
		"Destination: 9060000000",
		"Destination: Savings",
	} {
		if !strings.Contains(document, want) {
			t.Errorf("statement PDF does not contain %q", want)
		}
	}
	if strings.Contains(document, "₦") || strings.Contains(document, "?6,000.00") {
		t.Fatal("statement PDF should use an explicit ASCII currency code")
	}
}
