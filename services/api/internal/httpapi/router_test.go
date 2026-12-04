package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type healthyPing struct{}

func (healthyPing) Ping(context.Context) error { return nil }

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
		Logger: logger, Environment: "test", Database: healthyPing{}, Redis: healthyPing{},
		Draining: func() bool { return true },
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"status":"draining"`) {
		t.Fatalf("unexpected draining readiness response: %d %s", recorder.Code, recorder.Body.String())
	}
}
