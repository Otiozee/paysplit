// Command api runs the PaySplit HTTP backend.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"paysplit/internal/config"
	"paysplit/internal/httpapi"
	"paysplit/internal/provider/email"
	"paysplit/internal/provider/kyc"
	"paysplit/internal/provider/payment"
	"paysplit/internal/service"
	"paysplit/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := newLogger(cfg)
	slog.SetDefault(logger)

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	pay := paymentProvider(cfg)
	kycProvider := kycProvider(cfg)
	mailer, err := emailProvider(cfg, logger)
	if err != nil {
		return err
	}

	svc, err := service.New(service.Options{
		Config: cfg, Store: db, Payment: pay, KYC: kycProvider, Email: mailer, Logger: logger,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := svc.EnsureAdminBootstrap(ctx); err != nil {
		logger.Warn("admin bootstrap skipped", "error", err)
	}

	api := httpapi.New(svc, logger)
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.SchedulerEnabled {
		go schedulerLoop(rootCtx, svc, cfg.SchedulerTick, logger)
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("paysplit listening", "addr", server.Addr, "env", cfg.Env,
			"paymentProvider", pay.Name(), "kycProvider", kycProvider.Name())
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-rootCtx.Done():
		logger.Info("shutting down")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelShutdown()
	return server.Shutdown(shutdownCtx)
}

func schedulerLoop(ctx context.Context, svc *service.Service, tick time.Duration, logger *slog.Logger) {
	if tick <= 0 {
		tick = 30 * time.Second
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			reconciled, splits, err := svc.RunScheduledJobs(runCtx, 50)
			cancel()
			if err != nil {
				logger.Warn("scheduler pass failed", "error", err)
				continue
			}
			if reconciled > 0 || splits > 0 {
				logger.Info("scheduler pass complete", "reconciledTransfers", reconciled, "splitsRun", splits)
			}
		}
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.LogLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.IsProduction() {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

func paymentProvider(cfg *config.Config) payment.Provider {
	if cfg.PaymentProvider == "hepaid" {
		return payment.NewHePaid(cfg.HePaidBaseURL, cfg.HePaidSecretKey, cfg.HePaidWebhookSecret)
	}
	return payment.NewSandbox(cfg.HePaidWebhookSecret)
}

func kycProvider(cfg *config.Config) kyc.Provider {
	if cfg.KYCProvider == "dojah" {
		return kyc.NewDojah(cfg.DojahBaseURL, cfg.DojahAppID, cfg.DojahAPIKey, cfg.KYCWebhookSecret)
	}
	return kyc.NewSandbox(cfg.KYCSandboxAuto, cfg.KYCWebhookSecret)
}

func emailProvider(cfg *config.Config, logger *slog.Logger) (email.Sender, error) {
	if cfg.EmailProvider == "smtp" {
		return email.NewSMTPSender(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUsername, cfg.SMTPPassword, cfg.EmailFrom, cfg.EmailFromName)
	}
	return email.NewLogSender(logger, cfg.Env == "development"), nil
}
