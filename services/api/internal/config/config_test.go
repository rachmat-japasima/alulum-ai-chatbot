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
		"AGENT_RUNTIME_URL", "AGENT_RUNTIME_SERVICE_TOKEN", "AGENT_RUNTIME_TIMEOUT",
	} {
		t.Setenv(key, "")
	}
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
		cfg.WorkerMaxAttempts != 5 || cfg.AgentRuntimeTimeout != 60*time.Second {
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
		cfg.WorkerMaxAttempts != 7 || cfg.AgentRuntimeTimeout != 90*time.Second {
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
		{"WAHA_HTTP_TIMEOUT", "-1s", "must be a positive duration"},
		{"AGENT_RUNTIME_TIMEOUT", "301s", "AGENT_RUNTIME_TIMEOUT"},
		{"LOG_LEVEL", "verbose", "LOG_LEVEL"},
	}
	for _, test := range invalid {
		t.Run(test.key+"="+test.value, func(t *testing.T) {
			baseWorkerEnv(t)
			if test.key == "DATABASE_URL" {
				t.Setenv(test.key, test.value)
			} else {
				t.Setenv("AGENT_RUNTIME_URL", "")
				t.Setenv(test.key, test.value)
			}
			_, err := LoadWorker()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}
