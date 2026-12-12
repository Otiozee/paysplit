package service

import (
	"context"
	"errors"
	"time"

	"paysplit/internal/model"
	"paysplit/internal/store"
)

func (s *Service) ListNotifications(ctx context.Context, userID string, limit, offset int) ([]model.Notification, int64, int64, error) {
	items, total, err := store.ListNotifications(ctx, s.DB, userID, limit, offset)
	if err != nil {
		return nil, 0, 0, s.internal(ctx, "list_notifications", err)
	}
	unread, err := store.UnreadNotifications(ctx, s.DB, userID)
	if err != nil {
		return nil, 0, 0, s.internal(ctx, "unread_notifications", err)
	}
	return items, total, unread, nil
}

func (s *Service) MarkNotificationRead(ctx context.Context, userID, id string) error {
	if err := store.MarkNotificationRead(ctx, s.DB, userID, id, s.now()); err != nil {
		return s.internal(ctx, "mark_notification_read", err)
	}
	return nil
}

func (s *Service) MarkAllNotificationsRead(ctx context.Context, userID string) error {
	if err := store.MarkAllNotificationsRead(ctx, s.DB, userID, s.now()); err != nil {
		return s.internal(ctx, "mark_notifications_read", err)
	}
	return nil
}

func (s *Service) Dashboard(ctx context.Context, user *model.User) (map[string]any, error) {
	var salary *SalaryAccountView
	account, err := store.GetSalaryAccountByUser(ctx, s.DB, user.ID)
	switch {
	case err == nil:
		salary, err = s.salaryView(ctx, account)
		if err != nil {
			return nil, err
		}
	case errors.Is(err, store.ErrNotFound):
		salary = nil
	default:
		return nil, s.internal(ctx, "dashboard_salary", err)
	}
	wallets, err := s.ListWallets(ctx, user.ID, false)
	if err != nil {
		return nil, err
	}
	beneficiaries, err := store.ListBeneficiaries(ctx, s.DB, user.ID, false)
	if err != nil {
		return nil, s.internal(ctx, "dashboard_beneficiaries", err)
	}
	rules, err := store.ListRules(ctx, s.DB, user.ID, "")
	if err != nil {
		return nil, s.internal(ctx, "dashboard_rules", err)
	}
	execs, _, err := store.ListExecutionsByUser(ctx, s.DB, user.ID, 5, 0)
	if err != nil {
		return nil, s.internal(ctx, "dashboard_executions", err)
	}
	txs, _, err := store.ListTransactions(ctx, s.DB, store.TxFilter{UserID: user.ID, Limit: 10, Offset: 0})
	if err != nil {
		return nil, s.internal(ctx, "dashboard_transactions", err)
	}
	unread, err := store.UnreadNotifications(ctx, s.DB, user.ID)
	if err != nil {
		return nil, s.internal(ctx, "dashboard_unread", err)
	}

	now := time.UnixMilli(s.now()).UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	periodEnd := periodStart.AddDate(0, 1, 0)
	salaryReceived, err := store.ConfirmedSalaryTotalBetween(ctx, s.DB, user.ID, periodStart.UnixMilli(), periodEnd.UnixMilli())
	if err != nil {
		return nil, s.internal(ctx, "dashboard_salary_received", err)
	}
	execCount, totalAllocated, _, err := store.ExecutionTotalsBetween(ctx, s.DB, user.ID, periodStart.UnixMilli(), periodEnd.UnixMilli())
	if err != nil {
		return nil, s.internal(ctx, "dashboard_allocated", err)
	}
	walletTotal, err := store.UserWalletBalance(ctx, s.DB, user.ID)
	if err != nil {
		return nil, s.internal(ctx, "dashboard_wallet_total", err)
	}
	salaryRemaining := int64(0)
	if salary != nil {
		salaryRemaining = salary.AvailableBalance
	}
	nextDate := nextExpectedDate(now, user.ExpectedSalaryDay)
	return map[string]any{
		"user":                user,
		"salaryAccount":       salary,
		"wallets":             wallets,
		"beneficiaries":       beneficiaries,
		"rules":               rules,
		"recentExecutions":    execs,
		"recentTransactions":  txs,
		"unreadNotifications": unread,
		"period": map[string]any{
			"from":  periodStart.UnixMilli(),
			"to":    periodEnd.UnixMilli(),
			"label": periodStart.Format("January 2006"),
		},
		"summary": map[string]any{
			"salaryReceived":     salaryReceived,
			"totalAllocated":     totalAllocated,
			"totalWalletBalance": walletTotal,
			"salaryRemaining":    salaryRemaining,
			"executionCount":     execCount,
			"currency":           s.cfg.Currency,
		},
		"nextExpectedSalaryDate": nextDate,
		"nextSplitDate":          nextDate,
	}, nil
}

// nextExpectedDate returns the next occurrence of a day-of-month as a UTC date
// string. Days beyond the month length clamp to the final day.
func nextExpectedDate(now time.Time, day *int) *string {
	if day == nil || *day < 1 || *day > 31 {
		return nil
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	candidate := dateForDay(today.Year(), today.Month(), *day)
	if candidate.Before(today) {
		nextMonth := today.AddDate(0, 1, 0)
		candidate = dateForDay(nextMonth.Year(), nextMonth.Month(), *day)
	}
	out := candidate.Format("2006-01-02")
	return &out
}

func dateForDay(year int, month time.Month, day int) time.Time {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		day = last
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
