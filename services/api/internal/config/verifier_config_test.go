package config

import (
	"strings"
	"testing"
	"time"
)

func clearVerifierEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AGENT_RUNTIME_URL", "")
	t.Setenv("AUTH_DEV_BEARER_TOKEN", "")
	t.Setenv("AGENT_LLM_API_KEY", "")
	t.Setenv("AGENT_LLM_MODEL", "")
	t.Setenv("AGENT_LLM_API_BASE", "")
	t.Setenv("VOYAGE_API_KEY", "")
	t.Setenv("NEURALWATT_API_KEY", "")
	for _, key := range []string{
		"KNOWLEDGE_RRF_FTS_WEIGHT", "KNOWLEDGE_RRF_VECTOR_WEIGHT",
		"KNOWLEDGE_VERIFIER_ENABLED", "KNOWLEDGE_VERIFIER_PROVIDER",
		"KNOWLEDGE_VERIFIER_MODEL", "KNOWLEDGE_VERIFIER_API_BASE",
		"KNOWLEDGE_VERIFIER_API_KEY", "KNOWLEDGE_VERIFIER_TIMEOUT",
		"KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", "KNOWLEDGE_VERIFIER_MAX_CANDIDATES",
		"KNOWLEDGE_VERIFIER_PROMPT_VERSION", "KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS",
		"KNOWLEDGE_VERIFIER_RETRY_BASE",
	} {
		t.Setenv(key, "")
	}
}

func TestVerifierAndRRFConfigDefaultsAreDark(t *testing.T) {
	clearVerifierEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KnowledgeRRFFTSWeight != 1.0 || cfg.KnowledgeRRFVectorWeight != 1.0 {
		t.Fatalf("RRF defaults = %v/%v", cfg.KnowledgeRRFFTSWeight, cfg.KnowledgeRRFVectorWeight)
	}
	if cfg.KnowledgeVerifierEnabled || cfg.KnowledgeVerifierProvider != "deepseek" ||
		cfg.KnowledgeVerifierModel != "" || cfg.KnowledgeVerifierAPIBase != "" ||
		cfg.KnowledgeVerifierAPIKey != "" || cfg.KnowledgeVerifierTimeout != 3*time.Second ||
		cfg.KnowledgeVerifierMaxAttempts != 1 || cfg.KnowledgeVerifierMaxCandidates != 5 ||
		cfg.KnowledgeVerifierPromptVersion != "knowledge-verifier-v1" ||
		cfg.KnowledgeVerifierMaxOutputTokens != 64 || cfg.KnowledgeVerifierRetryBase != 200*time.Millisecond {
		t.Fatalf("verifier defaults = %+v", cfg)
	}
}

func TestVerifierAndRRFConfigParsing(t *testing.T) {
	clearVerifierEnv(t)
	t.Setenv("KNOWLEDGE_RRF_FTS_WEIGHT", "0.75")
	t.Setenv("KNOWLEDGE_RRF_VECTOR_WEIGHT", "1.25")
	t.Setenv("KNOWLEDGE_VERIFIER_ENABLED", "true")
	t.Setenv("KNOWLEDGE_VERIFIER_PROVIDER", "openai-compatible")
	t.Setenv("KNOWLEDGE_VERIFIER_MODEL", "deepseek-chat")
	t.Setenv("KNOWLEDGE_VERIFIER_API_BASE", "https://verifier.example.test/v1")
	t.Setenv("KNOWLEDGE_VERIFIER_API_KEY", "verifier-placeholder-secret")
	t.Setenv("KNOWLEDGE_VERIFIER_TIMEOUT", "5s")
	t.Setenv("KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", "2")
	t.Setenv("KNOWLEDGE_VERIFIER_MAX_CANDIDATES", "8")
	t.Setenv("KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS", "128")
	t.Setenv("KNOWLEDGE_VERIFIER_RETRY_BASE", "300ms")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KnowledgeRRFFTSWeight != 0.75 || cfg.KnowledgeRRFVectorWeight != 1.25 ||
		!cfg.KnowledgeVerifierEnabled || cfg.KnowledgeVerifierProvider != "openai-compatible" ||
		cfg.KnowledgeVerifierModel != "deepseek-chat" ||
		cfg.KnowledgeVerifierAPIBase != "https://verifier.example.test/v1" ||
		cfg.KnowledgeVerifierAPIKey != "verifier-placeholder-secret" ||
		cfg.KnowledgeVerifierTimeout != 5*time.Second || cfg.KnowledgeVerifierMaxAttempts != 2 ||
		cfg.KnowledgeVerifierMaxCandidates != 8 || cfg.KnowledgeVerifierMaxOutputTokens != 128 ||
		cfg.KnowledgeVerifierRetryBase != 300*time.Millisecond ||
		cfg.KnowledgeVerifierPromptVersion != "knowledge-verifier-v1" {
		t.Fatalf("parsed verifier config = %+v", cfg)
	}
}

func TestVerifierAndRRFConfigValidation(t *testing.T) {
	validEnabled := func(t *testing.T) {
		clearVerifierEnv(t)
		t.Setenv("KNOWLEDGE_VERIFIER_ENABLED", "true")
		t.Setenv("KNOWLEDGE_VERIFIER_MODEL", "deepseek-chat")
		t.Setenv("KNOWLEDGE_VERIFIER_API_BASE", "https://verifier.example.test/v1")
		t.Setenv("KNOWLEDGE_VERIFIER_API_KEY", "super-secret-verifier-key")
	}

	cases := []struct {
		name  string
		setup func(*testing.T)
		want  string
	}{
		{"negative rrf fts", func(t *testing.T) { t.Setenv("KNOWLEDGE_RRF_FTS_WEIGHT", "-0.1") }, "KNOWLEDGE_RRF_FTS_WEIGHT"},
		{"nan rrf vector", func(t *testing.T) { t.Setenv("KNOWLEDGE_RRF_VECTOR_WEIGHT", "NaN") }, "KNOWLEDGE_RRF_VECTOR_WEIGHT"},
		{"inf rrf fts", func(t *testing.T) { t.Setenv("KNOWLEDGE_RRF_FTS_WEIGHT", "Inf") }, "KNOWLEDGE_RRF_FTS_WEIGHT"},
		{"invalid rrf", func(t *testing.T) { t.Setenv("KNOWLEDGE_RRF_VECTOR_WEIGHT", "abc") }, "KNOWLEDGE_RRF_VECTOR_WEIGHT"},
		{"prompt version", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_PROMPT_VERSION", "other") }, "KNOWLEDGE_VERIFIER_PROMPT_VERSION"},
		{"timeout zero", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_TIMEOUT", "0s") }, "KNOWLEDGE_VERIFIER_TIMEOUT"},
		{"timeout too large", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_TIMEOUT", "11s") }, "KNOWLEDGE_VERIFIER_TIMEOUT"},
		{"attempts zero", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", "0") }, "KNOWLEDGE_VERIFIER_MAX_ATTEMPTS"},
		{"attempts too large", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_MAX_ATTEMPTS", "4") }, "KNOWLEDGE_VERIFIER_MAX_ATTEMPTS"},
		{"candidates too few", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_MAX_CANDIDATES", "4") }, "KNOWLEDGE_VERIFIER_MAX_CANDIDATES"},
		{"candidates too many", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_MAX_CANDIDATES", "9") }, "KNOWLEDGE_VERIFIER_MAX_CANDIDATES"},
		{"output tokens too few", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS", "15") }, "KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS"},
		{"output tokens too many", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS", "257") }, "KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS"},
		{"retry base zero", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_RETRY_BASE", "0s") }, "KNOWLEDGE_VERIFIER_RETRY_BASE"},
		{"retry base too large", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_RETRY_BASE", "3s") }, "KNOWLEDGE_VERIFIER_RETRY_BASE"},
		{"invalid api base while disabled", func(t *testing.T) { t.Setenv("KNOWLEDGE_VERIFIER_API_BASE", "ftp://verifier.example.test") }, "KNOWLEDGE_VERIFIER_API_BASE"},
		{"enabled production", func(t *testing.T) {
			clearVerifierEnv(t)
			t.Setenv("APP_ENV", "production")
			t.Setenv("AUTH_MODE", "jwt")
			t.Setenv("AUTH_JWT_ISSUER", "https://app.example.test")
			t.Setenv("AUTH_JWT_AUDIENCE", "alulum-go-api")
			t.Setenv("AUTH_JWT_JWKS_URL", "https://app.example.test/api/auth/jwks")
			t.Setenv("KNOWLEDGE_VERIFIER_ENABLED", "true")
			t.Setenv("KNOWLEDGE_VERIFIER_MODEL", "deepseek-chat")
			t.Setenv("KNOWLEDGE_VERIFIER_API_BASE", "https://verifier.example.test/v1")
			t.Setenv("KNOWLEDGE_VERIFIER_API_KEY", "super-secret-verifier-key")
		}, "not approved for production"},
		{"enabled missing model", func(t *testing.T) {
			validEnabled(t)
			t.Setenv("KNOWLEDGE_VERIFIER_MODEL", "")
		}, "KNOWLEDGE_VERIFIER_MODEL"},
		{"enabled missing api base", func(t *testing.T) {
			validEnabled(t)
			t.Setenv("KNOWLEDGE_VERIFIER_API_BASE", "")
		}, "KNOWLEDGE_VERIFIER_API_BASE"},
		{"enabled missing api key", func(t *testing.T) {
			validEnabled(t)
			t.Setenv("KNOWLEDGE_VERIFIER_API_KEY", "")
		}, "KNOWLEDGE_VERIFIER_API_KEY"},
		{"enabled does not reuse unrelated credentials", func(t *testing.T) {
			validEnabled(t)
			t.Setenv("KNOWLEDGE_VERIFIER_MODEL", "")
			t.Setenv("KNOWLEDGE_VERIFIER_API_KEY", "")
			t.Setenv("KNOWLEDGE_VERIFIER_API_BASE", "")
			t.Setenv("AGENT_LLM_MODEL", "deepseek-chat")
			t.Setenv("AGENT_LLM_API_BASE", "https://verifier.example.test/v1")
			t.Setenv("AGENT_LLM_API_KEY", "unrelated-key")
			t.Setenv("VOYAGE_API_KEY", "voyage-key")
		}, "KNOWLEDGE_VERIFIER_MODEL"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			clearVerifierEnv(t)
			test.setup(t)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
			if err != nil && strings.Contains(err.Error(), "super-secret-verifier-key") {
				t.Fatalf("configuration error leaked a secret: %v", err)
			}
		})
	}
}

func TestEmbeddingEvalConfigReadsRRFWeights(t *testing.T) {
	clearVerifierEnv(t)
	t.Setenv("APP_ENV", "test")
	t.Setenv("KNOWLEDGE_RRF_FTS_WEIGHT", "0.4")
	t.Setenv("KNOWLEDGE_RRF_VECTOR_WEIGHT", "1.6")
	cfg, err := LoadEmbeddingEval()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RRFFTSWeight != 0.4 || cfg.RRFVectorWeight != 1.6 {
		t.Fatalf("eval RRF weights = %v/%v", cfg.RRFFTSWeight, cfg.RRFVectorWeight)
	}
	t.Setenv("KNOWLEDGE_RRF_VECTOR_WEIGHT", "-1")
	if _, err := LoadEmbeddingEval(); err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_RRF_VECTOR_WEIGHT") {
		t.Fatalf("expected invalid eval RRF weight error, got %v", err)
	}
}
