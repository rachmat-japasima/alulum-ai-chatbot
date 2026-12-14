package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration_error", "error", err)
		os.Exit(1)
	}
	logger := newLogger(cfg)

	options, err := workerOptions()
	if err != nil {
		logger.Error("worker_configuration_error", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database_open_failed", "error", err)
		os.Exit(1)
	}
	defer func() { _ = client.Close() }()

	store, err := knowledge.NewFSObjectStore(cfg.KnowledgeStorageLocalRoot)
	if err != nil {
		logger.Error("knowledge_storage_open_failed", "error", err)
		os.Exit(1)
	}

	policy := intakePolicy(cfg)
	service := knowledge.NewIntakeService(knowledge.NewPostgresIntakeRepository(client.DB), store, policy)
	worker, err := knowledge.NewWorker(knowledge.NewJobCoordinator(service), store, policy, options, logger)
	if err != nil {
		logger.Error("knowledge_worker_startup_failed", "error", err)
		os.Exit(1)
	}
	if err := worker.Run(ctx); err != nil {
		logger.Error("knowledge_worker_stopped_with_error", "error", err)
		os.Exit(1)
	}
}

// workerOptions reads only worker-owned environment. Everything else comes from
// the shared config so the API and worker agree on storage and limits.
func workerOptions() (knowledge.WorkerOptions, error) {
	options := knowledge.WorkerOptions{
		Owner:           strings.TrimSpace(os.Getenv("KNOWLEDGE_WORKER_OWNER")),
		Batch:           knowledge.DefaultWorkerBatch,
		Lease:           knowledge.DefaultWorkerLease,
		Interval:        knowledge.DefaultWorkerInterval,
		ShutdownTimeout: knowledge.DefaultWorkerShutdownTimeout,
	}
	if options.Owner == "" {
		options.Owner = knowledge.DefaultWorkerOwner()
	}
	if raw := strings.TrimSpace(os.Getenv("KNOWLEDGE_WORKER_BATCH")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			return knowledge.WorkerOptions{}, fmt.Errorf("KNOWLEDGE_WORKER_BATCH must be an integer between 1 and 100")
		}
		options.Batch = parsed
	}
	values := []struct {
		name   string
		target *time.Duration
	}{
		{"KNOWLEDGE_WORKER_INTERVAL", &options.Interval},
		{"KNOWLEDGE_WORKER_LEASE", &options.Lease},
		{"KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT", &options.ShutdownTimeout},
	}
	for _, value := range values {
		raw := strings.TrimSpace(os.Getenv(value.name))
		if raw == "" {
			continue
		}
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			return knowledge.WorkerOptions{}, fmt.Errorf("%s must be a positive duration", value.name)
		}
		*value.target = parsed
	}
	return options, nil
}

func intakePolicy(cfg config.Config) knowledge.IntakePolicy {
	return knowledge.IntakePolicy{
		MaxFileBytes:             cfg.KnowledgeMaxFileBytes,
		MaxMultipartRequestBytes: cfg.KnowledgeMaxMultipartRequestBytes,
		MaxExtractionBytes:       cfg.KnowledgeMaxExtractionBytes,
		MaxExtractionRunes:       cfg.KnowledgeMaxExtractionRunes,
		MaxExtractionJSONBytes:   cfg.KnowledgeMaxExtractionJSONBytes,
		MaxUploadAttempts:        cfg.KnowledgeMaxUploadAttempts,
		MaxChunkRunes:            cfg.KnowledgeMaxChunkRunes,
		MaxChunks:                cfg.KnowledgeMaxChunks,
		MaxDOCXEntries:           cfg.KnowledgeMaxDOCXEntries,
		MaxDOCXEntryBytes:        cfg.KnowledgeMaxDOCXEntryBytes,
		MaxDOCXTotalBytes:        cfg.KnowledgeMaxDOCXTotalBytes,
		BodyReadTimeout:          cfg.KnowledgeBodyReadTimeout,
		JobAttentionAfter:        cfg.KnowledgeJobAttentionAfter,
		IdempotencyInProgressTTL: cfg.KnowledgeIdempotencyInProgressTTL,
	}
}

func newLogger(cfg config.Config) *slog.Logger {
	levels := map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: levels[cfg.LogLevel]})
	return slog.New(handler).With("service", "knowledge-worker", "environment", cfg.Environment)
}
