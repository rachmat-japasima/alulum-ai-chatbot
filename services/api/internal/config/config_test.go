package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDevelopmentAuthenticationIsRejectedOutsideDevelopment(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "dev-only")
	t.Setenv("AUTH_DEV_USER_ID", "00000000-0000-0000-0000-000000000001")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "")
	t.Setenv("AGENT_RUNTIME_TIMEOUT", "")
	t.Setenv("LOG_LEVEL", "info")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "only allowed in development or test") {
		t.Fatalf("production development-authentication must be rejected, got %v", err)
	}
}

func TestDevelopmentAuthenticationRequiresBoundUser(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "dev-only")
	t.Setenv("AUTH_DEV_USER_ID", "")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "")
	t.Setenv("AGENT_RUNTIME_TIMEOUT", "")
	t.Setenv("LOG_LEVEL", "info")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "AUTH_DEV_USER_ID is required") {
		t.Fatalf("development authentication must require a bound user, got %v", err)
	}
}

func TestAgentRuntimeRequiresKnowledgeCallbackToken(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	t.Setenv("AUTH_DEV_USER_ID", "")
	t.Setenv("AGENT_RUNTIME_URL", "http://agent-runtime:8000")
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "go-to-agent")
	t.Setenv("AGENT_GO_INTERNAL_TOKEN", "")
	t.Setenv("AGENT_RUNTIME_TIMEOUT", "")
	t.Setenv("LOG_LEVEL", "info")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "AGENT_GO_INTERNAL_TOKEN is required") {
		t.Fatalf("agent integration must require the knowledge callback token, got %v", err)
	}
}

func TestRecoveryLeaseConfigurationMustHaveHeartbeatHeadroom(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AGENT_HEARTBEAT_INTERVAL", "20s")
	t.Setenv("AGENT_LEASE_DURATION", "20s")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "AGENT_HEARTBEAT_INTERVAL") {
		t.Fatalf("expected lease headroom validation, got %v", err)
	}
}

func TestRecoveryConfigurationDefaultsAndBounds(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	for _, key := range []string{
		"AGENT_HEARTBEAT_INTERVAL", "AGENT_LEASE_DURATION", "RECOVERY_INTERVAL",
		"RECOVERY_RUNTIME_GRACE", "RECOVERY_BATCH_SIZE", "SHUTDOWN_DRAIN",
	} {
		t.Setenv(key, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RecoveryBatchSize != 20 || cfg.AgentHeartbeat != 5*time.Second || cfg.AgentLease != 20*time.Second {
		t.Fatalf("unexpected recovery defaults: %+v", cfg)
	}
	t.Setenv("RECOVERY_BATCH_SIZE", "101")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "RECOVERY_BATCH_SIZE") {
		t.Fatalf("expected recovery batch validation, got %v", err)
	}
}

func TestJWTAuthenticationRequiresCompleteConfiguration(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_MODE", "jwt")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	t.Setenv("AUTH_JWT_ISSUER", "https://app.example.test")
	t.Setenv("AUTH_JWT_AUDIENCE", "alulum-go-api")
	t.Setenv("AUTH_JWT_JWKS_URL", "")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "AUTH_JWT_JWKS_URL") {
		t.Fatalf("expected missing JWKS URL error, got %v", err)
	}
}

func TestProductionRejectsDisabledAuthentication(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_MODE", "disabled")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "production requires AUTH_MODE=jwt") {
		t.Fatalf("expected production fail-closed error, got %v", err)
	}
}

func TestJWTClockSkewCannotExtendExpiryGrace(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_MODE", "jwt")
	t.Setenv("AUTH_JWT_ISSUER", "https://app.example.test")
	t.Setenv("AUTH_JWT_AUDIENCE", "alulum-go-api")
	t.Setenv("AUTH_JWT_JWKS_URL", "https://app.example.test/api/auth/jwks")
	t.Setenv("AUTH_JWT_CLOCK_SKEW", "6s")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "AUTH_JWT_CLOCK_SKEW") {
		t.Fatalf("expected clock skew bound error, got %v", err)
	}
}

func TestEmbeddingConfigDefaultsParsingAndBounds(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	for _, key := range []string{
		"KNOWLEDGE_EMBEDDING_ENABLED", "KNOWLEDGE_EMBEDDING_VECTOR_BUDGET",
		"KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", "KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS",
		"KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "KNOWLEDGE_EMBEDDING_BATCH",
		"KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", "KNOWLEDGE_EMBEDDING_LEASE",
		"KNOWLEDGE_EMBEDDING_INTERVAL", "KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT",
		"KNOWLEDGE_RRF_FTS_WEIGHT", "KNOWLEDGE_RRF_VECTOR_WEIGHT",
		"KNOWLEDGE_VERIFIER_ENABLED", "KNOWLEDGE_VERIFIER_PROVIDER", "KNOWLEDGE_VERIFIER_MODEL",
		"KNOWLEDGE_VERIFIER_API_BASE", "KNOWLEDGE_VERIFIER_API_KEY", "KNOWLEDGE_VERIFIER_TIMEOUT",
		"KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", "KNOWLEDGE_VERIFIER_MAX_CANDIDATES",
		"KNOWLEDGE_VERIFIER_PROMPT_VERSION", "KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS",
		"KNOWLEDGE_VERIFIER_RETRY_BASE",
		"VOYAGE_API_KEY", "VOYAGE_API_BASE_URL", "NEURALWATT_API_KEY", "NEURALWATT_API_BASE_URL",
		"METRICS_ADDR",
	} {
		t.Setenv(key, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KnowledgeEmbeddingEnabled || cfg.KnowledgeEmbeddingVectorBudget != 2*time.Second ||
		cfg.KnowledgeEmbeddingProviderTimeout != 10*time.Second || cfg.KnowledgeEmbeddingProviderAttempts != 3 ||
		cfg.KnowledgeEmbeddingRetryBaseDelay != 200*time.Millisecond || cfg.KnowledgeEmbeddingBatch != 16 ||
		cfg.KnowledgeEmbeddingMaxAttempts != 5 || cfg.KnowledgeEmbeddingLease != 60*time.Second ||
		cfg.KnowledgeEmbeddingInterval != 2*time.Second || cfg.KnowledgeEmbeddingShutdownTimeout != 10*time.Second ||
		cfg.VoyageAPIBaseURL != "https://api.voyageai.com/v1" || cfg.NeuralWattAPIBaseURL != "" {
		t.Fatalf("unexpected embedding defaults: %+v", cfg)
	}
	t.Setenv("KNOWLEDGE_EMBEDDING_ENABLED", "true")
	t.Setenv("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "1500ms")
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", "7s")
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", "4")
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "300ms")
	t.Setenv("KNOWLEDGE_EMBEDDING_BATCH", "8")
	t.Setenv("KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", "2")
	t.Setenv("KNOWLEDGE_EMBEDDING_LEASE", "45s")
	t.Setenv("KNOWLEDGE_EMBEDDING_INTERVAL", "3s")
	t.Setenv("KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", "12s")
	t.Setenv("VOYAGE_API_KEY", "voyage-placeholder")
	t.Setenv("VOYAGE_API_BASE_URL", "https://voyage.example.test/v1")
	t.Setenv("NEURALWATT_API_KEY", "neuralwatt-placeholder")
	t.Setenv("NEURALWATT_API_BASE_URL", "https://neuralwatt.example.test/v1")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.KnowledgeEmbeddingEnabled || cfg.KnowledgeEmbeddingVectorBudget != 1500*time.Millisecond ||
		cfg.KnowledgeEmbeddingProviderTimeout != 7*time.Second || cfg.KnowledgeEmbeddingProviderAttempts != 4 ||
		cfg.KnowledgeEmbeddingRetryBaseDelay != 300*time.Millisecond || cfg.KnowledgeEmbeddingBatch != 8 ||
		cfg.KnowledgeEmbeddingMaxAttempts != 2 || cfg.KnowledgeEmbeddingLease != 45*time.Second ||
		cfg.KnowledgeEmbeddingInterval != 3*time.Second || cfg.KnowledgeEmbeddingShutdownTimeout != 12*time.Second ||
		cfg.VoyageAPIKey != "voyage-placeholder" || cfg.VoyageAPIBaseURL != "https://voyage.example.test/v1" ||
		cfg.NeuralWattAPIKey != "neuralwatt-placeholder" || cfg.NeuralWattAPIBaseURL != "https://neuralwatt.example.test/v1" {
		t.Fatalf("unexpected parsed embedding config: %+v", cfg)
	}
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "")
	invalid := []struct {
		key, value, want string
	}{
		{"KNOWLEDGE_EMBEDDING_ENABLED", "sometimes", "KNOWLEDGE_EMBEDDING_ENABLED"},
		{"KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "0s", "KNOWLEDGE_EMBEDDING_VECTOR_BUDGET"},
		{"KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "6s", "KNOWLEDGE_EMBEDDING_VECTOR_BUDGET"},
		{"KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", "61s", "KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT"},
		{"KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", "6", "KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS"},
		{"KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "11s", "KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE"},
		{"KNOWLEDGE_EMBEDDING_BATCH", "0", "KNOWLEDGE_EMBEDDING_BATCH"},
		{"KNOWLEDGE_EMBEDDING_BATCH", "101", "KNOWLEDGE_EMBEDDING_BATCH"},
		{"KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", "6", "KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS"},
		{"KNOWLEDGE_EMBEDDING_LEASE", "0s", "KNOWLEDGE_EMBEDDING_LEASE"},
		{"KNOWLEDGE_EMBEDDING_INTERVAL", "0s", "KNOWLEDGE_EMBEDDING_INTERVAL"},
		{"KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", "0s", "KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT"},
		{"VOYAGE_API_BASE_URL", "ftp://voyage.example.test", "VOYAGE_API_BASE_URL"},
		{"NEURALWATT_API_BASE_URL", "not-a-url", "NEURALWATT_API_BASE_URL"},
	}
	for _, test := range invalid {
		t.Run(test.key+"="+test.value, func(t *testing.T) {
			t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "300ms")
			t.Setenv(test.key, test.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}

func baseWorkerEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("LOG_LEVEL", "info")
	for _, key := range []string{
		"WAHA_SESSION", "WAHA_BASE_URL", "WAHA_API_KEY", "WAHA_HTTP_TIMEOUT",
		"WHATSAPP_WORKER_OWNER", "WHATSAPP_WORKER_BATCH", "WHATSAPP_WORKER_INTERVAL",
		"WHATSAPP_WORKER_LEASE", "WHATSAPP_WORKER_RETRY_INTERVAL",
		"WHATSAPP_WORKER_SHUTDOWN_TIMEOUT", "WHATSAPP_WORKER_MAX_ATTEMPTS",
		"WHATSAPP_STATUS_INTERVAL",
		"AGENT_RUNTIME_URL", "AGENT_RUNTIME_SERVICE_TOKEN", "AGENT_RUNTIME_TIMEOUT", "METRICS_ADDR",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("AGENT_RUNTIME_URL", "http://agent-runtime:8000")
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "test-runtime-token")
}

func TestWorkerConfigDefaultsAndSplit(t *testing.T) {
	baseWorkerEnv(t)
	t.Setenv("WAHA_WEBHOOK_SECRET", "api-only-webhook-secret")
	cfg, err := LoadWorker()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WAHASession != "default" || cfg.WAHABaseURL != "http://waha-harness:3000" ||
		cfg.WAHAHTTPTimeout != 10*time.Second || cfg.WorkerOwner != "local-core-whatsapp-worker" ||
		cfg.WorkerBatch != 5 || cfg.WorkerInterval != 2*time.Second || cfg.WorkerLease != 30*time.Second ||
		cfg.WorkerRetryInterval != 5*time.Second || cfg.WorkerShutdownTimeout != 10*time.Second ||
		cfg.WorkerMaxAttempts != 5 || cfg.WorkerStatusInterval != 30*time.Second ||
		cfg.AgentRuntimeTimeout != 60*time.Second {
		t.Fatalf("unexpected worker defaults: %+v", cfg)
	}
	workerType := reflect.TypeOf(cfg)
	for index := 0; index < workerType.NumField(); index++ {
		if strings.Contains(strings.ToLower(workerType.Field(index).Name), "webhook") {
			t.Fatalf("worker configuration must not carry webhook credentials: %s", workerType.Field(index).Name)
		}
	}
	t.Setenv("APP_ENV", "development")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	api, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if api.WAHAWebhookSecret != "api-only-webhook-secret" || api.WAHASession != "default" {
		t.Fatalf("api config missing WAHA ingress config: %+v", api)
	}
}

func TestWorkerConfigEnvParsingAndBounds(t *testing.T) {
	baseWorkerEnv(t)
	t.Setenv("WAHA_SESSION", "production-session")
	t.Setenv("WAHA_BASE_URL", "https://waha.example.test/base/")
	t.Setenv("WAHA_API_KEY", "waha-key")
	t.Setenv("WAHA_HTTP_TIMEOUT", "7s")
	t.Setenv("WHATSAPP_WORKER_OWNER", "worker-a")
	t.Setenv("WHATSAPP_WORKER_BATCH", "9")
	t.Setenv("WHATSAPP_WORKER_INTERVAL", "3s")
	t.Setenv("WHATSAPP_WORKER_LEASE", "45s")
	t.Setenv("WHATSAPP_WORKER_RETRY_INTERVAL", "4s")
	t.Setenv("WHATSAPP_WORKER_SHUTDOWN_TIMEOUT", "12s")
	t.Setenv("WHATSAPP_WORKER_MAX_ATTEMPTS", "7")
	t.Setenv("WHATSAPP_STATUS_INTERVAL", "15s")
	t.Setenv("AGENT_RUNTIME_URL", "http://agent-runtime:8000")
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "runtime-token")
	t.Setenv("AGENT_RUNTIME_TIMEOUT", "90s")
	cfg, err := LoadWorker()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WAHASession != "production-session" || cfg.WAHABaseURL != "https://waha.example.test/base" ||
		cfg.WAHAApiKey != "waha-key" || cfg.WAHAHTTPTimeout != 7*time.Second || cfg.WorkerOwner != "worker-a" ||
		cfg.WorkerBatch != 9 || cfg.WorkerInterval != 3*time.Second || cfg.WorkerLease != 45*time.Second ||
		cfg.WorkerRetryInterval != 4*time.Second || cfg.WorkerShutdownTimeout != 12*time.Second ||
		cfg.WorkerMaxAttempts != 7 || cfg.WorkerStatusInterval != 15*time.Second ||
		cfg.AgentRuntimeTimeout != 90*time.Second {
		t.Fatalf("unexpected parsed worker config: %+v", cfg)
	}

	invalid := []struct {
		key, value, want string
	}{
		{"DATABASE_URL", "", "DATABASE_URL is required"},
		{"WAHA_BASE_URL", "ftp://waha.example.test", "WAHA_BASE_URL"},
		{"WHATSAPP_WORKER_OWNER", strings.Repeat("x", 129), "WHATSAPP_WORKER_OWNER"},
		{"WHATSAPP_WORKER_BATCH", "0", "WHATSAPP_WORKER_BATCH"},
		{"WHATSAPP_WORKER_BATCH", "101", "WHATSAPP_WORKER_BATCH"},
		{"WHATSAPP_WORKER_MAX_ATTEMPTS", "0", "WHATSAPP_WORKER_MAX_ATTEMPTS"},
		{"WHATSAPP_WORKER_INTERVAL", "0s", "must be a positive duration"},
		{"WHATSAPP_STATUS_INTERVAL", "0s", "must be a positive duration"},
		{"WHATSAPP_STATUS_INTERVAL", "-1s", "must be a positive duration"},
		{"WAHA_HTTP_TIMEOUT", "-1s", "must be a positive duration"},
		{"AGENT_RUNTIME_URL", "", "AGENT_RUNTIME_URL is required"},
		{"AGENT_RUNTIME_URL", "/relative", "AGENT_RUNTIME_URL must be an absolute"},
		{"AGENT_RUNTIME_URL", "ftp://agent-runtime:8000", "AGENT_RUNTIME_URL must be an absolute"},
		{"AGENT_RUNTIME_SERVICE_TOKEN", "", "AGENT_RUNTIME_SERVICE_TOKEN is required"},
		{"AGENT_RUNTIME_TIMEOUT", "301s", "AGENT_RUNTIME_TIMEOUT"},
		{"LOG_LEVEL", "verbose", "LOG_LEVEL"},
	}
	for _, test := range invalid {
		t.Run(test.key+"="+test.value, func(t *testing.T) {
			baseWorkerEnv(t)
			t.Setenv(test.key, test.value)
			_, err := LoadWorker()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestMonitoringThresholdConfiguration(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("MONITORING_QUEUE_AGE_WARN_SECONDS", "")
	t.Setenv("MONITORING_WAHA_STALE_SECONDS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MonitoringQueueAgeWarnSeconds != 300*time.Second || cfg.MonitoringWahaStaleSeconds != 120*time.Second {
		t.Fatalf("unexpected monitoring defaults: queue=%v waha=%v", cfg.MonitoringQueueAgeWarnSeconds, cfg.MonitoringWahaStaleSeconds)
	}
	t.Setenv("MONITORING_QUEUE_AGE_WARN_SECONDS", "90s")
	t.Setenv("MONITORING_WAHA_STALE_SECONDS", "45s")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MonitoringQueueAgeWarnSeconds != 90*time.Second || cfg.MonitoringWahaStaleSeconds != 45*time.Second {
		t.Fatalf("unexpected monitoring values: queue=%v waha=%v", cfg.MonitoringQueueAgeWarnSeconds, cfg.MonitoringWahaStaleSeconds)
	}
	t.Setenv("MONITORING_WAHA_STALE_SECONDS", "-1s")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "MONITORING_WAHA_STALE_SECONDS") {
		t.Fatalf("expected monitoring stale bound error, got %v", err)
	}
}

func clearWorkerRelatedEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"APP_ENV", "DATABASE_URL", "LOG_LEVEL", "REDIS_URL", "HTTP_ADDR",
		"AUTH_MODE", "AUTH_DEV_BEARER_TOKEN", "AUTH_DEV_USER_ID",
		"AUTH_JWT_ISSUER", "AUTH_JWT_AUDIENCE", "AUTH_JWT_ALGORITHM", "AUTH_JWT_JWKS_URL",
		"AGENT_RUNTIME_URL", "AGENT_RUNTIME_SERVICE_TOKEN", "AGENT_GO_INTERNAL_TOKEN",
		"WAHA_WEBHOOK_SECRET", "WAHA_SESSION", "WAHA_BASE_URL", "WAHA_API_KEY",
		"KNOWLEDGE_STORAGE_DRIVER", "KNOWLEDGE_STORAGE_LOCAL_ROOT",
		"KNOWLEDGE_R2_ENDPOINT", "KNOWLEDGE_R2_BUCKET", "KNOWLEDGE_R2_PREFIX", "KNOWLEDGE_R2_REGION",
		"KNOWLEDGE_R2_ACCESS_KEY_ID", "KNOWLEDGE_R2_SECRET_ACCESS_KEY",
		"KNOWLEDGE_MAX_FILE_BYTES", "KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES",
		"KNOWLEDGE_MAX_EXTRACTION_BYTES", "KNOWLEDGE_MAX_EXTRACTION_RUNES",
		"KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES", "KNOWLEDGE_MAX_UPLOAD_ATTEMPTS",
		"KNOWLEDGE_MAX_CHUNK_RUNES", "KNOWLEDGE_MAX_CHUNKS",
		"KNOWLEDGE_MAX_DOCX_ENTRIES", "KNOWLEDGE_MAX_DOCX_ENTRY_BYTES", "KNOWLEDGE_MAX_DOCX_TOTAL_BYTES",
		"KNOWLEDGE_BODY_READ_TIMEOUT", "KNOWLEDGE_JOB_ATTENTION_AFTER",
		"KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL",
		"KNOWLEDGE_WORKER_OWNER", "KNOWLEDGE_WORKER_BATCH", "KNOWLEDGE_WORKER_INTERVAL",
		"KNOWLEDGE_WORKER_LEASE", "KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT",
		"KNOWLEDGE_EMBEDDING_ENABLED", "KNOWLEDGE_EMBEDDING_EVAL_LIVE",
		"KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT",
		"KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", "KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE",
		"KNOWLEDGE_EMBEDDING_BATCH", "KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS",
		"KNOWLEDGE_EMBEDDING_LEASE", "KNOWLEDGE_EMBEDDING_INTERVAL",
		"KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", "KNOWLEDGE_EMBEDDING_WORKER_OWNER",
		"VOYAGE_API_KEY", "VOYAGE_API_BASE_URL", "NEURALWATT_API_KEY", "NEURALWATT_API_BASE_URL",
		"KNOWLEDGE_RRF_FTS_WEIGHT", "KNOWLEDGE_RRF_VECTOR_WEIGHT",
		"KNOWLEDGE_VERIFIER_ENABLED", "KNOWLEDGE_VERIFIER_PROVIDER", "KNOWLEDGE_VERIFIER_MODEL",
		"KNOWLEDGE_VERIFIER_API_BASE", "KNOWLEDGE_VERIFIER_API_KEY", "KNOWLEDGE_VERIFIER_TIMEOUT",
		"KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", "KNOWLEDGE_VERIFIER_MAX_CANDIDATES",
		"KNOWLEDGE_VERIFIER_PROMPT_VERSION", "KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS",
		"KNOWLEDGE_VERIFIER_RETRY_BASE",
		"METRICS_ADDR",
	} {
		t.Setenv(key, "")
	}
}

func TestKnowledgeWorkerConfigProductionMinimalEnv(t *testing.T) {
	clearWorkerRelatedEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://worker:worker-pass@db.internal:5432/alulum")

	cfg, err := LoadKnowledgeWorker()
	if err != nil {
		t.Fatalf("minimal production knowledge-worker env must load: %v", err)
	}
	if cfg.Environment != "production" || cfg.DatabaseURL == "" ||
		cfg.StorageDriver != "fs" || cfg.StorageLocalRoot != "/var/lib/alulum/knowledge" ||
		cfg.MaxFileBytes != 25_000_000 || cfg.MaxMultipartRequestBytes != 27_000_000 ||
		cfg.MaxExtractionBytes != 5_242_880 || cfg.MaxExtractionJSONBytes != 12_582_912 ||
		cfg.MaxExtractionRunes != 1_200_000 || cfg.MaxUploadAttempts != 3 ||
		cfg.MaxChunkRunes != 1200 || cfg.MaxChunks != 1000 ||
		cfg.MaxDOCXEntries != 500 || cfg.MaxDOCXEntryBytes != 20*1024*1024 ||
		cfg.MaxDOCXTotalBytes != 50*1024*1024 ||
		cfg.BodyReadTimeout != 120*time.Second || cfg.JobAttentionAfter != 10*time.Minute ||
		cfg.IdempotencyInProgressTTL != 130*time.Second || cfg.WorkerOwner != "" ||
		cfg.WorkerBatch != DefaultKnowledgeWorkerBatch ||
		cfg.WorkerInterval != DefaultKnowledgeWorkerInterval ||
		cfg.WorkerLease != DefaultKnowledgeWorkerLease ||
		cfg.WorkerShutdownTimeout != DefaultKnowledgeWorkerShutdownTimeout {
		t.Fatalf("unexpected knowledge-worker defaults: %+v", cfg)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "production requires AUTH_MODE=jwt") {
		t.Fatalf("API config still requires production auth while worker config must not: %v", err)
	}
}

func TestKnowledgeWorkerConfigParsingAndBounds(t *testing.T) {
	clearWorkerRelatedEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://worker:worker-pass@db.internal:5432/alulum")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/tmp/knowledge-worker-test")
	t.Setenv("KNOWLEDGE_MAX_FILE_BYTES", "1000")
	t.Setenv("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", "2000")
	t.Setenv("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", "2")
	t.Setenv("KNOWLEDGE_BODY_READ_TIMEOUT", "30s")
	t.Setenv("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", "45s")
	t.Setenv("KNOWLEDGE_WORKER_OWNER", "worker-owner")
	t.Setenv("KNOWLEDGE_WORKER_BATCH", "7")
	t.Setenv("KNOWLEDGE_WORKER_INTERVAL", "3s")
	t.Setenv("KNOWLEDGE_WORKER_LEASE", "40s")
	t.Setenv("KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT", "12s")
	cfg, err := LoadKnowledgeWorker()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogLevel != "debug" || cfg.StorageLocalRoot != "/tmp/knowledge-worker-test" ||
		cfg.MaxFileBytes != 1000 || cfg.MaxMultipartRequestBytes != 2000 ||
		cfg.MaxUploadAttempts != 2 || cfg.BodyReadTimeout != 30*time.Second ||
		cfg.IdempotencyInProgressTTL != 45*time.Second || cfg.WorkerOwner != "worker-owner" ||
		cfg.WorkerBatch != 7 || cfg.WorkerInterval != 3*time.Second ||
		cfg.WorkerLease != 40*time.Second || cfg.WorkerShutdownTimeout != 12*time.Second {
		t.Fatalf("unexpected parsed knowledge-worker config: %+v", cfg)
	}

	invalid := []struct {
		key, value, want string
	}{
		{"DATABASE_URL", "", "DATABASE_URL is required"},
		{"DATABASE_URL", "not-a-url", "DATABASE_URL is invalid"},
		{"LOG_LEVEL", "verbose", "LOG_LEVEL"},
		{"KNOWLEDGE_STORAGE_DRIVER", "s3", "KNOWLEDGE_STORAGE_DRIVER must be fs or r2"},
		{"KNOWLEDGE_STORAGE_LOCAL_ROOT", "relative/path", "KNOWLEDGE_STORAGE_LOCAL_ROOT must be an absolute path"},
		{"KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", "1000", "KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES must exceed"},
		{"KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", "4", "KNOWLEDGE_MAX_UPLOAD_ATTEMPTS must not exceed 3"},
		{"KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", "39s", "KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL"},
		{"KNOWLEDGE_WORKER_OWNER", strings.Repeat("x", 129), "KNOWLEDGE_WORKER_OWNER"},
		{"KNOWLEDGE_WORKER_BATCH", "0", "KNOWLEDGE_WORKER_BATCH"},
		{"KNOWLEDGE_WORKER_BATCH", "101", "KNOWLEDGE_WORKER_BATCH"},
		{"KNOWLEDGE_WORKER_INTERVAL", "0s", "KNOWLEDGE_WORKER_INTERVAL"},
		{"KNOWLEDGE_WORKER_LEASE", "-1s", "KNOWLEDGE_WORKER_LEASE"},
		{"KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT", "0s", "KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT"},
	}
	for _, test := range invalid {
		t.Run(test.key+"="+test.value, func(t *testing.T) {
			clearWorkerRelatedEnv(t)
			t.Setenv("APP_ENV", "production")
			t.Setenv("DATABASE_URL", "postgres://worker:worker-pass@db.internal:5432/alulum")
			t.Setenv(test.key, test.value)
			_, err := LoadKnowledgeWorker()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
			if strings.Contains(err.Error(), "worker-pass") {
				t.Fatalf("configuration error leaked secret material: %v", err)
			}
		})
	}
}

func TestKnowledgeEmbeddingWorkerConfigProductionMinimalEnv(t *testing.T) {
	clearWorkerRelatedEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://embed:embed-pass@db.internal:5432/alulum")

	cfg, err := LoadKnowledgeEmbeddingWorker()
	if err != nil {
		t.Fatalf("minimal production embedding-worker env must load: %v", err)
	}
	if cfg.Environment != "production" || cfg.DatabaseURL == "" || cfg.LogLevel != "info" ||
		cfg.KnowledgeEmbeddingEnabled || cfg.KnowledgeEmbeddingVectorBudget != 2*time.Second ||
		cfg.KnowledgeEmbeddingProviderTimeout != 10*time.Second ||
		cfg.KnowledgeEmbeddingProviderAttempts != 3 ||
		cfg.KnowledgeEmbeddingRetryBaseDelay != 200*time.Millisecond ||
		cfg.KnowledgeEmbeddingBatch != DefaultEmbeddingWorkerBatch ||
		cfg.KnowledgeEmbeddingMaxAttempts != DefaultEmbeddingWorkerMaxAttempts ||
		cfg.KnowledgeEmbeddingLease != DefaultEmbeddingWorkerLease ||
		cfg.KnowledgeEmbeddingInterval != DefaultEmbeddingWorkerInterval ||
		cfg.KnowledgeEmbeddingShutdownTimeout != DefaultEmbeddingWorkerShutdownTimeout ||
		cfg.VoyageAPIBaseURL != "https://api.voyageai.com/v1" ||
		cfg.NeuralWattAPIBaseURL != "" || cfg.WorkerOwner != "" {
		t.Fatalf("unexpected embedding-worker defaults: %+v", cfg)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "production requires AUTH_MODE=jwt") {
		t.Fatalf("API config still requires production auth while worker config must not: %v", err)
	}
}

func TestKnowledgeEmbeddingWorkerConfigParsingAndBounds(t *testing.T) {
	clearWorkerRelatedEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://embed:embed-pass@db.internal:5432/alulum")
	t.Setenv("KNOWLEDGE_EMBEDDING_ENABLED", "true")
	t.Setenv("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "3s")
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", "20s")
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", "4")
	t.Setenv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "300ms")
	t.Setenv("KNOWLEDGE_EMBEDDING_BATCH", "8")
	t.Setenv("KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", "2")
	t.Setenv("KNOWLEDGE_EMBEDDING_LEASE", "45s")
	t.Setenv("KNOWLEDGE_EMBEDDING_INTERVAL", "3s")
	t.Setenv("KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", "14s")
	t.Setenv("KNOWLEDGE_EMBEDDING_WORKER_OWNER", "embed-owner")
	t.Setenv("VOYAGE_API_KEY", "voyage-key")
	t.Setenv("VOYAGE_API_BASE_URL", "https://voyage.example.test/v1")
	t.Setenv("NEURALWATT_API_KEY", "neural-key")
	t.Setenv("NEURALWATT_API_BASE_URL", "https://neural.example.test/v1")
	cfg, err := LoadKnowledgeEmbeddingWorker()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.KnowledgeEmbeddingEnabled || cfg.KnowledgeEmbeddingVectorBudget != 3*time.Second ||
		cfg.KnowledgeEmbeddingProviderTimeout != 20*time.Second ||
		cfg.KnowledgeEmbeddingProviderAttempts != 4 ||
		cfg.KnowledgeEmbeddingRetryBaseDelay != 300*time.Millisecond ||
		cfg.KnowledgeEmbeddingBatch != 8 || cfg.KnowledgeEmbeddingMaxAttempts != 2 ||
		cfg.KnowledgeEmbeddingLease != 45*time.Second || cfg.KnowledgeEmbeddingInterval != 3*time.Second ||
		cfg.KnowledgeEmbeddingShutdownTimeout != 14*time.Second || cfg.WorkerOwner != "embed-owner" ||
		cfg.VoyageAPIKey != "voyage-key" || cfg.VoyageAPIBaseURL != "https://voyage.example.test/v1" ||
		cfg.NeuralWattAPIKey != "neural-key" || cfg.NeuralWattAPIBaseURL != "https://neural.example.test/v1" {
		t.Fatalf("unexpected parsed embedding-worker config: %+v", cfg)
	}

	invalid := []struct {
		key, value, want string
	}{
		{"DATABASE_URL", "", "DATABASE_URL is required"},
		{"DATABASE_URL", "not-a-url", "DATABASE_URL is invalid"},
		{"LOG_LEVEL", "verbose", "LOG_LEVEL"},
		{"KNOWLEDGE_EMBEDDING_ENABLED", "yes", "KNOWLEDGE_EMBEDDING_ENABLED"},
		{"KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "6s", "KNOWLEDGE_EMBEDDING_VECTOR_BUDGET"},
		{"KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", "61s", "KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT"},
		{"KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", "6", "KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS"},
		{"KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", "11s", "KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE"},
		{"KNOWLEDGE_EMBEDDING_BATCH", "101", "KNOWLEDGE_EMBEDDING_BATCH"},
		{"KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", "0", "KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS"},
		{"KNOWLEDGE_EMBEDDING_LEASE", "0s", "KNOWLEDGE_EMBEDDING_LEASE"},
		{"KNOWLEDGE_EMBEDDING_INTERVAL", "-1s", "KNOWLEDGE_EMBEDDING_INTERVAL"},
		{"KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", "0s", "KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT"},
		{"KNOWLEDGE_EMBEDDING_WORKER_OWNER", strings.Repeat("x", 129), "KNOWLEDGE_EMBEDDING_WORKER_OWNER"},
		{"VOYAGE_API_BASE_URL", "ftp://voyage.example.test", "VOYAGE_API_BASE_URL"},
		{"NEURALWATT_API_BASE_URL", "ftp://neural.example.test", "NEURALWATT_API_BASE_URL"},
	}
	for _, test := range invalid {
		t.Run(test.key+"="+test.value, func(t *testing.T) {
			clearWorkerRelatedEnv(t)
			t.Setenv("APP_ENV", "production")
			t.Setenv("DATABASE_URL", "postgres://embed:embed-pass@db.internal:5432/alulum")
			t.Setenv(test.key, test.value)
			_, err := LoadKnowledgeEmbeddingWorker()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
			if strings.Contains(err.Error(), "embed-pass") {
				t.Fatalf("configuration error leaked secret material: %v", err)
			}
		})
	}
}
