package service_test

import (
	"context"
	"testing"
	"time"

	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/store"
)

func TestSendMonthlySummariesCoversPreviousMonth(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	u := verifiedUser(t, svc, "summary@example.com")
	acct := onboard(t, svc, u)

	now := time.UnixMilli(store.Now()).UTC()
	prevStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	paidAt := prevStart.Add(4 * 24 * time.Hour).UnixMilli()
	if err := store.CreateSalaryPayment(ctx, db, &model.SalaryPayment{
		ID: ids.New(), UserID: u.ID, SalaryAccountID: acct.Account.ID, Provider: "sandbox",
		ProviderRef: "summary-salary-1", Amount: 150000, AmountPaid: 150000, Currency: "NGN",
		Status: model.StatusConfirmed, Source: "employer", PaidAt: &paidAt,
		CreatedAt: paidAt, UpdatedAt: paidAt,
	}); err != nil {
		t.Fatalf("create salary payment: %v", err)
	}

	sent, err := svc.SendMonthlySummaries(ctx)
	if err != nil {
		t.Fatalf("send monthly summaries: %v", err)
	}
	if sent != 1 {
		t.Fatalf("summaries sent = %d, want 1", sent)
	}
	kind := "monthly_summary:" + prevStart.Format("2006-01")
	found, err := store.NotificationSince(ctx, db, u.ID, kind, 0)
	if err != nil {
		t.Fatalf("notification lookup: %v", err)
	}
	if !found {
		t.Fatalf("monthly summary notification missing for %s", kind)
	}
}
