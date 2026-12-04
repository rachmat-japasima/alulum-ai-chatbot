package agent_gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestControlStatusAndCancelUseServiceContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-secret" || r.Header.Get("X-Request-ID") != testRequestID {
			http.Error(w, "bad headers", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/v1/runs/"+testRequestID:
			_, _ = fmt.Fprintf(w, `{"control_version":"1","request_id":%q,"run_id":"runtime-1","session_id":"conversation-1","status":"running","cancel_requested":false,"updated_at":"2026-12-03T00:00:00Z"}`, testRequestID)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/v1/runs/"+testRequestID+"/cancel":
			if r.Header.Get("Idempotency-Key") != testRequestID {
				http.Error(w, "missing idempotency key", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprintf(w, `{"control_version":"1","request_id":%q,"run_id":"runtime-1","session_id":"conversation-1","status":"cancelling","cancel_requested":true,"updated_at":"2026-12-03T00:00:01Z"}`, testRequestID)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "service-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	status, err := client.Status(context.Background(), testRequestID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != ControlRunning || status.RunID != "runtime-1" || status.SessionID != "conversation-1" || status.TerminalResult != nil {
		t.Fatalf("unexpected active status: %+v", status)
	}
	cancel, err := client.Cancel(context.Background(), testRequestID)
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
	_, err := client.Status(context.Background(), testRequestID)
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
	_, err := client.Status(context.Background(), testRequestID)
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("expected identity mismatch to fail closed, got %v", err)
	}
}

func TestControlRejectsTerminalSnapshotWithoutResult(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"control_version":"1","request_id":%q,"run_id":"runtime-1","session_id":"conversation-1","status":"completed","cancel_requested":false,"updated_at":"2026-12-03T00:00:00Z"}`, testRequestID)
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	_, err := client.Status(context.Background(), testRequestID)
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("expected invalid control event, got %v", err)
	}
}

func TestControlRejectsOversizedTerminalContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"control_version":"1","request_id":%q,"run_id":"runtime-1","session_id":"conversation-1","status":"completed","cancel_requested":false,"updated_at":"2026-12-03T00:00:00Z","terminal_result":{"content":%q,"evidence":[],"usage":null,"error_code":null}}`, testRequestID, strings.Repeat("x", 200001))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	_, err := client.Status(context.Background(), testRequestID)
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("expected oversized content to fail closed, got %v", err)
	}
}

func TestControlRejectsInvalidRunUUIDBeforeHTTP(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	invalid := []string{
		"req-non-uuid-e2", "123", "", " ",
		"11111111-1111-4111-8111-11111111111",
		"11111111-1111-4111-8111-1111111111111",
		"11111111_1111-4111-8111-111111111111",
		"gggggggg-gggg-gggg-gggg-gggggggggggg",
		"11111111-1111-4111-8111-11111111111A",
		"{11111111-1111-4111-8111-111111111111}",
		"urn:uuid:11111111-1111-4111-8111-111111111111",
	}
	for _, requestID := range invalid {
		if _, err := client.Status(context.Background(), requestID); !errors.Is(err, ErrInvalidRequestID) {
			t.Fatalf("status accepted invalid request ID %q: %v", requestID, err)
		}
		if _, err := client.Cancel(context.Background(), requestID); !errors.Is(err, ErrInvalidRequestID) {
			t.Fatalf("cancel accepted invalid request ID %q: %v", requestID, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid request IDs reached HTTP: calls=%d", calls.Load())
	}
	if err := validateRunRequestID(uuid.NewString()); err != nil {
		t.Fatalf("generated UUID was rejected: %v", err)
	}
}
