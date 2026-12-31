package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultKnowledgeWorkerOwner           = ""
	DefaultKnowledgeWorkerBatch           = 5
	DefaultKnowledgeWorkerInterval        = 2 * time.Second
	DefaultKnowledgeWorkerLease           = 60 * time.Second
	DefaultKnowledgeWorkerShutdownTimeout = 10 * time.Second

	DefaultEmbeddingWorkerBatch           = 16
	DefaultEmbeddingWorkerMaxAttempts     = 5
	DefaultEmbeddingWorkerLease           = 60 * time.Second
	DefaultEmbeddingWorkerInterval        = 2 * time.Second
	DefaultEmbeddingWorkerShutdownTimeout = 10 * time.Second
	DefaultEmbeddingVectorBudget          = 2 * time.Second
	DefaultEmbeddingProviderTimeout       = 10 * time.Second
	DefaultEmbeddingProviderAttempts      = 3
	DefaultEmbeddingRetryBaseDelay        = 200 * time.Millisecond
)

// KnowledgeWorkerConfig is loaded only by cmd/knowledge-worker. It carries the
// extraction intake/storage settings and worker poll settings the worker
// actually uses; API-only auth, Redis, webhook, and agent-runtime settings are
// not required in production.
type KnowledgeWorkerConfig struct {
	Environment              string
	DatabaseURL              string
	LogLevel                 string
	StorageDriver            string
	StorageLocalRoot         string
	R2Endpoint               string
	R2Bucket                 string
	R2Prefix                 string
	R2Region                 string
	R2AccessKeyID            string
	R2SecretAccessKey        string
	MaxFileBytes             int64
	MaxMultipartRequestBytes int64
	MaxExtractionBytes       int64
	MaxExtractionRunes       int
	MaxExtractionJSONBytes   int64
	MaxUploadAttempts        int
	MaxChunkRunes            int
	MaxChunks                int
	MaxDOCXEntries           int
	MaxDOCXEntryBytes        int64
	MaxDOCXTotalBytes        int64
	BodyReadTimeout          time.Duration
	JobAttentionAfter        time.Duration
	IdempotencyInProgressTTL time.Duration
	WorkerOwner              string
	WorkerBatch              int
	WorkerInterval           time.Duration
	WorkerLease              time.Duration
	WorkerShutdownTimeout    time.Duration
	MetricsAddr              string
}

func LoadKnowledgeWorker() (KnowledgeWorkerConfig, error) {
	cfg := KnowledgeWorkerConfig{
		Environment:       env("APP_ENV", "development"),
		DatabaseURL:       strings.TrimSpace(os.Getenv("DATABASE_URL")),
		LogLevel:          strings.ToLower(env("LOG_LEVEL", "info")),
		StorageDriver:     strings.TrimSpace(env("KNOWLEDGE_STORAGE_DRIVER", "fs")),
		StorageLocalRoot:  strings.TrimSpace(env("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/var/lib/alulum/knowledge")),
		R2Endpoint:        strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ENDPOINT")),
		R2Bucket:          strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_BUCKET")),
		R2Prefix:          strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_PREFIX")),
		R2Region:          strings.TrimSpace(env("KNOWLEDGE_R2_REGION", "auto")),
		R2AccessKeyID:     strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ACCESS_KEY_ID")),
		R2SecretAccessKey: strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY")),
		WorkerOwner:       strings.TrimSpace(os.Getenv("KNOWLEDGE_WORKER_OWNER")),
		MetricsAddr:       strings.TrimSpace(os.Getenv("METRICS_ADDR")),
	}
	var err error
	if cfg.MaxFileBytes, err = int64Env("KNOWLEDGE_MAX_FILE_BYTES", 25_000_000); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxMultipartRequestBytes, err = int64Env("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", 27_000_000); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxExtractionBytes, err = int64Env("KNOWLEDGE_MAX_EXTRACTION_BYTES", 5_242_880); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxExtractionJSONBytes, err = int64Env("KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES", 12_582_912); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxDOCXEntryBytes, err = int64Env("KNOWLEDGE_MAX_DOCX_ENTRY_BYTES", 20*1024*1024); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxDOCXTotalBytes, err = int64Env("KNOWLEDGE_MAX_DOCX_TOTAL_BYTES", 50*1024*1024); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxExtractionRunes, err = intEnv("KNOWLEDGE_MAX_EXTRACTION_RUNES", 1_200_000); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxUploadAttempts, err = intEnv("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", 3); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxChunkRunes, err = intEnv("KNOWLEDGE_MAX_CHUNK_RUNES", 1200); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxChunks, err = intEnv("KNOWLEDGE_MAX_CHUNKS", 1000); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.MaxDOCXEntries, err = intEnv("KNOWLEDGE_MAX_DOCX_ENTRIES", 500); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.BodyReadTimeout, err = durationEnv("KNOWLEDGE_BODY_READ_TIMEOUT", 120*time.Second); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.JobAttentionAfter, err = durationEnv("KNOWLEDGE_JOB_ATTENTION_AFTER", 10*time.Minute); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.IdempotencyInProgressTTL, err = durationEnv("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", 130*time.Second); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.WorkerBatch, err = boundedIntEnv("KNOWLEDGE_WORKER_BATCH", DefaultKnowledgeWorkerBatch, 1, 100); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.WorkerInterval, err = durationEnv("KNOWLEDGE_WORKER_INTERVAL", DefaultKnowledgeWorkerInterval); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.WorkerLease, err = durationEnv("KNOWLEDGE_WORKER_LEASE", DefaultKnowledgeWorkerLease); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.WorkerShutdownTimeout, err = durationEnv("KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT", DefaultKnowledgeWorkerShutdownTimeout); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	if cfg.DatabaseURL == "" {
		return KnowledgeWorkerConfig{}, errors.New("DATABASE_URL is required")
	}
	if _, err := url.ParseRequestURI(cfg.DatabaseURL); err != nil {
		return KnowledgeWorkerConfig{}, fmt.Errorf("DATABASE_URL is invalid: %w", err)
	}
	if cfg.LogLevel != "debug" && cfg.LogLevel != "info" && cfg.LogLevel != "warn" && cfg.LogLevel != "error" {
		return KnowledgeWorkerConfig{}, errors.New("LOG_LEVEL must be debug, info, warn, or error")
	}
	switch cfg.StorageDriver {
	case "fs":
		if !filepath.IsAbs(cfg.StorageLocalRoot) {
			return KnowledgeWorkerConfig{}, errors.New("KNOWLEDGE_STORAGE_LOCAL_ROOT must be an absolute path")
		}
	case "r2":
		if err := validateR2StorageConfig(cfg.R2Endpoint, cfg.R2Bucket, cfg.R2Prefix, cfg.R2Region, cfg.R2AccessKeyID, cfg.R2SecretAccessKey); err != nil {
			return KnowledgeWorkerConfig{}, err
		}
	default:
		return KnowledgeWorkerConfig{}, errors.New("KNOWLEDGE_STORAGE_DRIVER must be fs or r2")
	}
	if cfg.MaxMultipartRequestBytes <= cfg.MaxFileBytes {
		return KnowledgeWorkerConfig{}, errors.New("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES must exceed KNOWLEDGE_MAX_FILE_BYTES")
	}
	if len(cfg.WorkerOwner) > 128 {
		return KnowledgeWorkerConfig{}, errors.New("KNOWLEDGE_WORKER_OWNER must not exceed 128 characters")
	}
	if cfg.MaxUploadAttempts > 3 {
		return KnowledgeWorkerConfig{}, errors.New("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS must not exceed 3")
	}
	if cfg.IdempotencyInProgressTTL < cfg.BodyReadTimeout+10*time.Second {
		return KnowledgeWorkerConfig{}, errors.New("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL must provide at least 10s after KNOWLEDGE_BODY_READ_TIMEOUT")
	}
	if err := validateOptionalListenAddr("METRICS_ADDR", cfg.MetricsAddr); err != nil {
		return KnowledgeWorkerConfig{}, err
	}
	return cfg, nil
}

// KnowledgeEmbeddingWorkerConfig is loaded only by
// cmd/knowledge-embedding-worker. It requires only database, embedding provider,
// and worker poll settings; API auth/Redis/webhook settings are not required.
type KnowledgeEmbeddingWorkerConfig struct {
	Environment                        string
	DatabaseURL                        string
	LogLevel                           string
	KnowledgeEmbeddingEnabled          bool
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
	WorkerOwner                        string
	MetricsAddr                        string
}

func LoadKnowledgeEmbeddingWorker() (KnowledgeEmbeddingWorkerConfig, error) {
	cfg := KnowledgeEmbeddingWorkerConfig{
		Environment:          env("APP_ENV", "development"),
		DatabaseURL:          strings.TrimSpace(os.Getenv("DATABASE_URL")),
		LogLevel:             strings.ToLower(env("LOG_LEVEL", "info")),
		VoyageAPIKey:         strings.TrimSpace(os.Getenv("VOYAGE_API_KEY")),
		VoyageAPIBaseURL:     strings.TrimSpace(env("VOYAGE_API_BASE_URL", "https://api.voyageai.com/v1")),
		NeuralWattAPIKey:     strings.TrimSpace(os.Getenv("NEURALWATT_API_KEY")),
		NeuralWattAPIBaseURL: strings.TrimSpace(os.Getenv("NEURALWATT_API_BASE_URL")),
		WorkerOwner:          strings.TrimSpace(os.Getenv("KNOWLEDGE_EMBEDDING_WORKER_OWNER")),
		MetricsAddr:          strings.TrimSpace(os.Getenv("METRICS_ADDR")),
	}
	var err error
	if cfg.KnowledgeEmbeddingEnabled, err = boolEnv("KNOWLEDGE_EMBEDDING_ENABLED", false); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingVectorBudget, err = durationEnv("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", DefaultEmbeddingVectorBudget); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingProviderTimeout, err = durationEnv("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT", DefaultEmbeddingProviderTimeout); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingProviderAttempts, err = intEnv("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", DefaultEmbeddingProviderAttempts); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingRetryBaseDelay, err = durationEnv("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE", DefaultEmbeddingRetryBaseDelay); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingBatch, err = intEnv("KNOWLEDGE_EMBEDDING_BATCH", DefaultEmbeddingWorkerBatch); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingMaxAttempts, err = intEnv("KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS", DefaultEmbeddingWorkerMaxAttempts); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingLease, err = durationEnv("KNOWLEDGE_EMBEDDING_LEASE", DefaultEmbeddingWorkerLease); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingInterval, err = durationEnv("KNOWLEDGE_EMBEDDING_INTERVAL", DefaultEmbeddingWorkerInterval); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.KnowledgeEmbeddingShutdownTimeout, err = durationEnv("KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT", DefaultEmbeddingWorkerShutdownTimeout); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if cfg.DatabaseURL == "" {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("DATABASE_URL is required")
	}
	if _, err := url.ParseRequestURI(cfg.DatabaseURL); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, fmt.Errorf("DATABASE_URL is invalid: %w", err)
	}
	if cfg.LogLevel != "debug" && cfg.LogLevel != "info" && cfg.LogLevel != "warn" && cfg.LogLevel != "error" {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("LOG_LEVEL must be debug, info, warn, or error")
	}
	if cfg.KnowledgeEmbeddingVectorBudget <= 0 || cfg.KnowledgeEmbeddingVectorBudget > 5*time.Second {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_VECTOR_BUDGET must be positive and not exceed 5s")
	}
	if cfg.KnowledgeEmbeddingProviderTimeout <= 0 || cfg.KnowledgeEmbeddingProviderTimeout > 60*time.Second {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT must be positive and not exceed 60s")
	}
	if cfg.KnowledgeEmbeddingProviderAttempts < 1 || cfg.KnowledgeEmbeddingProviderAttempts > 5 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS must be between 1 and 5")
	}
	if cfg.KnowledgeEmbeddingRetryBaseDelay <= 0 || cfg.KnowledgeEmbeddingRetryBaseDelay > 10*time.Second {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE must be positive and not exceed 10s")
	}
	if cfg.KnowledgeEmbeddingBatch < 1 || cfg.KnowledgeEmbeddingBatch > 100 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_BATCH must be between 1 and 100")
	}
	if cfg.KnowledgeEmbeddingMaxAttempts < 1 || cfg.KnowledgeEmbeddingMaxAttempts > 5 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS must be between 1 and 5")
	}
	if cfg.KnowledgeEmbeddingLease <= 0 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_LEASE must be positive")
	}
	if cfg.KnowledgeEmbeddingInterval <= 0 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_INTERVAL must be positive")
	}
	if cfg.KnowledgeEmbeddingShutdownTimeout <= 0 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT must be positive")
	}
	if cfg.WorkerOwner != "" && len(cfg.WorkerOwner) > 128 {
		return KnowledgeEmbeddingWorkerConfig{}, errors.New("KNOWLEDGE_EMBEDDING_WORKER_OWNER must not exceed 128 characters")
	}
	if err := validateOptionalListenAddr("METRICS_ADDR", cfg.MetricsAddr); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if err := validateOptionalHTTPURL("VOYAGE_API_BASE_URL", cfg.VoyageAPIBaseURL); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	if err := validateOptionalHTTPURL("NEURALWATT_API_BASE_URL", cfg.NeuralWattAPIBaseURL); err != nil {
		return KnowledgeEmbeddingWorkerConfig{}, err
	}
	return cfg, nil
}

const (
	DefaultOCRPageTimeout      = 30 * time.Second
	DefaultOCRJobTimeout       = 10 * time.Minute
	DefaultOCRMaxResponseBytes = 8 * 1024 * 1024
	DefaultOCRConcurrency      = 4
)

// ValidateOCRBaseURL enforces the production host allowlist and rejects
// credentials, paths, queries, and fragments. Loopback is allowed only for
// local/test fake-provider runs.
func ValidateOCRBaseURL(raw, environment string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "https://api.deepseek.com"
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("KNOWLEDGE_OCR_BASE_URL must be an absolute URL without credentials, path, query, or fragment")
	}
	loopback := isLoopbackHost(parsed.Hostname())
	allowLoopback := environment == "local" || environment == "test"
	if parsed.Scheme != "https" {
		if !(parsed.Scheme == "http" && loopback && allowLoopback) {
			return "", errors.New("KNOWLEDGE_OCR_BASE_URL must use https")
		}
	}
	if !loopback && !strings.EqualFold(parsed.Hostname(), "api.deepseek.com") {
		return "", errors.New("KNOWLEDGE_OCR_BASE_URL host is not allowlisted")
	}
	if loopback && !allowLoopback {
		return "", errors.New("KNOWLEDGE_OCR_BASE_URL loopback is only allowed for local/test")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// KnowledgeOCRWorkerConfig is loaded only by cmd/knowledge-ocr-worker. It
// carries the OCR provider key (never exposed to API/general workers), Poppler
// tool settings, storage read config, and bounded job limits.
type KnowledgeOCRWorkerConfig struct {
	Environment              string
	DatabaseURL              string
	LogLevel                 string
	StorageDriver            string
	StorageLocalRoot         string
	R2Endpoint               string
	R2Bucket                 string
	R2Prefix                 string
	R2Region                 string
	R2AccessKeyID            string
	R2SecretAccessKey        string
	MaxFileBytes             int64
	MaxMultipartRequestBytes int64
	MaxExtractionBytes       int64
	MaxExtractionRunes       int
	MaxExtractionJSONBytes   int64
	MaxUploadAttempts        int
	MaxChunkRunes            int
	MaxChunks                int
	MaxDOCXEntries           int
	MaxDOCXEntryBytes        int64
	MaxDOCXTotalBytes        int64
	BodyReadTimeout          time.Duration
	JobAttentionAfter        time.Duration
	IdempotencyInProgressTTL time.Duration
	OCREnabled               bool
	OCRProvider              string
	OCRBaseURL               string
	OCRAPIKey                string
	OCRPageTimeout           time.Duration
	OCRJobTimeout            time.Duration
	OCRConcurrency           int
	OCRMaxResponseBytes      int64
	WorkerOwner              string
	WorkerLease              time.Duration
	WorkerHeartbeat          time.Duration
	WorkerInterval           time.Duration
	WorkerShutdownTimeout    time.Duration
	MetricsAddr              string
}

func LoadKnowledgeOCRWorker() (KnowledgeOCRWorkerConfig, error) {
	cfg := KnowledgeOCRWorkerConfig{
		Environment:       env("APP_ENV", "development"),
		DatabaseURL:       strings.TrimSpace(os.Getenv("DATABASE_URL")),
		LogLevel:          strings.ToLower(env("LOG_LEVEL", "info")),
		StorageDriver:     strings.TrimSpace(env("KNOWLEDGE_STORAGE_DRIVER", "fs")),
		StorageLocalRoot:  strings.TrimSpace(env("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/var/lib/alulum/knowledge")),
		R2Endpoint:        strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ENDPOINT")),
		R2Bucket:          strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_BUCKET")),
		R2Prefix:          strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_PREFIX")),
		R2Region:          strings.TrimSpace(env("KNOWLEDGE_R2_REGION", "auto")),
		R2AccessKeyID:     strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ACCESS_KEY_ID")),
		R2SecretAccessKey: strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY")),
		OCRProvider:       env("KNOWLEDGE_OCR_PROVIDER", "deepseek"),
		OCRBaseURL:        strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_BASE_URL")),
		OCRAPIKey:         strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_API_KEY")),
		WorkerOwner:       strings.TrimSpace(os.Getenv("KNOWLEDGE_WORKER_OWNER")),
		MetricsAddr:       strings.TrimSpace(env("METRICS_ADDR", "")),
	}
	var err error
	if cfg.MaxFileBytes, err = int64Env("KNOWLEDGE_MAX_FILE_BYTES", 25_000_000); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxMultipartRequestBytes, err = int64Env("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", 27_000_000); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxExtractionBytes, err = int64Env("KNOWLEDGE_MAX_EXTRACTION_BYTES", 5_242_880); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxExtractionJSONBytes, err = int64Env("KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES", 12_582_912); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxDOCXEntryBytes, err = int64Env("KNOWLEDGE_MAX_DOCX_ENTRY_BYTES", 20*1024*1024); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxDOCXTotalBytes, err = int64Env("KNOWLEDGE_MAX_DOCX_TOTAL_BYTES", 50*1024*1024); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxExtractionRunes, err = intEnv("KNOWLEDGE_MAX_EXTRACTION_RUNES", 1_200_000); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxUploadAttempts, err = intEnv("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", 3); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxChunkRunes, err = intEnv("KNOWLEDGE_MAX_CHUNK_RUNES", 1200); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxChunks, err = intEnv("KNOWLEDGE_MAX_CHUNKS", 1000); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.MaxDOCXEntries, err = intEnv("KNOWLEDGE_MAX_DOCX_ENTRIES", 500); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.BodyReadTimeout, err = durationEnv("KNOWLEDGE_BODY_READ_TIMEOUT", 120*time.Second); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.JobAttentionAfter, err = durationEnv("KNOWLEDGE_JOB_ATTENTION_AFTER", 10*time.Minute); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.IdempotencyInProgressTTL, err = durationEnv("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", 130*time.Second); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCREnabled, err = boolEnv("KNOWLEDGE_OCR_ENABLED", false); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRPageTimeout, err = durationEnv("KNOWLEDGE_OCR_PAGE_TIMEOUT", DefaultOCRPageTimeout); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRJobTimeout, err = durationEnv("KNOWLEDGE_OCR_JOB_TIMEOUT", DefaultOCRJobTimeout); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRConcurrency, err = intEnv("KNOWLEDGE_OCR_CONCURRENCY", DefaultOCRConcurrency); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRMaxResponseBytes, err = int64Env("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES", DefaultOCRMaxResponseBytes); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.WorkerLease, err = durationEnv("KNOWLEDGE_WORKER_LEASE", 60*time.Second); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.WorkerHeartbeat, err = durationEnv("KNOWLEDGE_OCR_HEARTBEAT", 20*time.Second); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.WorkerInterval, err = durationEnv("KNOWLEDGE_WORKER_INTERVAL", 2*time.Second); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.WorkerShutdownTimeout, err = durationEnv("KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT", 40*time.Second); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.DatabaseURL == "" {
		return KnowledgeOCRWorkerConfig{}, errors.New("DATABASE_URL is required")
	}
	if _, err := url.ParseRequestURI(cfg.DatabaseURL); err != nil {
		return KnowledgeOCRWorkerConfig{}, fmt.Errorf("DATABASE_URL is invalid: %w", err)
	}
	if cfg.LogLevel != "debug" && cfg.LogLevel != "info" && cfg.LogLevel != "warn" && cfg.LogLevel != "error" {
		return KnowledgeOCRWorkerConfig{}, errors.New("LOG_LEVEL must be debug, info, warn, or error")
	}
	switch cfg.StorageDriver {
	case "fs":
		if !filepath.IsAbs(cfg.StorageLocalRoot) {
			return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_STORAGE_LOCAL_ROOT must be an absolute path")
		}
	case "r2":
		if err := validateR2StorageConfig(cfg.R2Endpoint, cfg.R2Bucket, cfg.R2Prefix, cfg.R2Region, cfg.R2AccessKeyID, cfg.R2SecretAccessKey); err != nil {
			return KnowledgeOCRWorkerConfig{}, err
		}
	default:
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_STORAGE_DRIVER must be fs or r2")
	}
	if cfg.OCRProvider != "deepseek" {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_PROVIDER must be deepseek")
	}
	if _, err := ValidateOCRBaseURL(cfg.OCRBaseURL, cfg.Environment); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCREnabled && cfg.OCRAPIKey == "" {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_API_KEY is required when KNOWLEDGE_OCR_ENABLED=true")
	}
	if cfg.OCRPageTimeout <= 0 || cfg.OCRPageTimeout > DefaultOCRPageTimeout {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_PAGE_TIMEOUT must be positive and not exceed 30s")
	}
	if cfg.OCRJobTimeout <= 0 || cfg.OCRJobTimeout > DefaultOCRJobTimeout {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_JOB_TIMEOUT must be positive and not exceed 10m")
	}
	if cfg.OCRConcurrency < 1 || cfg.OCRConcurrency > DefaultOCRConcurrency {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_CONCURRENCY must be between 1 and 4")
	}
	if cfg.OCRMaxResponseBytes <= 0 || cfg.OCRMaxResponseBytes > DefaultOCRMaxResponseBytes {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES must be positive and not exceed 8388608")
	}
	if cfg.WorkerLease <= 0 || cfg.WorkerHeartbeat <= 0 || cfg.WorkerHeartbeat >= cfg.WorkerLease {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_WORKER_LEASE must exceed a positive heartbeat")
	}
	if cfg.WorkerInterval <= 0 || cfg.WorkerShutdownTimeout <= 0 {
		return KnowledgeOCRWorkerConfig{}, errors.New("worker interval and shutdown timeout must be positive")
	}
	if cfg.WorkerOwner != "" && len(cfg.WorkerOwner) > 128 {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_WORKER_OWNER must not exceed 128 characters")
	}
	if err := validateOptionalListenAddr("METRICS_ADDR", cfg.MetricsAddr); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	return cfg, nil
}
