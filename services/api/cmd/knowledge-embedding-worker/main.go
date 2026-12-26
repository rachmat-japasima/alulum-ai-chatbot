package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] == "healthcheck" {
			if err := healthcheck(); err != nil {
				fmt.Fprintln(os.Stderr, "knowledge-embedding-worker healthcheck failed:", err)
				os.Exit(1)
			}
			return
		}
		fmt.Fprintln(os.Stderr, "usage: knowledge-embedding-worker [healthcheck]")
		os.Exit(2)
	}
	cfg, err := config.LoadKnowledgeEmbeddingWorker()
	if err != nil {
		slog.Error("configuration_error", "error", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)})).With(
		"service", "knowledge-embedding-worker", "environment", cfg.Environment,
	)

	metrics := observability.NewWorkerMetrics()
	options := workerOptions(cfg)
	options.Metrics = metrics.Tracker("knowledge-embedding-worker", cfg.KnowledgeEmbeddingEnabled)
	metricsServer, err := observability.StartMetricsServer(cfg.MetricsAddr, metrics.Samples, logger)
	if err != nil {
		logger.Error("metrics_server_start_failed")
		os.Exit(1)
	}
	defer observability.ShutdownMetricsServer(metricsServer, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database_open_failed", "error", err)
		os.Exit(1)
	}
	defer func() { _ = client.Close() }()

	repo := knowledge.NewPostgresIntakeRepository(client.DB)
	repo.ConfigureEmbeddingMaxAttempts(cfg.KnowledgeEmbeddingMaxAttempts)
	providers := embedding.Providers{Config: embedding.ProviderConfig{
		VoyageAPIKey: cfg.VoyageAPIKey, VoyageBaseURL: cfg.VoyageAPIBaseURL,
		NeuralWattAPIKey: cfg.NeuralWattAPIKey, NeuralWattBaseURL: cfg.NeuralWattAPIBaseURL,
		RequestTimeout: cfg.KnowledgeEmbeddingProviderTimeout,
		MaxAttempts:    cfg.KnowledgeEmbeddingProviderAttempts,
		RetryBaseDelay: cfg.KnowledgeEmbeddingRetryBaseDelay,
	}}
	worker, err := knowledge.NewEmbeddingWorker(repo, providers, options, logger)
	if err != nil {
		logger.Error("knowledge_embedding_worker_startup_failed", "error", err)
		os.Exit(1)
	}
	if err := worker.Run(ctx); err != nil {
		logger.Error("knowledge_embedding_worker_stopped_with_error", "error", err)
		os.Exit(1)
	}
}

func workerOptions(cfg config.KnowledgeEmbeddingWorkerConfig) knowledge.EmbeddingWorkerOptions {
	owner := cfg.WorkerOwner
	if owner == "" {
		owner = knowledge.DefaultEmbeddingWorkerOwner()
	}
	return knowledge.EmbeddingWorkerOptions{
		Owner: owner, Batch: cfg.KnowledgeEmbeddingBatch, Lease: cfg.KnowledgeEmbeddingLease,
		Interval: cfg.KnowledgeEmbeddingInterval, ShutdownTimeout: cfg.KnowledgeEmbeddingShutdownTimeout,
		Enabled: cfg.KnowledgeEmbeddingEnabled,
	}
}

// healthcheck proves the worker configuration and database are reachable
// without contacting embedding providers or logging secrets.
func healthcheck() error {
	cfg, err := config.LoadKnowledgeEmbeddingWorker()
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

func logLevel(value string) slog.Level {
	switch value {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
