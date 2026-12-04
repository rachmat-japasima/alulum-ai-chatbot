package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/education"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/httpapi"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	redisplatform "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/redis"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
)

type App struct {
	config      config.Config
	logger      *slog.Logger
	database    *database.Client
	redis       *redisplatform.Client
	agentClient *agent_gateway.Client
	handler     http.Handler
}

func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	expectedMigration, err := migrations.LatestVersion()
	if err != nil {
		return nil, fmt.Errorf("resolve required database migration: %w", err)
	}
	db, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	redisClient, err := redisplatform.Open(ctx, cfg.RedisURL)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	accessService := access.NewService(access.NewPostgresRepository(db.DB))
	var authenticator auth.Authenticator
	if cfg.DevAuthBearerToken != "" {
		authenticator, err = auth.NewDevelopmentAuthenticator(cfg.DevAuthBearerToken, cfg.DevAuthUserID, accessService)
		if err != nil {
			_ = redisClient.Close()
			_ = db.Close()
			return nil, fmt.Errorf("configure development authentication: %w", err)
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

	router := httpapi.NewRouter(httpapi.Dependencies{
		Logger:                logger,
		Environment:           cfg.Environment,
		AllowedOrigins:        cfg.CORSAllowedOrigins,
		Authenticator:         authenticator,
		Education:             education.NewService(education.NewPostgresRepository(db.DB)),
		Conversations:         conversations.NewService(conversations.NewPostgresStore(db.DB), agentRuntime, cfg.AgentTimeout),
		Knowledge:             knowledge.NewService(knowledge.NewPostgresStore(db.DB), accessService),
		KnowledgeServiceToken: cfg.KnowledgeServiceToken,
		Database:              db,
		Schema:                database.NewSchemaChecker(db.SQL, expectedMigration),
		Redis:                 redisClient,
	})
	return &App{config: cfg, logger: logger, database: db, redis: redisClient, agentClient: agentClient, handler: router}, nil
}

func (a *App) Handler() http.Handler {
	return a.handler
}

func (a *App) Run(ctx context.Context) error {
	server := &http.Server{
		Addr:              a.config.HTTPAddr,
		Handler:           a.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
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
			a.close()
			return fmt.Errorf("serve HTTP: %w", err)
		}
	case <-ctx.Done():
		a.logger.Info("http_server_shutdown_started")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), a.config.ShutdownTimeout)
	defer cancel()
	serverErr := server.Shutdown(shutdownCtx)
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
