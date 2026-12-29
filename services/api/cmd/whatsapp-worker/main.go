package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/whatsapp"
)

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] == "healthcheck" {
			if err := healthcheck(); err != nil {
				fmt.Fprintln(os.Stderr, "whatsapp-worker healthcheck failed:", err)
				os.Exit(1)
			}
			return
		}
		fmt.Fprintln(os.Stderr, "usage: whatsapp-worker [healthcheck]")
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "whatsapp-worker stopped with an error:", err)
		os.Exit(1)
	}
}

// healthcheck proves the worker configuration and database are reachable
// without contacting WAHA or the agent runtime and without logging secrets.
func healthcheck() error {
	cfg, err := config.LoadWorker()
	if err != nil {
		return fmt.Errorf("configuration")
	}
	openCtx, openCancel := context.WithTimeout(context.Background(), 3*time.Second)
	client, err := database.Open(openCtx, cfg.DatabaseURL)
	openCancel()
	if err != nil {
		return fmt.Errorf("database_unavailable")
	}
	defer func() { _ = client.Close() }()
	queryCtx, queryCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer queryCancel()
	var one int
	if err := client.DB.WithContext(queryCtx).Raw("SELECT 1").Scan(&one).Error; err != nil || one != 1 {
		return fmt.Errorf("database_unavailable")
	}
	return nil
}

func run() error {
	cfg, err := config.LoadWorker()
	if err != nil {
		return fmt.Errorf("configuration_error")
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: map[string]slog.Level{
			"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
		}[cfg.LogLevel],
	})).With("service", "whatsapp-worker", "environment", cfg.Environment)
	metrics := observability.NewWorkerMetrics()
	inboundMetrics := metrics.Tracker("whatsapp-worker-inbound", true)
	outboxMetrics := metrics.Tracker("whatsapp-worker-outbox", true)
	statusMetrics := metrics.Tracker("whatsapp-worker-status", true)
	metricsServer, err := observability.StartMetricsServer(cfg.MetricsAddr, metrics.Samples, logger)
	if err != nil {
		logger.Error("metrics_server_start_failed")
		return fmt.Errorf("metrics_server_start_failed")
	}
	defer observability.ShutdownMetricsServer(metricsServer, logger)

	runtimeClient, err := agent_gateway.NewClient(cfg.AgentRuntimeURL, cfg.AgentRuntimeToken, cfg.AgentRuntimeTimeout)
	if err != nil {
		return fmt.Errorf("agent_runtime_configuration_error")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database_open_failed")
	}
	defer func() { _ = db.Close() }()

	store := whatsapp.NewPostgresStore(db.DB)
	wahaClient, err := whatsapp.NewWAHAClient(cfg.WAHABaseURL, cfg.WAHAApiKey, cfg.WAHASession, cfg.WAHAHTTPTimeout)
	if err != nil {
		return fmt.Errorf("waha_configuration_error")
	}
	outbox, err := whatsapp.NewOutboxDispatcher(store, wahaClient, whatsapp.OutboxConfig{
		Owner: cfg.WorkerOwner, Batch: cfg.WorkerBatch, Interval: cfg.WorkerInterval, Lease: cfg.WorkerLease,
		RetryInterval: cfg.WorkerRetryInterval, MaxAttempts: cfg.WorkerMaxAttempts,
		RequestTimeout: cfg.WAHAHTTPTimeout, Logger: logger, Metrics: outboxMetrics,
	})
	if err != nil {
		return fmt.Errorf("outbox_configuration_error")
	}
	inbound, err := whatsapp.NewInboundWorker(store, runtimeClient, whatsapp.InboundWorkerConfig{
		Owner: cfg.WorkerOwner, Batch: cfg.WorkerBatch, Interval: cfg.WorkerInterval, Lease: cfg.WorkerLease,
		RetryInterval: cfg.WorkerRetryInterval, MaxAttempts: cfg.WorkerMaxAttempts,
		RuntimeTimeout: cfg.AgentRuntimeTimeout, Logger: logger, Metrics: inboundMetrics,
	})
	if err != nil {
		return fmt.Errorf("inbound_configuration_error")
	}
	statusWorker, err := whatsapp.NewStatusWorker(store, wahaClient, whatsapp.StatusWorkerConfig{
		Owner: cfg.WorkerOwner, Interval: cfg.WorkerStatusInterval, Logger: logger, Metrics: statusMetrics,
	})
	if err != nil {
		return fmt.Errorf("status_configuration_error")
	}
	logger.Info("whatsapp_worker_started", "owner", cfg.WorkerOwner, "session", cfg.WAHASession)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); outbox.Run(ctx) }()
	go func() { defer wg.Done(); inbound.Run(ctx) }()
	go func() { defer wg.Done(); statusWorker.Run(ctx) }()
	<-ctx.Done()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		logger.Info("whatsapp_worker_stopped")
		return nil
	case <-time.After(cfg.WorkerShutdownTimeout):
		return fmt.Errorf("shutdown_timeout")
	}
}
