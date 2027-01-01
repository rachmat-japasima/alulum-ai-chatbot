package config

import (
	"strings"
	"testing"
	"time"
)

func clearOCRWorkerEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("KNOWLEDGE_STORAGE_DRIVER", "fs")
	t.Setenv("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/tmp/alulum-test-knowledge")
	for _, key := range []string{
		"KNOWLEDGE_OCR_ENABLED", "KNOWLEDGE_OCR_PROVIDER", "KNOWLEDGE_OCR_BASE_URL", "KNOWLEDGE_OCR_API_KEY",
		"KNOWLEDGE_OCR_SERVICE_TIER", "KNOWLEDGE_OCR_MODEL",
		"KNOWLEDGE_OCR_PAGE_TIMEOUT", "KNOWLEDGE_OCR_JOB_TIMEOUT", "KNOWLEDGE_OCR_CONCURRENCY",
		"KNOWLEDGE_OCR_MAX_RESPONSE_BYTES", "KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS", "KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES",
		"KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", "KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION",
		"KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", "KNOWLEDGE_OCR_ENERGY_USD_PER_KWH",
		"KNOWLEDGE_OCR_FLEX_MULTIPLIER", "KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD",
		"KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD", "KNOWLEDGE_OCR_COST_ALERT_USD",
		"KNOWLEDGE_WORKER_LEASE", "KNOWLEDGE_OCR_HEARTBEAT",
		"KNOWLEDGE_WORKER_INTERVAL", "KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT", "KNOWLEDGE_WORKER_OWNER",
		"METRICS_ADDR",
	} {
		t.Setenv(key, "")
	}
}

func TestAPIKnowledgeOCRFlagDefaultsOffAndParses(t *testing.T) {
	t.Run("default off", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		t.Setenv("REDIS_URL", "redis://localhost:6379/0")
		t.Setenv("KNOWLEDGE_OCR_ENABLED", "")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.KnowledgeOCREnabled {
			t.Fatal("KNOWLEDGE_OCR_ENABLED defaulted on")
		}
	})
	t.Run("explicit on", func(t *testing.T) {
		clearOCRWorkerEnv(t)
		t.Setenv("REDIS_URL", "redis://localhost:6379/0")
		t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.KnowledgeOCREnabled {
			t.Fatal("KNOWLEDGE_OCR_ENABLED=true was not parsed")
		}
	})
}

func TestKnowledgeOCRWorkerConfigDefaultsAndBounds(t *testing.T) {
	clearOCRWorkerEnv(t)
	cfg, err := LoadKnowledgeOCRWorker()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OCREnabled || cfg.OCRProvider != "deepseek" || cfg.OCRPageTimeout != 30*time.Second ||
		cfg.OCRJobTimeout != 10*time.Minute || cfg.OCRConcurrency != 4 || cfg.OCRMaxResponseBytes != 8*1024*1024 ||
		cfg.WorkerLease != 60*time.Second || cfg.WorkerHeartbeat != 20*time.Second || cfg.WorkerShutdownTimeout != 40*time.Second {
		t.Fatalf("defaults = %+v", cfg)
	}

	clearOCRWorkerEnv(t)
	t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
	t.Setenv("KNOWLEDGE_OCR_API_KEY", "test-placeholder-key")
	t.Setenv("KNOWLEDGE_OCR_BASE_URL", "http://127.0.0.1:18081")
	cfg, err = LoadKnowledgeOCRWorker()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.OCREnabled || cfg.OCRBaseURL != "http://127.0.0.1:18081" {
		t.Fatalf("enabled local config = %+v", cfg)
	}

	cases := []struct {
		name  string
		setup func(t *testing.T)
		want  string
	}{
		{"enabled missing key", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_ENABLED", "true") }, "KNOWLEDGE_OCR_API_KEY"},
		{"unsupported provider", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_PROVIDER", "other") }, "KNOWLEDGE_OCR_PROVIDER"},
		{"production loopback", func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("KNOWLEDGE_OCR_BASE_URL", "http://127.0.0.1:18081")
		}, "KNOWLEDGE_OCR_BASE_URL"},
		{"plain http deepseek", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_BASE_URL", "http://api.deepseek.com") }, "KNOWLEDGE_OCR_BASE_URL"},
		{"base url credentials", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_BASE_URL", "https://u:p@api.deepseek.com") }, "KNOWLEDGE_OCR_BASE_URL"},
		{"base url path", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_BASE_URL", "https://api.deepseek.com/v1") }, "KNOWLEDGE_OCR_BASE_URL"},
		{"page timeout too long", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_PAGE_TIMEOUT", "31s") }, "KNOWLEDGE_OCR_PAGE_TIMEOUT"},
		{"job timeout too long", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_JOB_TIMEOUT", "11m") }, "KNOWLEDGE_OCR_JOB_TIMEOUT"},
		{"concurrency too high", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_CONCURRENCY", "5") }, "KNOWLEDGE_OCR_CONCURRENCY"},
		{"concurrency zero", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_CONCURRENCY", "0") }, "KNOWLEDGE_OCR_CONCURRENCY"},
		{"response bytes too high", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES", "8388609") }, "KNOWLEDGE_OCR_MAX_RESPONSE_BYTES"},
		{"heartbeat not below lease", func(t *testing.T) {
			t.Setenv("KNOWLEDGE_WORKER_LEASE", "20s")
			t.Setenv("KNOWLEDGE_OCR_HEARTBEAT", "20s")
		}, "KNOWLEDGE_WORKER_LEASE"},
		{"bad bool", func(t *testing.T) { t.Setenv("KNOWLEDGE_OCR_ENABLED", "maybe") }, "KNOWLEDGE_OCR_ENABLED"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			clearOCRWorkerEnv(t)
			test.setup(t)
			_, err := LoadKnowledgeOCRWorker()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want mention of %s", err, test.want)
			}
		})
	}

	clearOCRWorkerEnv(t)
	t.Setenv("KNOWLEDGE_OCR_ENABLED", "true")
	t.Setenv("KNOWLEDGE_OCR_API_KEY", "test-placeholder-key")
	t.Setenv("KNOWLEDGE_OCR_BASE_URL", "https://api.deepseek.com")
	if _, err := LoadKnowledgeOCRWorker(); err != nil {
		t.Fatalf("production allowlisted base URL rejected: %v", err)
	}
}
