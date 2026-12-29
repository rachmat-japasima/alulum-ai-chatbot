package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
)

func setHealthcheckEnv(t *testing.T, databaseURL, wahaURL, runtimeURL string) {
	t.Helper()
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("WAHA_SESSION", "default")
	t.Setenv("WAHA_BASE_URL", wahaURL)
	t.Setenv("WAHA_API_KEY", "waha-api-key")
	t.Setenv("WAHA_HTTP_TIMEOUT", "2s")
	t.Setenv("WAHA_WEBHOOK_SECRET", "must-not-matter")
	t.Setenv("AGENT_RUNTIME_URL", runtimeURL)
	t.Setenv("AGENT_RUNTIME_SERVICE_TOKEN", "runtime-token")
	t.Setenv("AGENT_RUNTIME_TIMEOUT", "5s")
	t.Setenv("WHATSAPP_WORKER_OWNER", "test-worker")
	t.Setenv("WHATSAPP_STATUS_INTERVAL", "")
}

func TestHealthcheckFailsClosedWithoutContacts(t *testing.T) {
	var contacted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contacted.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	t.Run("missing database configuration", func(t *testing.T) {
		setHealthcheckEnv(t, "", server.URL, server.URL)
		if err := healthcheck(); err == nil {
			t.Fatal("expected configuration failure")
		}
		if contacted.Load() != 0 {
			t.Fatal("healthcheck contacted WAHA or ADK on invalid configuration")
		}
	})

	t.Run("invalid worker configuration", func(t *testing.T) {
		setHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable", server.URL, server.URL)
		t.Setenv("WHATSAPP_WORKER_BATCH", "0")
		if err := healthcheck(); err == nil {
			t.Fatal("expected invalid configuration failure")
		}
		if contacted.Load() != 0 {
			t.Fatal("healthcheck contacted WAHA or ADK on invalid configuration")
		}
	})

	t.Run("unreachable database", func(t *testing.T) {
		setHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1", server.URL, server.URL)
		if err := healthcheck(); err == nil {
			t.Fatal("expected database failure")
		}
		if contacted.Load() != 0 {
			t.Fatal("healthcheck contacted WAHA or ADK while checking database")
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
	setHealthcheckEnv(t, databaseURL, server.URL, server.URL)
	if err := healthcheck(); err != nil {
		t.Fatalf("healthcheck failed against reachable database: %v", err)
	}
	if contacted.Load() != 0 {
		t.Fatal("healthcheck contacted WAHA or ADK")
	}
}

func TestHealthcheckNeverStartsMetricsServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	setHealthcheckEnv(t, "postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1", "http://127.0.0.1:1", "http://127.0.0.1:1")
	t.Setenv("METRICS_ADDR", listener.Addr().String())
	if err := healthcheck(); err == nil || err.Error() != "database_unavailable" {
		t.Fatalf("healthcheck used METRICS_ADDR or failed unsafely: %v", err)
	}
}
