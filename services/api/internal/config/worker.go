package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultWAHASession               = "default"
	DefaultWAHABaseURL               = "http://waha-harness:3000"
	DefaultWAHAHTTPTimeout           = 10 * time.Second
	DefaultWhatsAppWorkerOwner       = "local-core-whatsapp-worker"
	DefaultWhatsAppWorkerBatch       = 5
	DefaultWhatsAppWorkerInterval    = 2 * time.Second
	DefaultWhatsAppWorkerLease       = 30 * time.Second
	DefaultWhatsAppWorkerRetry       = 5 * time.Second
	DefaultWhatsAppWorkerShutdown    = 10 * time.Second
	DefaultWhatsAppWorkerMaxAttempts = 5
	DefaultWhatsAppStatusInterval    = 30 * time.Second
)

// WorkerConfig is loaded only by cmd/whatsapp-worker. It intentionally has no
// webhook secret: the API verifies inbound webhooks; the worker only sends.
type WorkerConfig struct {
	Environment           string
	DatabaseURL           string
	LogLevel              string
	WAHASession           string
	WAHABaseURL           string
	WAHAApiKey            string
	WAHAHTTPTimeout       time.Duration
	WorkerOwner           string
	WorkerBatch           int
	WorkerInterval        time.Duration
	WorkerLease           time.Duration
	WorkerRetryInterval   time.Duration
	WorkerShutdownTimeout time.Duration
	WorkerMaxAttempts     int
	WorkerStatusInterval  time.Duration
	AgentRuntimeURL       string
	AgentRuntimeToken     string
	AgentRuntimeTimeout   time.Duration
	KnowledgeServiceToken string
	MetricsAddr           string
}

func LoadWorker() (WorkerConfig, error) {
	cfg := WorkerConfig{
		Environment:           env("APP_ENV", "development"),
		DatabaseURL:           strings.TrimSpace(os.Getenv("DATABASE_URL")),
		LogLevel:              strings.ToLower(env("LOG_LEVEL", "info")),
		WAHASession:           strings.TrimSpace(env("WAHA_SESSION", DefaultWAHASession)),
		WAHABaseURL:           strings.TrimRight(strings.TrimSpace(env("WAHA_BASE_URL", DefaultWAHABaseURL)), "/"),
		WAHAApiKey:            strings.TrimSpace(os.Getenv("WAHA_API_KEY")),
		WorkerOwner:           env("WHATSAPP_WORKER_OWNER", DefaultWhatsAppWorkerOwner),
		AgentRuntimeURL:       strings.TrimSpace(os.Getenv("AGENT_RUNTIME_URL")),
		AgentRuntimeToken:     strings.TrimSpace(os.Getenv("AGENT_RUNTIME_SERVICE_TOKEN")),
		KnowledgeServiceToken: strings.TrimSpace(os.Getenv("AGENT_GO_INTERNAL_TOKEN")),
		MetricsAddr:           strings.TrimSpace(os.Getenv("METRICS_ADDR")),
	}
	var err error
	if cfg.WAHAHTTPTimeout, err = durationEnv("WAHA_HTTP_TIMEOUT", DefaultWAHAHTTPTimeout); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerInterval, err = durationEnv("WHATSAPP_WORKER_INTERVAL", DefaultWhatsAppWorkerInterval); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerLease, err = durationEnv("WHATSAPP_WORKER_LEASE", DefaultWhatsAppWorkerLease); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerRetryInterval, err = durationEnv("WHATSAPP_WORKER_RETRY_INTERVAL", DefaultWhatsAppWorkerRetry); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerShutdownTimeout, err = durationEnv("WHATSAPP_WORKER_SHUTDOWN_TIMEOUT", DefaultWhatsAppWorkerShutdown); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerStatusInterval, err = durationEnv("WHATSAPP_STATUS_INTERVAL", DefaultWhatsAppStatusInterval); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.AgentRuntimeTimeout, err = durationEnv("AGENT_RUNTIME_TIMEOUT", 60*time.Second); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerBatch, err = boundedIntEnv("WHATSAPP_WORKER_BATCH", DefaultWhatsAppWorkerBatch, 1, 100); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.WorkerMaxAttempts, err = boundedIntEnv("WHATSAPP_WORKER_MAX_ATTEMPTS", DefaultWhatsAppWorkerMaxAttempts, 1, 100); err != nil {
		return WorkerConfig{}, err
	}
	if cfg.DatabaseURL == "" {
		return WorkerConfig{}, errors.New("DATABASE_URL is required")
	}
	if _, err := url.ParseRequestURI(cfg.DatabaseURL); err != nil {
		return WorkerConfig{}, fmt.Errorf("DATABASE_URL is invalid: %w", err)
	}
	baseURL, err := url.ParseRequestURI(cfg.WAHABaseURL)
	if err != nil || baseURL.Host == "" || (baseURL.Scheme != "http" && baseURL.Scheme != "https") {
		return WorkerConfig{}, errors.New("WAHA_BASE_URL must be an absolute http or https URL")
	}
	if cfg.WAHASession == "" {
		return WorkerConfig{}, errors.New("WAHA_SESSION is required")
	}
	if cfg.WorkerOwner == "" {
		return WorkerConfig{}, errors.New("WHATSAPP_WORKER_OWNER is required")
	}
	if len(cfg.WorkerOwner) > 128 {
		return WorkerConfig{}, errors.New("WHATSAPP_WORKER_OWNER must not exceed 128 characters")
	}
	if cfg.WorkerInterval <= 0 || cfg.WorkerLease <= 0 || cfg.WorkerRetryInterval <= 0 || cfg.WorkerShutdownTimeout <= 0 || cfg.WAHAHTTPTimeout <= 0 || cfg.WorkerStatusInterval <= 0 {
		return WorkerConfig{}, errors.New("worker, WAHA, and status timeouts must be positive durations")
	}
	if cfg.AgentRuntimeTimeout <= 0 || cfg.AgentRuntimeTimeout > 5*time.Minute {
		return WorkerConfig{}, errors.New("AGENT_RUNTIME_TIMEOUT must be between 1ns and 5m")
	}
	if cfg.AgentRuntimeURL == "" {
		return WorkerConfig{}, errors.New("AGENT_RUNTIME_URL is required")
	}
	parsed, parseErr := url.ParseRequestURI(cfg.AgentRuntimeURL)
	if parseErr != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return WorkerConfig{}, errors.New("AGENT_RUNTIME_URL must be an absolute http or https URL")
	}
	if cfg.AgentRuntimeToken == "" {
		return WorkerConfig{}, errors.New("AGENT_RUNTIME_SERVICE_TOKEN is required")
	}
	if cfg.LogLevel != "debug" && cfg.LogLevel != "info" && cfg.LogLevel != "warn" && cfg.LogLevel != "error" {
		return WorkerConfig{}, errors.New("LOG_LEVEL must be debug, info, warn, or error")
	}
	if err := validateOptionalListenAddr("METRICS_ADDR", cfg.MetricsAddr); err != nil {
		return WorkerConfig{}, err
	}
	return cfg, nil
}

func validateOptionalListenAddr(key, value string) error {
	if value == "" {
		return nil
	}
	_, port, err := net.SplitHostPort(value)
	if err != nil {
		return fmt.Errorf("%s must be a host:port listen address", key)
	}
	parsed, err := strconv.Atoi(port)
	if err != nil || parsed < 1 || parsed > 65535 {
		return fmt.Errorf("%s must use a port between 1 and 65535", key)
	}
	return nil
}

func boundedIntEnv(key string, fallback, minimum, maximum int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, fmt.Errorf("%s must be an integer between %d and %d", key, minimum, maximum)
	}
	return parsed, nil
}
