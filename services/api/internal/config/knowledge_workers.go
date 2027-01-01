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
	OCRProviderNameDeepSeek   = "deepseek"
	OCRProviderNameNeuralwatt = "neuralwatt"

	OCRServiceTierFlex10 = "flex-10"
	OCRServiceTierFlex35 = "flex-35"

	OCRModelDeepSeekV41FlashFlex = "deepseek-v4.1-flash-flex"

	DefaultOCRPageTimeout      = 30 * time.Second
	DefaultOCRJobTimeout       = 10 * time.Minute
	DefaultOCRMaxResponseBytes = 8 * 1024 * 1024
	DefaultOCRConcurrency      = 4

	DefaultOCRNeuralwattConcurrency       = 2
	DefaultOCRNeuralwattFlex35Page        = 6 * time.Minute
	MinOCRNeuralwattFlex35Page            = 5*time.Minute + 30*time.Second
	MaxOCRNeuralwattFlex35Page            = 10 * time.Minute
	DefaultOCRNeuralwattFlex10Page        = 2 * time.Minute
	MinOCRNeuralwattFlex10Page            = 90 * time.Second
	MaxOCRNeuralwattFlex10Page            = 3 * time.Minute
	DefaultOCRNeuralwattJob               = 60 * time.Minute
	MaxOCRNeuralwattJob                   = 120 * time.Minute
	DefaultOCRMaxOutputTokens             = 4096
	LimitOCRMaxOutputTokens               = 8192
	DefaultOCRInlineImageMaxBytes   int64 = 20 * 1024 * 1024
	LimitOCRInlineImageMaxBytes     int64 = 20 * 1024 * 1024
)

// OCRProviderPolicy is the shared non-secret provider/timeout policy loaded by
// both the API and the OCR worker. The API exposes the resolved page/job
// timeouts through KnowledgeIntakePolicy; the worker also uses them for its
// provider transport and page/job contexts.
type OCRProviderPolicy struct {
	Provider    string
	ServiceTier string
	PageTimeout time.Duration
	JobTimeout  time.Duration
}

// LoadOCRProviderPolicy reads only non-secret OCR provider, tier, and timeout
// environment values. Invalid provider/tier/timeouts fail closed in both
// processes even when OCR is disabled.
func LoadOCRProviderPolicy(environment string, envgetter func(string) string) (OCRProviderPolicy, error) {
	if envgetter == nil {
		envgetter = os.Getenv
	}
	provider := strings.TrimSpace(envgetter("KNOWLEDGE_OCR_PROVIDER"))
	if provider == "" {
		provider = OCRProviderNameDeepSeek
	}
	tier := OCRServiceTierFlex35
	switch provider {
	case OCRProviderNameDeepSeek:
		// Tier is unused/ignored for DeepSeek, including invalid values.
	case OCRProviderNameNeuralwatt:
		if raw := strings.TrimSpace(envgetter("KNOWLEDGE_OCR_SERVICE_TIER")); raw != "" {
			tier = raw
		}
		if tier != OCRServiceTierFlex10 && tier != OCRServiceTierFlex35 {
			return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_SERVICE_TIER must be flex-10 or flex-35")
		}
	default:
		return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_PROVIDER must be deepseek or neuralwatt")
	}
	var pageDefault, pageMin, pageMax, jobDefault, jobMax time.Duration
	if provider == OCRProviderNameNeuralwatt {
		if tier == OCRServiceTierFlex10 {
			pageDefault, pageMin, pageMax = DefaultOCRNeuralwattFlex10Page, MinOCRNeuralwattFlex10Page, MaxOCRNeuralwattFlex10Page
		} else {
			pageDefault, pageMin, pageMax = DefaultOCRNeuralwattFlex35Page, MinOCRNeuralwattFlex35Page, MaxOCRNeuralwattFlex35Page
		}
		jobDefault, jobMax = DefaultOCRNeuralwattJob, MaxOCRNeuralwattJob
	} else {
		pageDefault, pageMin, pageMax = DefaultOCRPageTimeout, time.Nanosecond, DefaultOCRPageTimeout
		jobDefault, jobMax = DefaultOCRJobTimeout, DefaultOCRJobTimeout
	}
	pageTimeout, err := positiveDurationValue("KNOWLEDGE_OCR_PAGE_TIMEOUT", envgetter("KNOWLEDGE_OCR_PAGE_TIMEOUT"), pageDefault)
	if err != nil {
		return OCRProviderPolicy{}, err
	}
	if pageTimeout < pageMin || pageTimeout > pageMax {
		if provider == OCRProviderNameNeuralwatt {
			if tier == OCRServiceTierFlex10 {
				return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_PAGE_TIMEOUT for neuralwatt flex-10 must be between 1m30s and 3m")
			}
			return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_PAGE_TIMEOUT for neuralwatt flex-35 must be between 5m30s and 10m")
		}
		return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_PAGE_TIMEOUT must be positive and not exceed 30s")
	}
	jobTimeout, err := positiveDurationValue("KNOWLEDGE_OCR_JOB_TIMEOUT", envgetter("KNOWLEDGE_OCR_JOB_TIMEOUT"), jobDefault)
	if err != nil {
		return OCRProviderPolicy{}, err
	}
	if jobTimeout <= 0 || jobTimeout > jobMax {
		if provider == OCRProviderNameNeuralwatt {
			return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_JOB_TIMEOUT must be positive and not exceed 120m")
		}
		return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_JOB_TIMEOUT must be positive and not exceed 10m")
	}
	if provider == OCRProviderNameNeuralwatt && jobTimeout < pageTimeout {
		return OCRProviderPolicy{}, errors.New("KNOWLEDGE_OCR_JOB_TIMEOUT must be at least KNOWLEDGE_OCR_PAGE_TIMEOUT")
	}
	return OCRProviderPolicy{Provider: provider, ServiceTier: tier, PageTimeout: pageTimeout, JobTimeout: jobTimeout}, nil
}

func positiveDurationValue(name, raw string, fallback time.Duration) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if seconds, err := strconv.Atoi(raw); err == nil {
		if seconds <= 0 {
			return 0, fmt.Errorf("%s must be positive", name)
		}
		return time.Duration(seconds) * time.Second, nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return parsed, nil
}

// ValidateOCRBaseURLForProvider enforces the selected provider's host
// allowlist and rejects credentials, paths, queries, and fragments. Loopback
// HTTP is allowed only for local/test fake-provider runs.
func ValidateOCRBaseURLForProvider(raw, provider, environment string) (string, error) {
	provider = strings.TrimSpace(provider)
	var defaultBase, allowedHost string
	switch provider {
	case OCRProviderNameDeepSeek:
		defaultBase, allowedHost = "https://api.deepseek.com", "api.deepseek.com"
	case OCRProviderNameNeuralwatt:
		defaultBase, allowedHost = "https://api.neuralwatt.com", "api.neuralwatt.com"
	default:
		return "", errors.New("KNOWLEDGE_OCR_PROVIDER must be deepseek or neuralwatt")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultBase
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
	if !loopback && !strings.EqualFold(parsed.Hostname(), allowedHost) {
		return "", errors.New("KNOWLEDGE_OCR_BASE_URL host is not allowlisted")
	}
	if loopback && !allowLoopback {
		return "", errors.New("KNOWLEDGE_OCR_BASE_URL loopback is only allowed for local/test")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// ValidateOCRBaseURL is the DeepSeek-compatible alias retained for existing
// callers and tests.
func ValidateOCRBaseURL(raw, environment string) (string, error) {
	return ValidateOCRBaseURLForProvider(raw, OCRProviderNameDeepSeek, environment)
}

// KnowledgeOCRWorkerConfig is loaded only by cmd/knowledge-ocr-worker. It
// carries the OCR provider key (never exposed to API/general workers), Poppler
// tool settings, storage read config, and bounded job limits.
type KnowledgeOCRWorkerConfig struct {
	Environment                 string
	DatabaseURL                 string
	LogLevel                    string
	StorageDriver               string
	StorageLocalRoot            string
	R2Endpoint                  string
	R2Bucket                    string
	R2Prefix                    string
	R2Region                    string
	R2AccessKeyID               string
	R2SecretAccessKey           string
	MaxFileBytes                int64
	MaxMultipartRequestBytes    int64
	MaxExtractionBytes          int64
	MaxExtractionRunes          int
	MaxExtractionJSONBytes      int64
	MaxUploadAttempts           int
	MaxChunkRunes               int
	MaxChunks                   int
	MaxDOCXEntries              int
	MaxDOCXEntryBytes           int64
	MaxDOCXTotalBytes           int64
	BodyReadTimeout             time.Duration
	JobAttentionAfter           time.Duration
	IdempotencyInProgressTTL    time.Duration
	OCREnabled                  bool
	OCRProvider                 string
	OCRServiceTier              string
	OCRBaseURL                  string
	OCRAPIKey                   string
	OCRModel                    string
	OCRPageTimeout              time.Duration
	OCRJobTimeout               time.Duration
	OCRConcurrency              int
	OCRMaxResponseBytes         int64
	OCRMaxOutputTokens          int
	OCRInlineImageMaxBytes      int64
	OCRInputUSDPerMillion       string
	OCRCachedInputUSDPerMillion string
	OCROutputUSDPerMillion      string
	OCREnergyUSDPerKWh          string
	OCRFlexMultiplier           string
	OCRMonthlyCostCapUSD        string
	OCRPageCostReservationUSD   string
	OCRCostAlertUSD             string
	WorkerOwner                 string
	WorkerLease                 time.Duration
	WorkerHeartbeat             time.Duration
	WorkerInterval              time.Duration
	WorkerShutdownTimeout       time.Duration
	MetricsAddr                 string
}

func LoadKnowledgeOCRWorker() (KnowledgeOCRWorkerConfig, error) {
	cfg := KnowledgeOCRWorkerConfig{
		Environment:                 env("APP_ENV", "development"),
		DatabaseURL:                 strings.TrimSpace(os.Getenv("DATABASE_URL")),
		LogLevel:                    strings.ToLower(env("LOG_LEVEL", "info")),
		StorageDriver:               strings.TrimSpace(env("KNOWLEDGE_STORAGE_DRIVER", "fs")),
		StorageLocalRoot:            strings.TrimSpace(env("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/var/lib/alulum/knowledge")),
		R2Endpoint:                  strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ENDPOINT")),
		R2Bucket:                    strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_BUCKET")),
		R2Prefix:                    strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_PREFIX")),
		R2Region:                    strings.TrimSpace(env("KNOWLEDGE_R2_REGION", "auto")),
		R2AccessKeyID:               strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_ACCESS_KEY_ID")),
		R2SecretAccessKey:           strings.TrimSpace(os.Getenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY")),
		OCRServiceTier:              "",
		OCRBaseURL:                  strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_BASE_URL")),
		OCRAPIKey:                   strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_API_KEY")),
		OCRModel:                    strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_MODEL")),
		OCRInputUSDPerMillion:       strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION")),
		OCRCachedInputUSDPerMillion: strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION")),
		OCROutputUSDPerMillion:      strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION")),
		OCREnergyUSDPerKWh:          strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH")),
		OCRFlexMultiplier:           strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_FLEX_MULTIPLIER")),
		OCRMonthlyCostCapUSD:        strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD")),
		OCRPageCostReservationUSD:   strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD")),
		OCRCostAlertUSD:             strings.TrimSpace(os.Getenv("KNOWLEDGE_OCR_COST_ALERT_USD")),
		WorkerOwner:                 strings.TrimSpace(os.Getenv("KNOWLEDGE_WORKER_OWNER")),
		MetricsAddr:                 strings.TrimSpace(env("METRICS_ADDR", "")),
	}
	policy, err := LoadOCRProviderPolicy(cfg.Environment, os.Getenv)
	if err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	cfg.OCRProvider = policy.Provider
	cfg.OCRServiceTier = policy.ServiceTier
	cfg.OCRPageTimeout = policy.PageTimeout
	cfg.OCRJobTimeout = policy.JobTimeout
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
	defaultConcurrency := DefaultOCRConcurrency
	if cfg.OCRProvider == OCRProviderNameNeuralwatt {
		defaultConcurrency = DefaultOCRNeuralwattConcurrency
	}
	if cfg.OCRConcurrency, err = intEnv("KNOWLEDGE_OCR_CONCURRENCY", defaultConcurrency); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRMaxResponseBytes, err = int64Env("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES", DefaultOCRMaxResponseBytes); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRMaxOutputTokens, err = intEnv("KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS", DefaultOCRMaxOutputTokens); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCRInlineImageMaxBytes, err = int64Env("KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES", DefaultOCRInlineImageMaxBytes); err != nil {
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
	if _, err := ValidateOCRBaseURLForProvider(cfg.OCRBaseURL, cfg.OCRProvider, cfg.Environment); err != nil {
		return KnowledgeOCRWorkerConfig{}, err
	}
	if cfg.OCREnabled && cfg.OCRAPIKey == "" {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_API_KEY is required when KNOWLEDGE_OCR_ENABLED=true")
	}
	if cfg.OCRConcurrency < 1 || cfg.OCRConcurrency > DefaultOCRConcurrency {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_CONCURRENCY must be between 1 and 4")
	}
	if cfg.OCRMaxResponseBytes <= 0 || cfg.OCRMaxResponseBytes > DefaultOCRMaxResponseBytes {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES must be positive and not exceed 8388608")
	}
	if cfg.OCRMaxOutputTokens < 1 || cfg.OCRMaxOutputTokens > LimitOCRMaxOutputTokens {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS must be between 1 and 8192")
	}
	if cfg.OCRInlineImageMaxBytes < 1 || cfg.OCRInlineImageMaxBytes > LimitOCRInlineImageMaxBytes {
		return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES must be positive and not exceed 20971520")
	}
	if cfg.OCRProvider == OCRProviderNameNeuralwatt {
		if cfg.OCRModel == "" {
			cfg.OCRModel = OCRModelDeepSeekV41FlashFlex
		}
		if cfg.OCRModel != OCRModelDeepSeekV41FlashFlex {
			return KnowledgeOCRWorkerConfig{}, errors.New("KNOWLEDGE_OCR_MODEL must be deepseek-v4.1-flash-flex")
		}
		rateEnv := []struct {
			key, value string
			maxOne     bool
		}{
			{"KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", cfg.OCRInputUSDPerMillion, false},
			{"KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION", cfg.OCRCachedInputUSDPerMillion, false},
			{"KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", cfg.OCROutputUSDPerMillion, false},
			{"KNOWLEDGE_OCR_ENERGY_USD_PER_KWH", cfg.OCREnergyUSDPerKWh, false},
			{"KNOWLEDGE_OCR_FLEX_MULTIPLIER", cfg.OCRFlexMultiplier, true},
			{"KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD", cfg.OCRMonthlyCostCapUSD, false},
			{"KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD", cfg.OCRPageCostReservationUSD, false},
		}
		for _, item := range rateEnv {
			if item.value == "" {
				if cfg.OCREnabled {
					return KnowledgeOCRWorkerConfig{}, fmt.Errorf("%s is required when NeuralWatt OCR is enabled", item.key)
				}
				continue
			}
			if err := validatePositiveDecimal(item.key, item.value, item.maxOne); err != nil {
				return KnowledgeOCRWorkerConfig{}, err
			}
		}
		if cfg.OCRCostAlertUSD != "" {
			if err := validatePositiveDecimal("KNOWLEDGE_OCR_COST_ALERT_USD", cfg.OCRCostAlertUSD, false); err != nil {
				return KnowledgeOCRWorkerConfig{}, err
			}
		}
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

func validatePositiveDecimal(name, raw string, maxOne bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "eE") {
		return fmt.Errorf("%s must be a positive finite decimal", name)
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
		return fmt.Errorf("%s must be a positive finite decimal", name)
	}
	if maxOne && parsed > 1 {
		return fmt.Errorf("%s must not exceed 1", name)
	}
	return nil
}
