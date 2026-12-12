package service

import (
	"context"

	"paysplit/internal/store"
)

// RunScheduledJobs performs one maintenance pass: it reconciles unsettled
// transfers with the provider, retries automatic splits for confirmed salary
// payments that have no execution yet, and sends any due monthly summaries.
func (s *Service) RunScheduledJobs(ctx context.Context, limit int) (int, int, error) {
	reconciled, err := s.ReconcileTransfers(ctx, limit)
	if err != nil {
		s.log.ErrorContext(ctx, "scheduler reconcile transfers failed", "error", err)
	}
	payments, err := store.PaymentsAwaitingAuto(ctx, s.DB, limit)
	if err != nil {
		s.log.ErrorContext(ctx, "scheduler load pending splits failed", "error", err)
		return reconciled, 0, err
	}
	splits := 0
	for _, p := range payments {
		if _, err := s.RunAutomaticSplit(ctx, p.ID); err != nil {
			s.log.ErrorContext(ctx, "scheduler automatic split failed", "paymentId", p.ID, "error", err)
			continue
		}
		splits++
	}
	if summaries, err := s.SendMonthlySummaries(ctx); err != nil {
		s.log.ErrorContext(ctx, "scheduler monthly summaries failed", "error", err)
	} else if summaries > 0 {
		s.log.InfoContext(ctx, "monthly summaries sent", "count", summaries)
	}
	return reconciled, splits, nil
}
