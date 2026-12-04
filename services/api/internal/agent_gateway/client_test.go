package agent_gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientStreamsNormalizedEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-secret" || r.Header.Get("Idempotency-Key") != testRequestID {
			http.Error(w, "bad headers", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"contract_version\":\"1.1\",\"run_id\":\"run-1\",\"event_type\":\"run.completed\",\"status\":\"completed\",\"timestamp\":\"2026-12-03T00:00:00Z\"}\n\n"))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "service-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	request := ExecutionRequest{
		ContractVersion: ContractVersion,
		RequestID:       testRequestID,
		TraceID:         "trace-1",
		ConversationID:  "00000000-0000-0000-0000-000000000001",
		Channel:         "web",
		UserMessage:     "Berapa biaya pendaftaran?",
		Locale:          "id-ID",
		ValidatedScope:  ValidatedScope{Type: "all_units"},
		AllowedTools:    []string{"search_knowledge"},
		ResponseMode:    "stream",
		TimeoutMS:       60000,
	}
	var events []Event
	if err := client.Stream(context.Background(), request, func(event Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != "run.completed" {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestClientRejectsMalformedEvent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"event_type\":\"message.delta\"}\n\n"))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "token", time.Second)
	request := ExecutionRequest{ContractVersion: ContractVersion, RequestID: testRequestID, TraceID: "t", ConversationID: "00000000-0000-0000-0000-000000000001", Channel: "web", UserMessage: "m", Locale: "id-ID", ValidatedScope: ValidatedScope{Type: "system"}, ResponseMode: "stream", TimeoutMS: 60000}
	err := client.Stream(context.Background(), request, func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "invalid agent runtime event") {
		t.Fatalf("expected invalid event error, got %v", err)
	}
}

func TestClientRejectsInvalidRequestIDBeforeHTTP(t *testing.T) {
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
	request := validExecutionRequest()
	request.RequestID = "req-non-uuid-e2"
	err = client.Stream(context.Background(), request, func(Event) error { return nil })
	if !errors.Is(err, ErrInvalidRequestID) {
		t.Fatalf("expected local UUID rejection, got %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid request ID reached HTTP: calls=%d", calls.Load())
	}
}

func TestClientAcceptsLargeEscapedDeltaWithinResponseLimit(t *testing.T) {
	content := strings.Repeat("\x01", 180_000)
	now := time.Now().UTC()
	delta, err := json.Marshal(Event{
		ContractVersion: ContractVersion,
		RunID:           "run-1",
		EventType:       "message.delta",
		Status:          "streaming",
		ContentDelta:    content,
		Timestamp:       now,
	})
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := json.Marshal(Event{
		ContractVersion: ContractVersion,
		RunID:           "run-1",
		EventType:       "run.completed",
		Status:          "completed",
		Timestamp:       now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(delta) <= 1024*1024 {
		t.Fatalf("test event must exceed the old 1 MiB line limit, got %d bytes", len(delta))
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(delta) + "\n\ndata: " + string(terminal) + "\n\n"))
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	request := ExecutionRequest{
		ContractVersion: ContractVersion,
		RequestID:       testRequestID,
		TraceID:         "trace-1",
		ConversationID:  "00000000-0000-0000-0000-000000000001",
		Channel:         "web",
		UserMessage:     "large delta",
		Locale:          "id-ID",
		ValidatedScope:  ValidatedScope{Type: "all_units"},
		ResponseMode:    "stream",
		TimeoutMS:       60_000,
	}
	var received []Event
	if err := client.Stream(context.Background(), request, func(event Event) error {
		received = append(received, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(received) != 2 || received[0].ContentDelta != content || received[1].EventType != "run.completed" {
		t.Fatalf("unexpected events: messages=%d terminal=%q", len(received), received[len(received)-1].EventType)
	}
}

func TestClientRejectsOversizedSSELine(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + strings.Repeat("a", maxSSELineBytes) + "\n\n"))
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "token", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	request := ExecutionRequest{
		ContractVersion: ContractVersion,
		RequestID:       testRequestID,
		TraceID:         "trace-1",
		ConversationID:  "00000000-0000-0000-0000-000000000001",
		Channel:         "web",
		UserMessage:     "oversized delta",
		Locale:          "id-ID",
		ValidatedScope:  ValidatedScope{Type: "all_units"},
		ResponseMode:    "stream",
		TimeoutMS:       60_000,
	}
	err = client.Stream(context.Background(), request, func(Event) error { return nil })
	if !errors.Is(err, ErrRuntimeUnavailable) || !strings.Contains(err.Error(), "SSE line exceeds") {
		t.Fatalf("expected oversized SSE line failure, got %v", err)
	}
}

func TestFrontendTranslatorDoesNotLeakArbitraryFields(t *testing.T) {
	translator := NewFrontendTranslator("run")
	events := translator.Translate(Event{EventType: "run.failed", Status: "internal chain of thought"})
	if len(events) != 1 || events[0].ErrorText != "The assistant could not complete this request." {
		t.Fatalf("unexpected translated event: %+v", events)
	}
}

func TestFrontendTranslatorUsesFixedSafeStatus(t *testing.T) {
	translator := NewFrontendTranslator("run")
	events := translator.Translate(Event{EventType: "agent.status", Status: "private reasoning", ToolName: "internal_tool"})
	if len(events) != 1 || !events[0].Transient || strings.Contains(string(events[0].Data), "private") || strings.Contains(string(events[0].Data), "internal_tool") {
		t.Fatalf("status event exposed runtime detail: %+v", events)
	}
}

func TestFrontendTranslatorEmitsEvidence(t *testing.T) {
	translator := NewFrontendTranslator("run")
	events := translator.Translate(Event{
		EventType: "message.completed",
		Evidence:  []Evidence{{SourceID: "source-1", DocumentTitle: "Admissions", Reference: "page 2"}},
	})
	if len(events) == 0 || events[0].Type != "data-sources" || !strings.Contains(string(events[0].Data), "Admissions") {
		t.Fatalf("evidence was not translated: %+v", events)
	}
}

func TestFrontendTranslatorClosesPartialTextOnFailure(t *testing.T) {
	translator := NewFrontendTranslator("run")
	_ = translator.Translate(Event{EventType: "message.delta", Status: "streaming", ContentDelta: "partial"})
	events := translator.Translate(Event{EventType: "run.failed", Status: "failed", ErrorCode: "PROVIDER_ERROR"})
	if len(events) != 2 || events[0].Type != "text-end" || events[1].Type != "error" {
		t.Fatalf("partial text was not closed before error: %+v", events)
	}
}
