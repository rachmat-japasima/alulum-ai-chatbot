package agent_gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientStreamsNormalizedEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-secret" || r.Header.Get("Idempotency-Key") != "request-1" {
			http.Error(w, "bad headers", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"contract_version\":\"1.0\",\"run_id\":\"run-1\",\"event_type\":\"run.completed\",\"status\":\"completed\",\"timestamp\":\"2026-12-03T00:00:00Z\"}\n\n"))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "service-secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	request := ExecutionRequest{
		ContractVersion: ContractVersion,
		RequestID:       "request-1",
		TraceID:         "trace-1",
		ConversationID:  "conversation-1",
		Channel:         "web",
		UserMessage:     "Berapa biaya pendaftaran?",
		Locale:          "id-ID",
		ValidatedScope:  ValidatedScope{Type: "all_units"},
		AllowedTools:    []string{"search_knowledge"},
		ResponseMode:    "stream",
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
	request := ExecutionRequest{ContractVersion: ContractVersion, RequestID: "r", TraceID: "t", ConversationID: "c", UserMessage: "m", ValidatedScope: ValidatedScope{Type: "system"}, ResponseMode: "stream"}
	err := client.Stream(context.Background(), request, func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "invalid agent runtime event") {
		t.Fatalf("expected invalid event error, got %v", err)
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
