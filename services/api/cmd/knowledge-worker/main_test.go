package main

import (
	"context"
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func setKnowledgeHealthcheckEnv(t *testing.T, databaseURL, storageRoot string) {
	t.Helper()
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("KNOWLEDGE_STORAGE_DRIVER", "fs")
	t.Setenv("KNOWLEDGE_STORAGE_LOCAL_ROOT", storageRoot)
	t.Setenv("KNOWLEDGE_R2_ENDPOINT", "")
	t.Setenv("KNOWLEDGE_R2_BUCKET", "")
	t.Setenv("KNOWLEDGE_R2_PREFIX", "")
	t.Setenv("KNOWLEDGE_R2_REGION", "")
	t.Setenv("KNOWLEDGE_R2_ACCESS_KEY_ID", "")
	t.Setenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY", "")
	t.Setenv("KNOWLEDGE_WORKER_OWNER", "")
}

func TestHealthcheckSafeFailures(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("missing database configuration", func(t *testing.T) {
		setKnowledgeHealthcheckEnv(t, "", root)
		if err := healthcheck(); err == nil || err.Error() != "configuration" {
			t.Fatalf("expected safe configuration failure, got %v", err)
		}
	})

	t.Run("invalid worker configuration", func(t *testing.T) {
		setKnowledgeHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable", root)
		t.Setenv("KNOWLEDGE_WORKER_BATCH", "0")
		if err := healthcheck(); err == nil || err.Error() != "configuration" {
			t.Fatalf("expected safe configuration failure, got %v", err)
		}
	})

	t.Run("storage unavailable", func(t *testing.T) {
		setKnowledgeHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable", filepath.Join(blocker, "child"))
		if err := healthcheck(); err == nil || err.Error() != "storage_unavailable" {
			t.Fatalf("expected safe storage failure, got %v", err)
		}
	})

	t.Run("unreachable database", func(t *testing.T) {
		setKnowledgeHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1", root)
		if err := healthcheck(); err == nil || err.Error() != "database_unavailable" {
			t.Fatalf("expected safe database failure, got %v", err)
		}
	})
}

func TestHealthcheckR2UnavailableIsSafe(t *testing.T) {
	// Point at a closed loopback port so the check fails without network access.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("KNOWLEDGE_STORAGE_DRIVER", "r2")
	t.Setenv("KNOWLEDGE_R2_ENDPOINT", "http://"+addr)
	t.Setenv("KNOWLEDGE_R2_BUCKET", "alulum-knowledge")
	t.Setenv("KNOWLEDGE_R2_PREFIX", "prod/knowledge")
	t.Setenv("KNOWLEDGE_R2_REGION", "auto")
	t.Setenv("KNOWLEDGE_R2_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY", "secret-access-value")
	t.Setenv("KNOWLEDGE_WORKER_OWNER", "")
	err = healthcheck()
	if err == nil || err.Error() != "storage_unavailable" {
		t.Fatalf("expected safe storage failure, got %v", err)
	}
}

func TestHealthcheckDatabaseSelectOne(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	setKnowledgeHealthcheckEnv(t, databaseURL, t.TempDir())
	if err := healthcheck(); err != nil {
		t.Fatalf("healthcheck failed against reachable database: %v", err)
	}
}

func TestWorkerOptionsAndIntakePolicyFromConfig(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("KNOWLEDGE_STORAGE_LOCAL_ROOT", "/tmp/knowledge-worker-main-test")
	t.Setenv("KNOWLEDGE_WORKER_OWNER", "")
	t.Setenv("KNOWLEDGE_WORKER_INTERVAL", "3s")
	t.Setenv("KNOWLEDGE_MAX_FILE_BYTES", "1234")
	t.Setenv("KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES", "2345")
	t.Setenv("KNOWLEDGE_MAX_UPLOAD_ATTEMPTS", "2")
	t.Setenv("KNOWLEDGE_BODY_READ_TIMEOUT", "30s")
	t.Setenv("KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL", "45s")

	cfg, err := config.LoadKnowledgeWorker()
	if err != nil {
		t.Fatal(err)
	}
	options := workerOptions(cfg)
	if options.Owner == "" || options.Batch != knowledge.DefaultWorkerBatch ||
		options.Interval != 3*time.Second || options.Lease != knowledge.DefaultWorkerLease ||
		options.ShutdownTimeout != knowledge.DefaultWorkerShutdownTimeout {
		t.Fatalf("unexpected worker options: %+v", options)
	}
	if options.Owner != knowledge.DefaultWorkerOwner() {
		t.Fatalf("expected default owner fallback, got %q", options.Owner)
	}
	policy := intakePolicy(cfg)
	if policy.MaxFileBytes != 1234 || policy.MaxMultipartRequestBytes != 2345 ||
		policy.MaxUploadAttempts != 2 || policy.BodyReadTimeout != 30*time.Second ||
		policy.IdempotencyInProgressTTL != 45*time.Second {
		t.Fatalf("unexpected intake policy: %+v", policy)
	}
}

func TestHealthcheckNeverStartsMetricsServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	setKnowledgeHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1", t.TempDir())
	t.Setenv("METRICS_ADDR", listener.Addr().String())
	if err := healthcheck(); err == nil || err.Error() != "database_unavailable" {
		t.Fatalf("healthcheck used METRICS_ADDR or failed unsafely: %v", err)
	}
}

func closedWorkerTestAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	return addr
}

func TestRunFailsClosedWhenR2UnavailableAndCleansUp(t *testing.T) {
	sqlDB, err := sql.Open("postgres", "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	originalOpenDatabase := openWorkerDatabase
	t.Cleanup(func() { openWorkerDatabase = originalOpenDatabase })
	openWorkerDatabase = func(context.Context, string) (*database.Client, error) {
		return &database.Client{SQL: sqlDB}, nil
	}

	setKnowledgeHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable", t.TempDir())
	t.Setenv("KNOWLEDGE_STORAGE_DRIVER", "r2")
	t.Setenv("KNOWLEDGE_R2_ENDPOINT", "http://"+closedWorkerTestAddr(t))
	t.Setenv("KNOWLEDGE_R2_BUCKET", "alulum-knowledge")
	t.Setenv("KNOWLEDGE_R2_PREFIX", "prod/knowledge")
	t.Setenv("KNOWLEDGE_R2_REGION", "auto")
	t.Setenv("KNOWLEDGE_R2_ACCESS_KEY_ID", "access-key-id")
	t.Setenv("KNOWLEDGE_R2_SECRET_ACCESS_KEY", "secret-access-value")
	metricsAddr := closedWorkerTestAddr(t)
	t.Setenv("METRICS_ADDR", metricsAddr)

	err = run()
	if err == nil || err.Error() != "knowledge_storage_open_failed" {
		t.Fatalf("expected fail-closed worker startup, got %v", err)
	}
	for _, secret := range []string{"alulum-knowledge", "access-key-id", "secret-access-value", "prod/knowledge"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("worker startup error leaked %q: %v", secret, err)
		}
	}
	if pingErr := sqlDB.Ping(); pingErr == nil || !strings.Contains(pingErr.Error(), "closed") {
		t.Fatalf("worker database client was not closed: %v", pingErr)
	}
	conn, dialErr := net.DialTimeout("tcp", metricsAddr, 100*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		t.Fatal("worker metrics listener stayed open after failed startup")
	}
}
