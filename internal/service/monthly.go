package service

import (
	"context"
	"fmt"
	"time"

	"paysplit/internal/money"
	"paysplit/internal/provider/email"
	"paysplit/internal/store"
)

// SendMonthlySummaries emails each active user a summary of their previous
// calendar month. It is safe to call from the scheduler on every tick: a daily
// job lock bounds the work and a per-user notification marker prevents repeats.
func (s *Service) SendMonthlySummaries(ctx context.Context) (int, error) {
	now := time.UnixMilli(s.now()).UTC()
	slot := now.Format("2006-01-02")
	acquired, err := store.AcquireJobLock(ctx, s.DB, "monthly_summary:"+slot, s.now(), now.Add(23*time.Hour).UnixMilli())
	if err != nil || !acquired {
		return 0, err
	}
	periodEnd := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	periodStart := periodEnd.AddDate(0, -1, 0)
	users, err := store.UsersWithConfirmedSalaryBetween(ctx, s.DB, periodStart.UnixMilli(), periodEnd.UnixMilli())
	if err != nil {
		return 0, err
	}
	label := periodStart.Format("January 2006")
	kind := "monthly_summary:" + periodStart.Format("2006-01")
	sent := 0
	for i := range users {
		u := &users[i]
		already, err := store.NotificationSince(ctx, s.DB, u.ID, kind, 0)
		if err != nil {
			s.log.ErrorContext(ctx, "monthly summary dedupe failed", "userId", u.ID, "error", err)
			continue
		}
		if already {
			continue
		}
		received, err := store.ConfirmedSalaryTotalBetween(ctx, s.DB, u.ID, periodStart.UnixMilli(), periodEnd.UnixMilli())
		if err != nil {
			s.log.ErrorContext(ctx, "monthly summary salary total failed", "userId", u.ID, "error", err)
			continue
		}
		count, allocated, remainder, err := store.ExecutionTotalsBetween(ctx, s.DB, u.ID, periodStart.UnixMilli(), periodEnd.UnixMilli())
		if err != nil {
			s.log.ErrorContext(ctx, "monthly summary execution totals failed", "userId", u.ID, "error", err)
			continue
		}
		walletTotal, err := store.UserWalletBalance(ctx, s.DB, u.ID)
		if err != nil {
			s.log.ErrorContext(ctx, "monthly summary wallet total failed", "userId", u.ID, "error", err)
			continue
		}
		title := "Your " + label + " split summary"
		body := fmt.Sprintf(
			"You received %s in salary. %s was allocated across %d split(s), with %s left unallocated after splitting. Your wallets now hold %s.",
			money.Format(received, s.cfg.Currency),
			money.Format(allocated, s.cfg.Currency),
			count,
			money.Format(remainder, s.cfg.Currency),
			money.Format(walletTotal, s.cfg.Currency),
		)
		s.notify(ctx, s.DB, u.ID, kind, title, body)
		s.mailUser(ctx, u, email.NoticeMessage(title, body), false)
		sent++
	}
	return sent, nil
}
