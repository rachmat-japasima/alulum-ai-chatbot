package agent_gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestControlStatusAndCancelUseServiceContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-secret" || r.Header.Get("X-Request-ID") != "request-1" {
			http.Error(w, "bad headers", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/v1/runs/request-1":
			_, _ = fmt.Fprint(w, `{"control_version":"1","request_id":"request-1","run_id":"runtime-1","session_id":"conversation-1","status":"running","cancel_requested":false,"updated_at":"2026-12-03T00:00:00Z"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/v1/runs/request-1/cancel":
			if r.Header.Get("Idempotency-Key") != "request-1" {
				http.Error(w, "missing idempotency key", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprint(w, `{"control_version":"1","request_id":"request-1","run_id":"runtime-1","session_id":"conversation-1","status":"cancelling","cancel_requested":true,"updated_at":"2026-12-03T00:00:01Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "service-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	status, err := client.Status(context.Background(), "request-1")
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != ControlRunning || status.RunID != "runtime-1" || status.SessionID != "conversation-1" || status.TerminalResult != nil {
		t.Fatalf("unexpected active status: %+v", status)
	}
	cancel, err := client.Cancel(context.Background(), "request-1")
	if err != nil {
		t.Fatal(err)
	}
	if cancel.Status != ControlCancelling || !cancel.CancelRequested {
		t.Fatalf("unexpected cancel status: %+v", cancel)
	}
}

func TestControlStatusPreservesNotFoundForABANDONEDTombstoneDecision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, `{"error":{"code":"RUN_NOT_FOUND","message":"The execution could not be resolved.","request_id":%q}}`, r.Header.Get("X-Request-ID"))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	_, err := client.Status(context.Background(), "request-1")
	var controlErr *ControlError
	if !errors.As(err, &controlErr) || controlErr.StatusCode != http.StatusNotFound || controlErr.Code != "RUN_NOT_FOUND" {
		t.Fatalf("expected typed RUN_NOT_FOUND, got %#v", err)
	}
}

func TestControlRejectsMismatchedErrorIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"error":{"code":"RUN_NOT_FOUND","message":"missing","request_id":"different"}}`)
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	_, err := client.Status(context.Background(), "request-1")
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("expected identity mismatch to fail closed, got %v", err)
	}
}

func TestControlRejectsTerminalSnapshotWithoutResult(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"control_version":"1","request_id":"request-1","run_id":"runtime-1","session_id":"conversation-1","status":"completed","cancel_requested":false,"updated_at":"2026-12-03T00:00:00Z"}`)
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	_, err := client.Status(context.Background(), "request-1")
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("expected invalid control event, got %v", err)
	}
}

func TestControlRejectsOversizedTerminalContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"control_version":"1","request_id":"request-1","run_id":"runtime-1","session_id":"conversation-1","status":"completed","cancel_requested":false,"updated_at":"2026-12-03T00:00:00Z","terminal_result":{"content":%q,"evidence":[],"usage":null,"error_code":null}}`, strings.Repeat("x", 200001))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	_, err := client.Status(context.Background(), "request-1")
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("expected oversized content to fail closed, got %v", err)
	}
}
