package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultAgentTimeout = 60 * time.Second

// Config is loaded once at process startup. Environment-specific secrets are
// intentionally absent from this value's string representation.
type Config struct {
	Environment                        string
	HTTPAddr                           string
	DatabaseURL                        string
	RedisURL                           string
	LogLevel                           string
	CORSAllowedOrigins                 []string
	AgentTimeout                       time.Duration
	AgentHeartbeat                     time.Duration
	AgentLease                         time.Duration
	RecoveryInterval                   time.Duration
	RecoveryGrace                      time.Duration
	RecoveryBatchSize                  int
	ShutdownDrain                      time.Duration
	ShutdownTimeout                    time.Duration
	AgentRuntimeURL                    string
	AgentRuntimeToken                  string
	KnowledgeServiceToken              string
	DevAuthBearerToken                 string
	DevAuthUserID                      string
	AuthMode                           string
	JWTIssuer                          string
	JWTAudience                        string
	JWTAlgorithm                       string
	JWKSURL                            string
	JWKSHTTPTimeout                    time.Duration
	JWKSCacheTTL                       time.Duration
	JWKSNegativeTTL                    time.Duration
	JWTMaximumLifetime                 time.Duration
	JWTClockSkew                       time.Duration
	KnowledgeStorageDriver             string
	KnowledgeStorageLocalRoot          string
	KnowledgeR2Endpoint                string
	KnowledgeR2Bucket                  string
	KnowledgeR2Prefix                  string
	KnowledgeR2Region                  string
	KnowledgeR2AccessKeyID             string
	KnowledgeR2SecretAccessKey         string
	KnowledgeMaxFileBytes              int64
	KnowledgeMaxMultipartRequestBytes  int64
	KnowledgeMaxExtractionBytes        int64
	KnowledgeMaxExtractionRunes        int
	KnowledgeMaxExtractionJSONBytes    int64
	KnowledgeMaxUploadAttempts         int
	KnowledgeMaxChunkRunes             int
	KnowledgeMaxChunks                 int
	KnowledgeMaxDOCXEntries            int
	KnowledgeMaxDOCXEntryBytes         int64
	KnowledgeMaxDOCXTotalBytes         int64
	KnowledgeBodyReadTimeout           time.Duration
	KnowledgeJobAttentionAfter         time.Duration
	KnowledgeIdempotencyInProgressTTL  time.Duration
	KnowledgeOCREnabled                bool
	KnowledgeOCRProvider               string
	KnowledgeOCRServiceTier            string
	KnowledgeOCRPageTimeout            time.Duration
	KnowledgeOCRJobTimeout             time.Duration
	KnowledgeEmbeddingEnabled          bool
	KnowledgeEmbeddingEvalLive         bool
	KnowledgeEmbeddingVectorBudget     time.Duration
	KnowledgeEmbeddingProviderTimeout  time.Duration
	KnowledgeEmbeddingProviderAttempts int
	KnowledgeEmbeddingRetryBaseDelay   time.Duration
	KnowledgeEmbeddingBatch            int
	KnowledgeEmbeddingMaxAttempts      int
	KnowledgeEmbeddingLease            time.Duration
	KnowledgeEmbeddingInterval         time.Duration
	KnowledgeEmbeddingShutdownTimeout  time.Duration
	VoyageAPIKey                       string
	VoyageAPIBaseURL                   string
	NeuralWattAPIKey                   string
	NeuralWattAPIBaseURL               string
	KnowledgeRRFFTSWeight              float64
	KnowledgeRRFVectorWeight           float64
	KnowledgeVerifierEnabled           bool
	KnowledgeVerifierProvider          string
	KnowledgeVerifierModel             string
	KnowledgeVerifierAPIBase           string
	KnowledgeVerifierAPIKey            string
	KnowledgeVerifierTimeout           time.Duration
	KnowledgeVerifierMaxAttempts       int
	KnowledgeVerifierMaxCandidates     int
	KnowledgeVerifierPromptVersion     string
	KnowledgeVerifierMaxOutputTokens   int
	KnowledgeVerifierRetryBase         time.Duration
	WAHAWebhookSecret                  string
	WAHASession                        string
	MonitoringQueueAgeWarnSeconds      time.Duration
	MonitoringWahaStaleSeconds         time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		Environment:                env("APP_ENV", "development"),
		HTTPAddr:                   env("HTTP_ADDR", ":8080"),
		DatabaseURL:                strings.TrimSpace(os.Getenv("DATABASE_URL")),
		RedisURL:                   env("REDIS_URL", "redis://localhost:6379/0"),
		LogLevel:                   strings.ToLower(env("LOG_LEVEL", "info")),
		CORSAllowedOrigins:         splitCSV(env("CORS_ALLOWED_ORIGINS", "http://localhost:3000")),
		AgentRuntimeURL:            strings.TrimSpace(os.Getenv("AGENT_RUNTIME_URL")),
		AgentRuntimeToken:          strings.TrimSpace(os.Getenv("AGENT_RUNTIME_SERVICE_TOKEN")),
		KnowledgeServiceToken:      strings.TrimSpace(os.Getenv("AGENT_GO_INTERNAL_TOKEN")),
		DevAuthBearerToken:         strings.TrimSpace(os.Getenv("AUTH_DEV_BEARER_TOKEN")),
		DevAuthUserID:              strings.TrimSpace(os.Getenv("AUTH_DEV_USER_ID")),
		AuthMode:                   strings.ToLower(env("AUTH_MODE", "disabled")),
		JWTIssuer:                  strings.TrimSpace(os.Getenv("AUTH_JWT_ISSUER")),
		JWTAudience:                strings.TrimSpace(os.Getenv("AUTH_JWT_AUDIENCE")),
		JWTAlgorithm:               strings.TrimSpace(env("AUTH_JWT_ALGORITHM", "EdDSA")),
		JWKSURL:                    strings.TrimSpace(os.Getenv("AUTH_JWT_JWKS_URL")),
		KnowledgeStorageDriver:     strings.TrimSpace(env("KNOWLEDGE_STORAGE_DRIVER", "fs")),
		KnowledgeStorageLocalRoot:  strings.TrimSpace(env("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/var/lib/alulum/knowledge")),
		KnowledgeR2Endpoint:        strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ENDPOINT")),
		KnowledgeR2Bucket:          strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_BUCKET")),
		KnowledgeR2Prefix:          strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_PREFIX")),
		KnowledgeR2Region:          strings.TrimSpace(env("KNOWLEDGE_R2_REGION", "auto")),
		KnowledgeR2AccessKeyID:     strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ACCESS_KEY_ID")),
		KnowledgeR2SecretAccessKey: strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY")),
		VoyageAPIKey:               strings.TrimSpace(os.Getenv("VOYAGE_API_KEY")),
		VoyageAPIBaseURL:           strings.TrimSpace(env("VOYAGE_API_BASE_URL", "https://api.voyageai.com/v1")),
		NeuralWattAPIKey:           strings.TrimSpace(os.Getenv("NEURALWATT_API_KEY")),
		NeuralWattAPIBaseURL:       strings.TrimSpace(os.Getenv("NEURALWATT_API_BASE_URL")),
		KnowledgeVerifierProvider:  env("KNOWLEDGE_VERIFIER_PROVIDER", "deepseek"),
		KnowledgeVerifierModel:     strings.TrimSpace(os.Getenv("KNOWLEDGE_VERIFIER_MODEL")),
		KnowledgeVerifierAPIBase:   strings.TrimSpace(os.Getenv("KNOWLEDGE_VERIFIER_API_BASE")),
		KnowledgeVerifierAPIKey:    strings.TrimSpace(os.Getenv("KNOWLEDGE_VERIFIER_API_KEY")),
		WAHAWebhookSecret:          strings.TrimSpace(os.Getenv("WAHA_WEBHOOK_SECRET")),
		WAHASession:                strings.TrimSpace(env("WAHA_SESSION", "default")),
	}

	var err error
	if cfg.AgentTimeout, err = durationEnv("AGENT_RUNTIME_TIMEOUT", defaultAgentTimeout); err != nil {
		return Config{}, err
	}
	if cfg.AgentHeartbeat, err = durationEnv("AGENT_HEARTBEAT_INTERVAL", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.AgentLease, err = durationEnv("AGENT_LEASE_DURATION", 20*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.RecoveryInterval, err = durationEnv("RECOVERY_INTERVAL", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.RecoveryGrace, err = durationEnv("RECOVERY_RUNTIME_GRACE", 15*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownDrain, err = durationEnv("SHUTDOWN_DRAIN", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout, err = durationEnv("SHUTDOWN_TIMEOUT", 15*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.MonitoringQueueAgeWarnSeconds, err = durationEnv("MONITORING_QUEUE_AGE_WARN_SECONDS", 300*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.MonitoringWahaStaleSeconds, err = durationEnv("MONITORING_WAHA_STALE_SECONDS", 120*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.JWKSHTTPTimeout, err = durationEnv("AUTH_JWKS_HTTP_TIMEOUT", 3*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.JWKSCacheTTL, err = durationEnv("AUTH_JWKS_CACHE_TTL", 5*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.JWKSNegativeTTL, err = durationEnv("AUTH_JWKS_NEGATIVE_TTL", 30*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.JWTMaximumLifetime, err = durationEnv("AUTH_JWT_MAX_TTL", 60*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.JWTClockSkew, err = durationEnvAllowZero("AUTH_JWT_CLOCK_SKEW", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxFileBytes, err = int64Env("KNOWLEDGE_MAX_FILE_BYTES", 25_000_000); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxMultipartRequestBytes, err = int64Env("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", 27_000_000); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxExtractionBytes, err = int64Env("KNOWLEDGE_MAX_EXTRACTION_BYTES", 5_242_880); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxExtractionJSONBytes, err = int64Env("KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES", 12_582_912); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxDOCXEntryBytes, err = int64Env("KNOWLEDGE_MAX_DOCX_ENTRY_BYTES", 20*1024*1024); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxDOCXTotalBytes, err = int64Env("KNOWLEDGE_MAX_DOCX_TOTAL_BYTES", 50*1024*1024); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxExtractionRunes, err = intEnv("KNOWLEDGE_MAX_EXTRACTION_RUNES", 1_200_000); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxUploadAttempts, err = intEnv("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", 3); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxChunkRunes, err = intEnv("KNOWLEDGE_MAX_CHUNK_RUNES", 1200); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxChunks, err = intEnv("KNOWLEDGE_MAX_CHUNKS", 1000); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeMaxDOCXEntries, err = intEnv("KNOWLEDGE_MAX_DOCX_ENTRIES", 500); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeBodyReadTimeout, err = durationEnv("KNOWLEDGE_BODY_READ_TIMEOUT", 120*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeJobAttentionAfter, err = durationEnv("KNOWLEDGE_JOB_ATTENTION_AFTER", 10*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeIdempotencyInProgressTTL, err = durationEnv("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", 130*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeOCREnabled, err = boolEnv("KNOWLEDGE_OCR_ENABLED", false); err != nil {
		return Config{}, err
	}
	ocrPolicy, err := LoadOCRProviderPolicy(cfg.Environment, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.KnowledgeOCRProvider = ocrPolicy.Provider
	cfg.KnowledgeOCRServiceTier = ocrPolicy.ServiceTier
	cfg.KnowledgeOCRPageTimeout = ocrPolicy.PageTimeout
	cfg.KnowledgeOCRJobTimeout = ocrPolicy.JobTimeout
	if cfg.KnowledgeEmbeddingEnabled, err = boolEnv("KNOWLEDGE_EMBEDDING_ENABLED", false); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingEvalLive, err = boolEnv("KNOWLEDGE_EMBEDDING_EVAL_LIVE", false); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingVectorBudget, err = durationEnv("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", 2*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingProviderTimeout, err = durationEnv("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingProviderAttempts, err = intEnv("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", 3); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingRetryBaseDelay, err = durationEnv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", 200*time.Millisecond); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingBatch, err = intEnv("KNOWLEDGE_EMBEDDING_BATCH", 16); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingMaxAttempts, err = intEnv("KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", 5); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingLease, err = durationEnv("KNOWLEDGE_EMBEDDING_LEASE", 60*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingInterval, err = durationEnv("KNOWLEDGE_EMBEDDING_INTERVAL", 2*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeEmbeddingShutdownTimeout, err = durationEnv("KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeRRFFTSWeight, err = weightEnv("KNOWLEDGE_RRF_FTS_WEIGHT", 1.0); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeRRFVectorWeight, err = weightEnv("KNOWLEDGE_RRF_VECTOR_WEIGHT", 1.0); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeVerifierEnabled, err = boolEnv("KNOWLEDGE_VERIFIER_ENABLED", false); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeVerifierTimeout, err = durationEnv("KNOWLEDGE_VERIFIER_TIMEOUT", 3*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeVerifierMaxAttempts, err = intEnv("KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", 1); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeVerifierMaxCandidates, err = intEnv("KNOWLEDGE_VERIFIER_MAX_CANDIDATES", 5); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeVerifierMaxOutputTokens, err = intEnv("KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS", 64); err != nil {
		return Config{}, err
	}
	if cfg.KnowledgeVerifierRetryBase, err = durationEnv("KNOWLEDGE_VERIFIER_RETRY_BASE", 200*time.Millisecond); err != nil {
		return Config{}, err
	}
	cfg.KnowledgeVerifierPromptVersion = env("KNOWLEDGE_VERIFIER_PROMPT_VERSION", "knowledge-verifier-v1")
	cfg.RecoveryBatchSize = 20
	if raw := strings.TrimSpace(os.Getenv("RECOVERY_BATCH_SIZE")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 || parsed > 100 {
			return Config{}, errors.New("RECOVERY_BATCH_SIZE must be an integer between 1 and 100")
		}
		cfg.RecoveryBatchSize = parsed
	}
	if cfg.AgentTimeout > 5*time.Minute {
		return Config{}, errors.New("AGENT_RUNTIME_TIMEOUT must not exceed 5m")
	}
	if cfg.AgentHeartbeat >= cfg.AgentLease {
		return Config{}, errors.New("AGENT_HEARTBEAT_INTERVAL must be shorter than AGENT_LEASE_DURATION")
	}
	if cfg.ShutdownDrain >= cfg.ShutdownTimeout {
		return Config{}, errors.New("SHUTDOWN_DRAIN must be shorter than SHUTDOWN_TIMEOUT")
	}

	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if _, err := url.ParseRequestURI(cfg.DatabaseURL); err != nil {
		return Config{}, fmt.Errorf("DATABASE_URL is invalid: %w", err)
	}
	if _, err := url.ParseRequestURI(cfg.RedisURL); err != nil {
		return Config{}, fmt.Errorf("REDIS_URL is invalid: %w", err)
	}
	if cfg.AgentRuntimeURL != "" {
		parsed, err := url.ParseRequestURI(cfg.AgentRuntimeURL)
		if err != nil || parsed.Host == "" {
			return Config{}, errors.New("AGENT_RUNTIME_URL must be an absolute URL")
		}
		if cfg.AgentRuntimeToken == "" {
			return Config{}, errors.New("AGENT_RUNTIME_SERVICE_TOKEN is required when AGENT_RUNTIME_URL is set")
		}
		if cfg.KnowledgeServiceToken == "" {
			return Config{}, errors.New("AGENT_GO_INTERNAL_TOKEN is required when AGENT_RUNTIME_URL is set")
		}
	}
	if cfg.DevAuthBearerToken != "" {
		if cfg.Environment != "development" && cfg.Environment != "test" {
			return Config{}, errors.New("AUTH_DEV_BEARER_TOKEN is only allowed in development or test")
		}
		if cfg.DevAuthUserID == "" {
			return Config{}, errors.New("AUTH_DEV_USER_ID is required when AUTH_DEV_BEARER_TOKEN is set")
		}
	}
	switch cfg.AuthMode {
	case "disabled", "development":
	case "jwt":
		if cfg.JWTIssuer == "" || cfg.JWTAudience == "" || cfg.JWKSURL == "" {
			return Config{}, errors.New("AUTH_JWT_ISSUER, AUTH_JWT_AUDIENCE, and AUTH_JWT_JWKS_URL are required when AUTH_MODE=jwt")
		}
		jwksURL, parseErr := url.ParseRequestURI(cfg.JWKSURL)
		if parseErr != nil || jwksURL.Host == "" {
			return Config{}, errors.New("AUTH_JWT_JWKS_URL must be an absolute URL")
		}
		if cfg.JWTMaximumLifetime > 60*time.Second {
			return Config{}, errors.New("AUTH_JWT_MAX_TTL must not exceed 60s")
		}
		if cfg.JWKSNegativeTTL > 5*time.Minute {
			return Config{}, errors.New("AUTH_JWKS_NEGATIVE_TTL must not exceed 5m")
		}
		if cfg.JWTAlgorithm != "EdDSA" {
			return Config{}, errors.New("AUTH_JWT_ALGORITHM must be EdDSA")
		}
		if cfg.JWTClockSkew > 5*time.Second {
			return Config{}, errors.New("AUTH_JWT_CLOCK_SKEW must not exceed 5s")
		}
	default:
		return Config{}, errors.New("AUTH_MODE must be disabled, development, or jwt")
	}
	if cfg.AuthMode == "development" && cfg.DevAuthBearerToken == "" {
		return Config{}, errors.New("AUTH_MODE=development requires AUTH_DEV_BEARER_TOKEN")
	}
	if cfg.AuthMode == "jwt" && cfg.DevAuthBearerToken != "" {
		return Config{}, errors.New("development authentication cannot be enabled with AUTH_MODE=jwt")
	}
	if cfg.Environment == "production" && cfg.AuthMode != "jwt" {
		return Config{}, errors.New("production requires AUTH_MODE=jwt")
	}
	if cfg.LogLevel != "debug" && cfg.LogLevel != "info" && cfg.LogLevel != "warn" && cfg.LogLevel != "error" {
		return Config{}, errors.New("LOG_LEVEL must be debug, info, warn, or error")
	}
	switch cfg.KnowledgeStorageDriver {
	case "fs":
		if !filepath.IsAbs(cfg.KnowledgeStorageLocalRoot) {
			return Config{}, errors.New("KNOWLEDGE_STORAGE_LOCAL_ROOT must be an absolute path")
		}
	case "r2":
		if err := validateR2StorageConfig(cfg.KnowledgeR2Endpoint, cfg.KnowledgeR2Bucket, cfg.KnowledgeR2Prefix, cfg.KnowledgeR2Region, cfg.KnowledgeR2AccessKeyID, cfg.KnowledgeR2SecretAccessKey); err != nil {
			return Config{}, err
		}
	default:
		return Config{}, errors.New("KNOWLEDGE_STORAGE_DRIVER must be fs or r2")
	}
	if cfg.KnowledgeMaxMultipartRequestBytes <= cfg.KnowledgeMaxFileBytes {
		return Config{}, errors.New("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES must exceed KNOWLEDGE_MAX_FILE_BYTES")
	}
	if cfg.KnowledgeMaxUploadAttempts > 3 {
		return Config{}, errors.New("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS must not exceed 3")
	}
	if cfg.KnowledgeIdempotencyInProgressTTL < cfg.KnowledgeBodyReadTimeout+10*time.Second {
		return Config{}, errors.New("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL must provide at least 10s after KNOWLEDGE_BODY_READ_TIMEOUT")
	}
	if cfg.KnowledgeEmbeddingVectorBudget <= 0 || cfg.KnowledgeEmbeddingVectorBudget > 5*time.Second {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET must be positive and not exceed 5s")
	}
	if cfg.KnowledgeEmbeddingProviderTimeout <= 0 || cfg.KnowledgeEmbeddingProviderTimeout > 60*time.Second {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT must be positive and not exceed 60s")
	}
	if cfg.KnowledgeEmbeddingProviderAttempts < 1 || cfg.KnowledgeEmbeddingProviderAttempts > 5 {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS must be between 1 and 5")
	}
	if cfg.KnowledgeEmbeddingRetryBaseDelay <= 0 || cfg.KnowledgeEmbeddingRetryBaseDelay > 10*time.Second {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE must be positive and not exceed 10s")
	}
	if cfg.KnowledgeEmbeddingBatch < 1 || cfg.KnowledgeEmbeddingBatch > 100 {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_BATCH must be between 1 and 100")
	}
	if cfg.KnowledgeEmbeddingMaxAttempts < 1 || cfg.KnowledgeEmbeddingMaxAttempts > 5 {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS must be between 1 and 5")
	}
	if cfg.KnowledgeEmbeddingLease <= 0 {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_LEASE must be positive")
	}
	if cfg.KnowledgeEmbeddingInterval <= 0 {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_INTERVAL must be positive")
	}
	if cfg.KnowledgeEmbeddingShutdownTimeout <= 0 {
		return Config{}, errors.New("KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT must be positive")
	}
	if err := validateOptionalHTTPURL("VOYAGE_API_BASE_URL", cfg.VoyageAPIBaseURL); err != nil {
		return Config{}, err
	}
	if err := validateOptionalHTTPURL("NEURALWATT_API_BASE_URL", cfg.NeuralWattAPIBaseURL); err != nil {
		return Config{}, err
	}
	if math.IsNaN(cfg.KnowledgeRRFFTSWeight) || math.IsInf(cfg.KnowledgeRRFFTSWeight, 0) || cfg.KnowledgeRRFFTSWeight < 0 ||
		math.IsNaN(cfg.KnowledgeRRFVectorWeight) || math.IsInf(cfg.KnowledgeRRFVectorWeight, 0) || cfg.KnowledgeRRFVectorWeight < 0 {
		return Config{}, errors.New("KNOWLEDGE_RRF_FTS_WEIGHT and KNOWLEDGE_RRF_VECTOR_WEIGHT must be finite and non-negative")
	}
	if cfg.KnowledgeVerifierPromptVersion != "knowledge-verifier-v1" {
		return Config{}, errors.New("KNOWLEDGE_VERIFIER_PROMPT_VERSION must be knowledge-verifier-v1")
	}
	if cfg.KnowledgeVerifierTimeout <= 0 || cfg.KnowledgeVerifierTimeout > 10*time.Second {
		return Config{}, errors.New("KNOWLEDGE_VERIFIER_TIMEOUT must be positive and not exceed 10s")
	}
	if cfg.KnowledgeVerifierMaxAttempts < 1 || cfg.KnowledgeVerifierMaxAttempts > 3 {
		return Config{}, errors.New("KNOWLEDGE_VERIFIER_MAX_ATTEMPTS must be between 1 and 3")
	}
	if cfg.KnowledgeVerifierMaxCandidates < 5 || cfg.KnowledgeVerifierMaxCandidates > 8 {
		return Config{}, errors.New("KNOWLEDGE_VERIFIER_MAX_CANDIDATES must be between 5 and 8")
	}
	if cfg.KnowledgeVerifierMaxOutputTokens < 16 || cfg.KnowledgeVerifierMaxOutputTokens > 256 {
		return Config{}, errors.New("KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS must be between 16 and 256")
	}
	if cfg.KnowledgeVerifierRetryBase <= 0 || cfg.KnowledgeVerifierRetryBase > 2*time.Second {
		return Config{}, errors.New("KNOWLEDGE_VERIFIER_RETRY_BASE must be positive and not exceed 2s")
	}
	if cfg.KnowledgeVerifierEnabled {
		if cfg.Environment == "production" {
			return Config{}, errors.New("KNOWLEDGE_VERIFIER_ENABLED is not approved for production")
		}
		if strings.TrimSpace(cfg.KnowledgeVerifierModel) == "" {
			return Config{}, errors.New("KNOWLEDGE_VERIFIER_MODEL is required when KNOWLEDGE_VERIFIER_ENABLED=true")
		}
		if err := validateOptionalHTTPURL("KNOWLEDGE_VERIFIER_API_BASE", cfg.KnowledgeVerifierAPIBase); err != nil {
			return Config{}, err
		}
		if cfg.KnowledgeVerifierAPIBase == "" {
			return Config{}, errors.New("KNOWLEDGE_VERIFIER_API_BASE is required when KNOWLEDGE_VERIFIER_ENABLED=true")
		}
		if cfg.KnowledgeVerifierAPIKey == "" {
			return Config{}, errors.New("KNOWLEDGE_VERIFIER_API_KEY is required when KNOWLEDGE_VERIFIER_ENABLED=true")
		}
	} else if err := validateOptionalHTTPURL("KNOWLEDGE_VERIFIER_API_BASE", cfg.KnowledgeVerifierAPIBase); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validateOptionalHTTPURL(name, value string) error {
	if value == "" {
		return nil
	}
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("%s must be an absolute http or https URL", name)
	}
	return nil
}

func boolEnv(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", key)
	}
	return parsed, nil
}

func weightEnv(key string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 {
		return 0, fmt.Errorf("%s must be a finite non-negative number", key)
	}
	return parsed, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	if seconds, err := strconv.Atoi(raw); err == nil {
		if seconds <= 0 {
			return 0, fmt.Errorf("%s must be positive", key)
		}
		return time.Duration(seconds) * time.Second, nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return parsed, nil
}

func durationEnvAllowZero(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("%s must be a non-negative duration", key)
	}
	return parsed, nil
}

func int64Env(key string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return parsed, nil
}

func intEnv(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return parsed, nil
}
