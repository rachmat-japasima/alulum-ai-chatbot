package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type pingCheckerFunc func(context.Context) error

func (f pingCheckerFunc) Ping(ctx context.Context) error { return f(ctx) }

type schemaCheckerFunc func(context.Context) error

func (f schemaCheckerFunc) Check(ctx context.Context) error { return f(ctx) }

func TestHealthAndAuthenticationEnvelopes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(Dependencies{Logger: logger, Environment: "test"})

	live := httptest.NewRecorder()
	router.ServeHTTP(live, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if live.Code != http.StatusOK {
		t.Fatalf("liveness status = %d", live.Code)
	}

	ready := httptest.NewRecorder()
	router.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable readiness status = %d", ready.Code)
	}

	protected := httptest.NewRecorder()
	router.ServeHTTP(protected, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	if protected.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured authentication status = %d", protected.Code)
	}
	var response struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.NewDecoder(protected.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Error.Code != "AUTH_UNAVAILABLE" || response.Error.RequestID == "" {
		t.Fatalf("unexpected error envelope: %+v", response)
	}
}

func TestReadinessReportsDrainingBeforeProcessStop(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(Dependencies{
		Logger: logger, Environment: "test",
		Database: pingCheckerFunc(func(context.Context) error { return nil }),
		Schema:   schemaCheckerFunc(func(context.Context) error { return nil }),
		Redis:    pingCheckerFunc(func(context.Context) error { return nil }),
		Draining: func() bool { return true },
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"status":"draining"`) {
		t.Fatalf("unexpected draining readiness response: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestSchemaFailureKeepsLivenessAndCanRecoverReadiness(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ready := false
	router := NewRouter(Dependencies{
		Logger:      logger,
		Environment: "test",
		Database: pingCheckerFunc(func(context.Context) error {
			return nil
		}),
		Schema: schemaCheckerFunc(func(context.Context) error {
			if !ready {
				return errors.New("schema mismatch")
			}
			return nil
		}),
		Redis: pingCheckerFunc(func(context.Context) error {
			return nil
		}),
	})

	assertStatus := func(path string, want int) {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != want {
			t.Fatalf("%s status = %d, want %d", path, recorder.Code, want)
		}
	}
	assertStatus("/health/live", http.StatusOK)
	assertStatus("/health/ready", http.StatusServiceUnavailable)

	ready = true
	assertStatus("/health/live", http.StatusOK)
	assertStatus("/health/ready", http.StatusOK)
}
