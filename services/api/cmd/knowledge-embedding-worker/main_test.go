package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
)

func setHealthcheckEnv(t *testing.T, databaseURL, providerURL string) {
	t.Helper()
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("VOYAGE_API_KEY", "local-test-key")
	t.Setenv("NEURALWATT_API_KEY", "local-test-key")
	t.Setenv("VOYAGE_API_BASE_URL", providerURL)
	t.Setenv("NEURALWATT_API_BASE_URL", providerURL)
	t.Setenv("KNOWLEDGE_EMBEDDING_WORKER_OWNER", "local-core-embedding-worker")
}

func TestHealthcheckFailsClosedWithoutProviderCalls(t *testing.T) {
	var contacted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contacted.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	t.Run("missing database configuration", func(t *testing.T) {
		setHealthcheckEnv(t, "", server.URL)
		if err := healthcheck(); err == nil || err.Error() != "configuration" {
			t.Fatalf("expected safe configuration failure, got %v", err)
		}
		if contacted.Load() != 0 {
			t.Fatal("healthcheck contacted embedding provider on invalid configuration")
		}
	})

	t.Run("invalid worker configuration", func(t *testing.T) {
		setHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable", server.URL)
		t.Setenv("KNOWLEDGE_EMBEDDING_BATCH", "0")
		if err := healthcheck(); err == nil || err.Error() != "configuration" {
			t.Fatalf("expected safe configuration failure, got %v", err)
		}
		if contacted.Load() != 0 {
			t.Fatal("healthcheck contacted embedding provider on invalid configuration")
		}
	})

	t.Run("unreachable database", func(t *testing.T) {
		setHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1", server.URL)
		if err := healthcheck(); err == nil || err.Error() != "database_unavailable" {
			t.Fatalf("expected safe database failure, got %v", err)
		}
		if contacted.Load() != 0 {
			t.Fatal("healthcheck contacted embedding provider while checking database")
		}
	})
}

func TestHealthcheckDatabaseSelectOne(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	var contacted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contacted.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	setHealthcheckEnv(t, databaseURL, server.URL)
	if err := healthcheck(); err != nil {
		t.Fatalf("healthcheck failed against reachable database: %v", err)
	}
	if contacted.Load() != 0 {
		t.Fatal("healthcheck contacted embedding provider")
	}
}

func TestWorkerOptionsUseEmbeddingFlag(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable")
	t.Setenv("KNOWLEDGE_EMBEDDING_ENABLED", "false")
	cfg, err := config.LoadKnowledgeEmbeddingWorker()
	if err != nil {
		t.Fatal(err)
	}
	if options := workerOptions(cfg); options.Enabled || options.Owner == "" {
		t.Fatalf("disabled flag produced enabled or ownerless worker options: %+v", options)
	}
	t.Setenv("KNOWLEDGE_EMBEDDING_ENABLED", "true")
	t.Setenv("KNOWLEDGE_EMBEDDING_WORKER_OWNER", "owner")
	cfg, err = config.LoadKnowledgeEmbeddingWorker()
	if err != nil {
		t.Fatal(err)
	}
	if options := workerOptions(cfg); !options.Enabled || options.Owner != "owner" {
		t.Fatalf("enabled flag produced wrong worker options: %+v", options)
	}
}

func TestHealthcheckNeverStartsMetricsServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	setHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1", "http://127.0.0.1:1")
	t.Setenv("METRICS_ADDR", listener.Addr().String())
	if err := healthcheck(); err == nil || err.Error() != "database_unavailable" {
		t.Fatalf("healthcheck used METRICS_ADDR or failed unsafely: %v", err)
	}
}
