package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
