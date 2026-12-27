package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadEmbeddingEvalDefaultsFailClosed(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	for _, key := range []string{
		"KNOWLEDGE_EMBEDDING_EVAL_LIVE", "KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL",
		"KNOWLEDGE_EMBEDDING_VECTOR_BUDGET", "KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT",
		"KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS", "KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE",
		"KNOWLEDGE_EMBEDDING_BATCH", "VOYAGE_API_KEY", "VOYAGE_API_BASE_URL",
		"NEURALWATT_API_KEY", "NEURALWATT_API_BASE_URL",
		"KNOWLEDGE_RRF_FTS_WEIGHT", "KNOWLEDGE_RRF_VECTOR_WEIGHT",
	} {
		t.Setenv(key, "")
	}
	cfg, err := LoadEmbeddingEval()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Live || cfg.ProviderBatch != 16 || cfg.VectorBudget != 2*time.Second || cfg.VoyageAPIBaseURL != "https://api.voyageai.com/v1" {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestLoadEmbeddingEvalRejectsProductionEnvironment(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	_, err := LoadEmbeddingEval()
	if err == nil || !strings.Contains(err.Error(), "APP_ENV=production") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadEmbeddingEvalRejectsInvalidGuardWithoutEchoingValues(t *testing.T) {
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_LIVE", "secret-invalid-value")
	_, err := LoadEmbeddingEval()
	if err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_EMBEDDING_EVAL_LIVE") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "secret-invalid-value") {
		t.Fatalf("error echoed environment value: %v", err)
	}
}
