package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/adminusers"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/authrecovery"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/education"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/httpapi"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	redisplatform "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/redis"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/recovery"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffadmin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffinvitation"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/whatsapp"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
)

type App struct {
	config        config.Config
	logger        *slog.Logger
	database      *database.Client
	redis         *redisplatform.Client
	agentClient   *agent_gateway.Client
	conversations *conversations.Service
	recovery      *recovery.Worker
	draining      *atomic.Bool
	handler       http.Handler
}

var (
	openAppDatabase = database.Open
	openAppRedis    = redisplatform.Open
)

func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	expectedMigration, err := migrations.LatestVersion()
	if err != nil {
		return nil, fmt.Errorf("resolve required database migration: %w", err)
	}
	db, err := openAppDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	redisClient, err := openAppRedis(ctx, cfg.RedisURL)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	objectStore, err := prepareObjectStore(ctx, cfg)
	if err != nil {
		_ = redisClient.Close()
		_ = db.Close()
		return nil, fmt.Errorf("configure knowledge object storage: %w", err)
	}

	accessService := access.NewService(access.NewPostgresRepository(db.DB))
	auditService := audit.NewService(db.DB)
	var authenticator auth.Authenticator
	if cfg.AuthMode == "development" {
		authenticator, err = auth.NewDevelopmentAuthenticator(cfg.DevAuthBearerToken, cfg.DevAuthUserID, accessService)
		if err != nil {
			_ = redisClient.Close()
			_ = db.Close()
			return nil, fmt.Errorf("configure development authentication: %w", err)
		}
	} else if cfg.AuthMode == "jwt" {
		authenticator, err = auth.NewJWTAuthenticator(db.DB, accessService, auditService, auth.JWTAuthenticatorConfig{
			Issuer:          cfg.JWTIssuer,
			Audience:        cfg.JWTAudience,
			JWKSURL:         cfg.JWKSURL,
			JWKSHTTPTimeout: cfg.JWKSHTTPTimeout,
			JWKSCacheTTL:    cfg.JWKSCacheTTL,
			JWKSNegativeTTL: cfg.JWKSNegativeTTL,
			MaximumLifetime: cfg.JWTMaximumLifetime,
			ClockSkew:       cfg.JWTClockSkew,
			Logger:          logger,
		})
		if err != nil {
			_ = redisClient.Close()
			_ = db.Close()
			return nil, fmt.Errorf("configure JWT authentication: %w", err)
		}
	}
	var agentClient *agent_gateway.Client
	var agentRuntime conversations.Runtime
	if cfg.AgentRuntimeURL != "" {
		agentClient, err = agent_gateway.NewClient(cfg.AgentRuntimeURL, cfg.AgentRuntimeToken, cfg.AgentTimeout)
		if err != nil {
			_ = redisClient.Close()
			_ = db.Close()
			return nil, fmt.Errorf("configure agent runtime client: %w", err)
		}
		agentRuntime = agentClient
	}

	conversationService := conversations.NewServiceWithOptions(
		conversations.NewPostgresStore(db.DB), agentRuntime, conversations.ServiceOptions{
			RuntimeTimeout: cfg.AgentTimeout, LeaseDuration: cfg.AgentLease, HeartbeatInterval: cfg.AgentHeartbeat,
			DetachedExecution: agentClient != nil, RunControl: agentClient,
		},
	)
	conversationService.SetAuditRecorder(auditService)
	var recoveryWorker *recovery.Worker
	if agentClient != nil {
		recoveryWorker, err = recovery.New(conversations.NewPostgresStore(db.DB), agentClient, recovery.Config{
			WorkerID: "api-" + uuid.NewString(), Interval: cfg.RecoveryInterval,
			LeaseDuration: cfg.AgentLease, RuntimeGrace: cfg.RecoveryGrace,
			RequestTimeout: 10 * time.Second, BatchSize: cfg.RecoveryBatchSize, Logger: logger,
		})
		if err != nil {
			_ = redisClient.Close()
			_ = db.Close()
			return nil, fmt.Errorf("configure recovery worker: %w", err)
		}
	}

	draining := &atomic.Bool{}
	intakeRepository := knowledge.NewPostgresIntakeRepository(db.DB)
	intakeRepository.ConfigureEmbeddingMaxAttempts(cfg.KnowledgeEmbeddingMaxAttempts)
	intakeService := knowledge.NewIntakeService(intakeRepository, objectStore, intakePolicy(cfg))
	embeddingProviders := embedding.Providers{Config: embedding.ProviderConfig{
		VoyageAPIKey: cfg.VoyageAPIKey, VoyageBaseURL: cfg.VoyageAPIBaseURL,
		NeuralWattAPIKey: cfg.NeuralWattAPIKey, NeuralWattBaseURL: cfg.NeuralWattAPIBaseURL,
		RequestTimeout: cfg.KnowledgeEmbeddingProviderTimeout,
		MaxAttempts:    cfg.KnowledgeEmbeddingProviderAttempts,
		RetryBaseDelay: cfg.KnowledgeEmbeddingRetryBaseDelay,
	}}
	verifierMetrics := knowledge.NewVerifierMetricsRecorder()
	knowledgeServiceOptions := knowledge.ServiceOptions{
		EmbeddingEnabled: cfg.KnowledgeEmbeddingEnabled,
		VectorBudget:     cfg.KnowledgeEmbeddingVectorBudget,
		Providers:        embeddingProviders,
		RRFWeights:       &knowledge.RRFWeights{FTS: cfg.KnowledgeRRFFTSWeight, Vector: cfg.KnowledgeRRFVectorWeight},
		VerifierEnabled:  cfg.KnowledgeVerifierEnabled,
		VerifierTopN:     cfg.KnowledgeVerifierMaxCandidates,
		VerifierTimeout:  cfg.KnowledgeVerifierTimeout,
		VerifierIdentity: knowledge.VerifierIdentity{
			Provider: cfg.KnowledgeVerifierProvider, Model: cfg.KnowledgeVerifierModel,
			PromptVersion: cfg.KnowledgeVerifierPromptVersion,
		},
		VerifierObserver: knowledge.VerifierObservers{
			verifierMetrics, knowledge.NewVerifierLogObserver(logger),
		},
	}
	if cfg.KnowledgeVerifierEnabled {
		verifier, verifierErr := knowledge.NewHTTPVerifier(knowledge.VerifierConfig{
			Provider: cfg.KnowledgeVerifierProvider, BaseURL: cfg.KnowledgeVerifierAPIBase,
			APIKey: cfg.KnowledgeVerifierAPIKey, Model: cfg.KnowledgeVerifierModel,
			RequestTimeout: cfg.KnowledgeVerifierTimeout, MaxAttempts: cfg.KnowledgeVerifierMaxAttempts,
			RetryBaseDelay: cfg.KnowledgeVerifierRetryBase, MaxOutputTokens: cfg.KnowledgeVerifierMaxOutputTokens,
		})
		if verifierErr != nil {
			_ = redisClient.Close()
			_ = db.Close()
			return nil, fmt.Errorf("configure knowledge verifier: %w", verifierErr)
		}
		knowledgeServiceOptions.Verifier = verifier
	}
	knowledgeService := knowledge.NewServiceWithOptions(knowledge.NewPostgresStore(db.DB), accessService, knowledgeServiceOptions)
	router := httpapi.NewRouter(httpapi.Dependencies{
		Logger:           logger,
		Environment:      cfg.Environment,
		AllowedOrigins:   cfg.CORSAllowedOrigins,
		Authenticator:    authenticator,
		Education:        education.NewService(education.NewPostgresRepository(db.DB)),
		Conversations:    conversationService,
		Knowledge:        knowledgeService,
		StaffInvitations: staffinvitation.NewService(db.DB, auditService),
		AuthRecovery:     authrecovery.NewService(db.DB, auditService),
		Audit:            auditService,
		StaffAdmin:       staffadmin.NewService(db.DB, auditService),
		AdminUsers:       adminusers.NewService(db.DB, auditService),
		VerifierMetrics:  verifierMetrics,
		VerifierEnabled:  cfg.KnowledgeVerifierEnabled,
		Monitoring: monitoring.NewService(db.DB, redisClient, monitoring.Config{
			QueueAgeWarnSeconds: cfg.MonitoringQueueAgeWarnSeconds,
			WAHAStaleSeconds:    cfg.MonitoringWahaStaleSeconds,
			JobAttentionAfter:   cfg.KnowledgeJobAttentionAfter,
			WAHAConfigured:      cfg.WAHAWebhookSecret != "",
			AgentRuntimeEnabled: cfg.AgentRuntimeURL != "",
			EmbeddingEnabled:    cfg.KnowledgeEmbeddingEnabled,
			OCREnabled:          cfg.KnowledgeOCREnabled,
			Logger:              logger,
		}),
		KnowledgeIntake:       intakeService,
		ObjectStore:           objectStore,
		KnowledgeServiceToken: cfg.KnowledgeServiceToken,
		WhatsAppWebhook:       whatsapp.NewService(whatsapp.NewPostgresStore(db.DB), cfg.WAHASession),
		WAHAWebhookSecret:     cfg.WAHAWebhookSecret,
		WAHASession:           cfg.WAHASession,
		Database:              db,
		Schema:                database.NewSchemaChecker(db.SQL, expectedMigration),
		Draining:              draining.Load,
	})
	return &App{
		config: cfg, logger: logger, database: db, redis: redisClient, agentClient: agentClient,
		conversations: conversationService, recovery: recoveryWorker, draining: draining, handler: router,
	}, nil
}

func prepareObjectStore(ctx context.Context, cfg config.Config) (knowledge.ObjectStore, error) {
	store, err := newObjectStore(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.KnowledgeStorageDriver == "r2" {
		if err := knowledge.CheckObjectStoreStartup(ctx, store, knowledge.DefaultObjectStoreStartupTimeout); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func newObjectStore(cfg config.Config) (knowledge.ObjectStore, error) {
	if cfg.KnowledgeStorageDriver == "r2" {
		return knowledge.NewR2ObjectStore(knowledge.R2StoreConfig{
			Endpoint: cfg.KnowledgeR2Endpoint, Bucket: cfg.KnowledgeR2Bucket, Prefix: cfg.KnowledgeR2Prefix,
			Region: cfg.KnowledgeR2Region, AccessKeyID: cfg.KnowledgeR2AccessKeyID, SecretAccessKey: cfg.KnowledgeR2SecretAccessKey,
			MaxPutBytes: cfg.KnowledgeMaxFileBytes,
		})
	}
	return knowledge.NewFSObjectStore(cfg.KnowledgeStorageLocalRoot)
}

func (a *App) Handler() http.Handler {
	return a.handler
}

func (a *App) Run(ctx context.Context) error {
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	if a.recovery != nil {
		go func() {
			a.recovery.Run(workerCtx)
			close(workerDone)
		}()
	} else {
		close(workerDone)
	}
	defer stopWorker()

	server := &http.Server{
		Addr:              a.config.HTTPAddr,
		Handler:           a.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       0,
		IdleTimeout:       60 * time.Second,
	}
	errorChannel := make(chan error, 1)
	go func() {
		a.logger.Info("http_server_started", "address", a.config.HTTPAddr)
		errorChannel <- server.ListenAndServe()
	}()

	select {
	case err := <-errorChannel:
		if !errors.Is(err, http.ErrServerClosed) {
			a.draining.Store(true)
			a.conversations.BeginShutdown()
			stopWorker()
			a.close()
			return fmt.Errorf("serve HTTP: %w", err)
		}
	case <-ctx.Done():
		a.logger.Info("http_server_shutdown_started")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), a.config.ShutdownTimeout)
	defer cancel()
	a.draining.Store(true)
	a.conversations.BeginShutdown()
	stopWorker()
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Shutdown(shutdownCtx) }()
	drainTimer := time.NewTimer(a.config.ShutdownDrain)
	defer drainTimer.Stop()
	var serverErr error
	select {
	case serverErr = <-serverDone:
	case <-drainTimer.C:
		serviceErr := a.conversations.Shutdown(shutdownCtx)
		serverErr = <-serverDone
		if serviceErr != nil {
			serverErr = errors.Join(serverErr, serviceErr)
		}
	case <-shutdownCtx.Done():
		serverErr = shutdownCtx.Err()
	}
	select {
	case <-workerDone:
	case <-shutdownCtx.Done():
		serverErr = errors.Join(serverErr, shutdownCtx.Err())
	}
	a.close()
	if serverErr != nil {
		return fmt.Errorf("shutdown HTTP server: %w", serverErr)
	}
	a.logger.Info("http_server_stopped")
	return nil
}

func (a *App) close() {
	if err := a.redis.Close(); err != nil {
		a.logger.Warn("redis_close_failed", "error", err)
	}
	if err := a.database.Close(); err != nil {
		a.logger.Warn("database_close_failed", "error", err)
	}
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
		OCREnabled:               cfg.KnowledgeOCREnabled,
		MaxImagePixels:           knowledge.DefaultMaxImagePixels,
		MaxImageSidePX:           knowledge.DefaultMaxImageSidePX,
		MaxPDFPages:              knowledge.DefaultMaxPDFPages,
		MaxOCRPagesPerVersion:    knowledge.DefaultMaxOCRPagesPerVersion,
		OCRPageTimeout:           knowledge.DefaultOCRPageTimeout,
		OCRJobTimeout:            knowledge.DefaultOCRJobTimeout,
		MaxOCRResponseBytes:      knowledge.DefaultMaxOCRResponseBytes,
		OCRConcurrency:           knowledge.DefaultOCRWorkerConcurrency,
		BodyReadTimeout:          cfg.KnowledgeBodyReadTimeout,
		JobAttentionAfter:        cfg.KnowledgeJobAttentionAfter,
		IdempotencyInProgressTTL: cfg.KnowledgeIdempotencyInProgressTTL,
	}
}
