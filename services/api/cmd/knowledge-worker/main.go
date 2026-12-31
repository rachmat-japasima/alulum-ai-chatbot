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
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] == "healthcheck" {
			if err := healthcheck(); err != nil {
				fmt.Fprintln(os.Stderr, "knowledge-worker healthcheck failed:", err)
				os.Exit(1)
			}
			return
		}
		fmt.Fprintln(os.Stderr, "usage: knowledge-worker [healthcheck]")
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "knowledge-worker stopped with an error:", err)
		os.Exit(1)
	}
}

// healthcheck proves the worker configuration, storage, and database are
// reachable without contacting providers and without logging secrets.
func healthcheck() error {
	cfg, err := config.LoadKnowledgeWorker()
	if err != nil {
		return fmt.Errorf("configuration")
	}
	store, err := newObjectStore(cfg)
	if err != nil {
		return fmt.Errorf("storage_unavailable")
	}
	if err := knowledge.CheckObjectStoreStartup(context.Background(), store, knowledge.DefaultObjectStoreCheckTimeout); err != nil {
		return fmt.Errorf("storage_unavailable")
	}
	openCtx, openCancel := context.WithTimeout(context.Background(), 3*time.Second)
	client, err := openWorkerDatabase(openCtx, cfg.DatabaseURL)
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

var openWorkerDatabase = database.Open

func run() error {
	cfg, err := config.LoadKnowledgeWorker()
	if err != nil {
		return fmt.Errorf("configuration_error")
	}
	logger := newLogger(cfg)
	metrics := observability.NewWorkerMetrics()
	options := workerOptions(cfg)
	options.Metrics = metrics.Tracker("knowledge-worker", true)
	metricsServer, err := observability.StartMetricsServer(cfg.MetricsAddr, metrics.Samples, logger)
	if err != nil {
		logger.Error("metrics_server_start_failed")
		return fmt.Errorf("metrics_server_start_failed")
	}
	defer observability.ShutdownMetricsServer(metricsServer, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client, err := openWorkerDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database_open_failed", "error", err)
		return fmt.Errorf("database_open_failed")
	}
	defer func() { _ = client.Close() }()

	store, err := prepareObjectStore(ctx, cfg)
	if err != nil {
		logger.Error("knowledge_storage_open_failed", "error", err)
		return fmt.Errorf("knowledge_storage_open_failed")
	}

	policy := intakePolicy(cfg)
	service := knowledge.NewIntakeService(knowledge.NewPostgresIntakeRepository(client.DB), store, policy)
	worker, err := knowledge.NewWorker(knowledge.NewJobCoordinator(service), store, policy, options, logger)
	if err != nil {
		logger.Error("knowledge_worker_startup_failed", "error", err)
		return fmt.Errorf("knowledge_worker_startup_failed")
	}
	if err := worker.Run(ctx); err != nil {
		logger.Error("knowledge_worker_stopped_with_error", "error", err)
		return fmt.Errorf("knowledge_worker_stopped_with_error")
	}
	return nil
}

func prepareObjectStore(ctx context.Context, cfg config.KnowledgeWorkerConfig) (knowledge.ObjectStore, error) {
	store, err := newObjectStore(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.StorageDriver == "r2" {
		if err := knowledge.CheckObjectStoreStartup(ctx, store, knowledge.DefaultObjectStoreStartupTimeout); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func newObjectStore(cfg config.KnowledgeWorkerConfig) (knowledge.ObjectStore, error) {
	if cfg.StorageDriver == "r2" {
		return knowledge.NewR2ObjectStore(knowledge.R2StoreConfig{
			Endpoint: cfg.R2Endpoint, Bucket: cfg.R2Bucket, Prefix: cfg.R2Prefix,
			Region: cfg.R2Region, AccessKeyID: cfg.R2AccessKeyID, SecretAccessKey: cfg.R2SecretAccessKey,
			MaxPutBytes: cfg.MaxFileBytes,
		})
	}
	return knowledge.NewFSObjectStore(cfg.StorageLocalRoot)
}

func workerOptions(cfg config.KnowledgeWorkerConfig) knowledge.WorkerOptions {
	owner := cfg.WorkerOwner
	if owner == "" {
		owner = knowledge.DefaultWorkerOwner()
	}
	return knowledge.WorkerOptions{
		Owner:           owner,
		Batch:           cfg.WorkerBatch,
		Lease:           cfg.WorkerLease,
		Interval:        cfg.WorkerInterval,
		ShutdownTimeout: cfg.WorkerShutdownTimeout,
	}
}

func intakePolicy(cfg config.KnowledgeWorkerConfig) knowledge.IntakePolicy {
	return knowledge.IntakePolicy{
		MaxFileBytes:             cfg.MaxFileBytes,
		MaxMultipartRequestBytes: cfg.MaxMultipartRequestBytes,
		MaxExtractionBytes:       cfg.MaxExtractionBytes,
		MaxExtractionRunes:       cfg.MaxExtractionRunes,
		MaxExtractionJSONBytes:   cfg.MaxExtractionJSONBytes,
		MaxUploadAttempts:        cfg.MaxUploadAttempts,
		MaxChunkRunes:            cfg.MaxChunkRunes,
		MaxChunks:                cfg.MaxChunks,
		MaxDOCXEntries:           cfg.MaxDOCXEntries,
		MaxDOCXEntryBytes:        cfg.MaxDOCXEntryBytes,
		MaxDOCXTotalBytes:        cfg.MaxDOCXTotalBytes,
		MaxImagePixels:           knowledge.DefaultMaxImagePixels,
		MaxImageSidePX:           knowledge.DefaultMaxImageSidePX,
		MaxPDFPages:              knowledge.DefaultMaxPDFPages,
		MaxOCRPagesPerVersion:    knowledge.DefaultMaxOCRPagesPerVersion,
		OCRPageTimeout:           knowledge.DefaultOCRPageTimeout,
		OCRJobTimeout:            knowledge.DefaultOCRJobTimeout,
		MaxOCRResponseBytes:      knowledge.DefaultMaxOCRResponseBytes,
		OCRConcurrency:           knowledge.DefaultOCRWorkerConcurrency,
		BodyReadTimeout:          cfg.BodyReadTimeout,
		JobAttentionAfter:        cfg.JobAttentionAfter,
		IdempotencyInProgressTTL: cfg.IdempotencyInProgressTTL,
	}
}

func newLogger(cfg config.KnowledgeWorkerConfig) *slog.Logger {
	levels := map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: levels[cfg.LogLevel]})
	return slog.New(handler).With("service", "knowledge-worker", "environment", cfg.Environment)
}
