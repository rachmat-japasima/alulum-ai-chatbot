package config

import (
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
