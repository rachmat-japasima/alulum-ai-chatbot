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
				fmt.Fprintln(os.Stderr, "knowledge-ocr-worker healthcheck failed:", err)
				os.Exit(1)
			}
			return
		}
		fmt.Fprintln(os.Stderr, "usage: knowledge-ocr-worker [healthcheck]")
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "knowledge-ocr-worker stopped with an error:", err)
		os.Exit(1)
	}
}

func healthcheck() error {
	cfg, err := config.LoadKnowledgeOCRWorker()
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
	cfg, err := config.LoadKnowledgeOCRWorker()
	if err != nil {
		return fmt.Errorf("configuration_error")
	}
	logger := newLogger(cfg)
	metrics, ocrMetrics, tracker := newOCRWorkerMetrics(cfg)
	metricsServer, err := observability.StartMetricsServer(cfg.MetricsAddr, metricsGather(metrics, ocrMetrics), logger)
	if err != nil {
		logger.Error("metrics_server_start_failed")
		return fmt.Errorf("metrics_server_start_failed")
	}
	defer observability.ShutdownMetricsServer(metricsServer, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database_open_failed")
		return fmt.Errorf("database_open_failed")
	}
	defer func() { _ = client.Close() }()

	store, err := newObjectStore(cfg)
	if err != nil {
		logger.Error("knowledge_storage_open_failed")
		return fmt.Errorf("knowledge_storage_open_failed")
	}
	if cfg.StorageDriver == "r2" {
		if err := knowledge.CheckObjectStoreStartup(ctx, store, knowledge.DefaultObjectStoreStartupTimeout); err != nil {
			logger.Error("knowledge_storage_unavailable")
			return fmt.Errorf("knowledge_storage_unavailable")
		}
	}
	baseURL, err := knowledge.ValidateOCRBaseURLForProvider(cfg.OCRBaseURL, cfg.OCRProvider, cfg.Environment)
	if err != nil {
		logger.Error("knowledge_ocr_configuration_invalid")
		return fmt.Errorf("knowledge_ocr_configuration_invalid")
	}
	var provider knowledge.OCRProvider
	if !cfg.OCREnabled {
		provider = knowledge.NewDisabledOCRProvider(cfg.OCRProvider, cfg.OCRModel, cfg.OCRServiceTier, cfg.OCRPageTimeout)
	} else {
		switch cfg.OCRProvider {
		case knowledge.OCRProviderNameDeepSeek:
			provider, err = knowledge.NewDeepSeekOCRProvider(knowledge.OCRProviderConfig{
				BaseURL: baseURL, APIKey: cfg.OCRAPIKey, Environment: cfg.Environment,
				PageTimeout: cfg.OCRPageTimeout, MaxResponseBytes: cfg.OCRMaxResponseBytes,
			})
		case knowledge.OCRProviderNameNeuralwatt:
			provider, err = knowledge.NewNeuralwattOCRProvider(knowledge.NeuralwattOCRProviderConfig{
				BaseURL: baseURL, APIKey: cfg.OCRAPIKey, Environment: cfg.Environment,
				Model: cfg.OCRModel, ServiceTier: cfg.OCRServiceTier,
				PageTimeout: cfg.OCRPageTimeout, MaxResponseBytes: cfg.OCRMaxResponseBytes,
				MaxOutputTokens: cfg.OCRMaxOutputTokens, InlineImageMaxBytes: cfg.OCRInlineImageMaxBytes,
				RateCard: knowledge.OCRRateCard{
					InputUSDPerMillion:       cfg.OCRInputUSDPerMillion,
					CachedInputUSDPerMillion: cfg.OCRCachedInputUSDPerMillion,
					OutputUSDPerMillion:      cfg.OCROutputUSDPerMillion,
					EnergyUSDPerKWh:          cfg.OCREnergyUSDPerKWh,
					FlexMultiplier:           cfg.OCRFlexMultiplier,
					MonthlyCostCapUSD:        cfg.OCRMonthlyCostCapUSD,
					PageCostReservationUSD:   cfg.OCRPageCostReservationUSD,
					CostAlertUSD:             cfg.OCRCostAlertUSD,
				},
				Ledger:  knowledge.NewPostgresOCRLedger(client.DB),
				Metrics: ocrMetrics,
			})
		default:
			err = fmt.Errorf("unsupported ocr provider")
		}
	}
	if err != nil {
		logger.Error("knowledge_ocr_configuration_invalid")
		return fmt.Errorf("knowledge_ocr_configuration_invalid")
	}
	tools, err := knowledge.NewPopplerPDFTools()
	if err != nil {
		logger.Error("knowledge_pdf_tools_unavailable")
		return fmt.Errorf("knowledge_pdf_tools_unavailable")
	}
	policy := intakePolicy(cfg)
	service := knowledge.NewIntakeService(knowledge.NewPostgresIntakeRepository(client.DB), store, policy)
	owner := cfg.WorkerOwner
	if owner == "" {
		owner = knowledge.DefaultWorkerOwner()
	}
	worker, err := knowledge.NewOCRWorker(knowledge.NewJobCoordinator(service), store, provider, tools, policy, knowledge.OCRWorkerOptions{
		Owner: owner, Lease: cfg.WorkerLease, HeartbeatInterval: cfg.WorkerHeartbeat,
		Interval: cfg.WorkerInterval, ShutdownTimeout: cfg.WorkerShutdownTimeout,
		Concurrency: cfg.OCRConcurrency, Metrics: tracker, OCRMetrics: ocrMetrics,
	}, logger)
	if err != nil {
		logger.Error("knowledge_ocr_worker_startup_failed")
		return fmt.Errorf("knowledge_ocr_worker_startup_failed")
	}
	if err := worker.Run(ctx); err != nil {
		logger.Error("knowledge_ocr_worker_stopped_with_error")
		return fmt.Errorf("knowledge_ocr_worker_stopped_with_error")
	}
	return nil
}

func newOCRWorkerMetrics(cfg config.KnowledgeOCRWorkerConfig) (*observability.WorkerMetrics, *observability.OCRMetrics, *observability.WorkerTracker) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("knowledge-ocr-worker", cfg.OCREnabled)
	return metrics, observability.NewOCRMetrics(), tracker
}

func metricsGather(metrics *observability.WorkerMetrics, ocrMetrics *observability.OCRMetrics) func() []observability.Sample {
	return func() []observability.Sample {
		samples := metrics.Samples()
		return append(samples, ocrMetrics.Samples()...)
	}
}

func newObjectStore(cfg config.KnowledgeOCRWorkerConfig) (knowledge.ObjectStore, error) {
	if cfg.StorageDriver == "r2" {
		return knowledge.NewR2ObjectStore(knowledge.R2StoreConfig{
			Endpoint: cfg.R2Endpoint, Bucket: cfg.R2Bucket, Prefix: cfg.R2Prefix,
			Region: cfg.R2Region, AccessKeyID: cfg.R2AccessKeyID, SecretAccessKey: cfg.R2SecretAccessKey,
			MaxPutBytes: cfg.MaxFileBytes,
		})
	}
	return knowledge.NewFSObjectStore(cfg.StorageLocalRoot)
}

func intakePolicy(cfg config.KnowledgeOCRWorkerConfig) knowledge.IntakePolicy {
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
		OCREnabled:               cfg.OCREnabled,
		MaxImagePixels:           knowledge.DefaultMaxImagePixels,
		MaxImageSidePX:           knowledge.DefaultMaxImageSidePX,
		MaxPDFPages:              knowledge.DefaultMaxPDFPages,
		MaxOCRPagesPerVersion:    knowledge.DefaultMaxOCRPagesPerVersion,
		OCRPageTimeout:           cfg.OCRPageTimeout,
		OCRJobTimeout:            cfg.OCRJobTimeout,
		MaxOCRResponseBytes:      cfg.OCRMaxResponseBytes,
		OCRConcurrency:           cfg.OCRConcurrency,
		BodyReadTimeout:          cfg.BodyReadTimeout,
		JobAttentionAfter:        cfg.JobAttentionAfter,
		IdempotencyInProgressTTL: cfg.IdempotencyInProgressTTL,
	}
}

func newLogger(cfg config.KnowledgeOCRWorkerConfig) *slog.Logger {
	levels := map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: levels[cfg.LogLevel]})
	return slog.New(handler).With("service", "knowledge-ocr-worker", "environment", cfg.Environment)
}
