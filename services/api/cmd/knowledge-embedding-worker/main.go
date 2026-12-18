package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration_error", "error", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)})).With(
		"service", "knowledge-embedding-worker", "environment", cfg.Environment,
	)

	owner := strings.TrimSpace(os.Getenv("KNOWLEDGE_EMBEDDING_WORKER_OWNER"))
	if owner == "" {
		owner = knowledge.DefaultEmbeddingWorkerOwner()
	}
	options := knowledge.EmbeddingWorkerOptions{
		Owner: owner, Batch: cfg.KnowledgeEmbeddingBatch, Lease: cfg.KnowledgeEmbeddingLease,
		Interval: cfg.KnowledgeEmbeddingInterval, ShutdownTimeout: cfg.KnowledgeEmbeddingShutdownTimeout,
	}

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
