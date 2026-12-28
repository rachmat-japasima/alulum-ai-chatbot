package config

import (
	"strings"
	"testing"
)

func setR2ConfigBase(t *testing.T) {
	t.Helper()
	clearWorkerRelatedEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:pass@db.internal:5432/alulum")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("AUTH_MODE", "jwt")
	t.Setenv("AUTH_JWT_ISSUER", "https://issuer.example.test")
	t.Setenv("AUTH_JWT_AUDIENCE", "alulum")
	t.Setenv("AUTH_JWT_JWKS_URL", "https://issuer.example.test/jwks")
	t.Setenv("KNOWLEDGE_STORAGE_DRIVER", "r2")
	t.Setenv("KNOWLEDGE_R2_ENDPOINT", "https://acct.r2.cloudflarestorage.com")
	t.Setenv("KNOWLEDGE_R2_BUCKET", "alulum-knowledge")
	t.Setenv("KNOWLEDGE_R2_PREFIX", "prod/knowledge")
	t.Setenv("KNOWLEDGE_R2_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY", "super-secret-value")
}

func TestR2ConfigAcceptedForAPIAndWorker(t *testing.T) {
	setR2ConfigBase(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("R2 API config rejected: %v", err)
	}
	if cfg.KnowledgeStorageDriver != "r2" || cfg.KnowledgeR2Region != "auto" ||
		cfg.KnowledgeR2Prefix != "prod/knowledge" || cfg.KnowledgeR2Bucket != "alulum-knowledge" {
		t.Fatalf("unexpected R2 API config: %+v", cfg)
	}
	workerCfg, err := LoadKnowledgeWorker()
	if err != nil {
		t.Fatalf("R2 worker config rejected: %v", err)
	}
	if workerCfg.StorageDriver != "r2" || workerCfg.R2Region != "auto" ||
		workerCfg.R2Prefix != "prod/knowledge" || workerCfg.R2Bucket != "alulum-knowledge" {
		t.Fatalf("unexpected R2 worker config: %+v", workerCfg)
	}
}

func TestR2ConfigValidationAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   string
		value string
	}{
		{"missing endpoint", "KNOWLEDGE_R2_ENDPOINT", ""},
		{"insecure endpoint", "KNOWLEDGE_R2_ENDPOINT", "http://r2.example.test"},
		{"endpoint path", "KNOWLEDGE_R2_ENDPOINT", "https://r2.example.test/path"},
		{"missing bucket", "KNOWLEDGE_R2_BUCKET", ""},
		{"invalid bucket", "KNOWLEDGE_R2_BUCKET", "ALULUM_BUCKET"},
		{"traversal prefix", "KNOWLEDGE_R2_PREFIX", "../knowledge"},
		{"absolute prefix", "KNOWLEDGE_R2_PREFIX", "/knowledge"},
		{"invalid region", "KNOWLEDGE_R2_REGION", "auto/invalid"},
		{"missing access key", "KNOWLEDGE_R2_ACCESS_KEY_ID", ""},
		{"missing secret", "KNOWLEDGE_R2_SECRET_ACCESS_KEY", ""},
		{"newline secret", "KNOWLEDGE_R2_SECRET_ACCESS_KEY", "line1\nline2"},
	} {
		t.Run("API/"+tc.name, func(t *testing.T) {
			setR2ConfigBase(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil {
				t.Fatal("invalid R2 API config accepted")
			}
			assertNoR2Secrets(t, err.Error())
		})
		t.Run("worker/"+tc.name, func(t *testing.T) {
			setR2ConfigBase(t)
			t.Setenv(tc.key, tc.value)
			_, err := LoadKnowledgeWorker()
			if err == nil {
				t.Fatal("invalid R2 worker config accepted")
			}
			assertNoR2Secrets(t, err.Error())
		})
	}
}

func assertNoR2Secrets(t *testing.T, message string) {
	t.Helper()
	for _, secret := range []string{"super-secret-value", "access-key-id", "acct.r2.cloudflarestorage.com", "alulum-knowledge"} {
		if strings.Contains(message, secret) {
			t.Fatalf("configuration error %q leaked %q", message, secret)
		}
	}
}
