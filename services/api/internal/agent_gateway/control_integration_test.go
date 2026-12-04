package agent_gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestControlClientAgainstDeterministicRuntime(t *testing.T) {
	baseURL := os.Getenv("TEST_AGENT_RUNTIME_URL")
	token := os.Getenv("TEST_AGENT_RUNTIME_TOKEN")
	if baseURL == "" || token == "" {
		t.Skip("TEST_AGENT_RUNTIME_URL and TEST_AGENT_RUNTIME_TOKEN are required")
	}
	client, err := NewClient(baseURL, token, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	requestID := uuid.NewString()
	requestBody := map[string]any{
		"contract_version": ContractVersion,
		"request_id":       requestID,
		"trace_id":         "trace-control-integration",
		"conversation_id":  uuid.NewString(),
		"channel":          "web",
		"user_message":     "slow integration cancellation",
		"locale":           "id-ID",
		"context":          map[string]any{},
		"validated_scope":  ValidatedScope{Type: "all_units"},
		"allowed_tools":    []string{"search_knowledge"},
		"response_mode":    "stream",
		"timeout_ms":       60000,
	}
	body, _ := json.Marshal(requestBody)
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/internal/v1/runs", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Idempotency-Key", requestID)
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("run admission status = %d", response.StatusCode)
	}
	_ = response.Body.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cancelled, err := client.Cancel(ctx, requestID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != ControlCancelling && cancelled.Status != ControlCancelled {
		t.Fatalf("cancel status = %s", cancelled.Status)
	}
	for {
		status, err := client.Status(ctx, requestID)
		if err != nil {
			t.Fatal(err)
		}
		if status.Status.Terminal() {
			if status.Status != ControlCancelled || status.TerminalResult == nil {
				t.Fatalf("unexpected terminal cancellation: %+v", status)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("runtime did not reach terminal cancellation: %v", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}

	tombstoneID := uuid.NewString()
	tombstone, err := client.Cancel(ctx, tombstoneID)
	if err != nil {
		t.Fatal(err)
	}
	if tombstone.Status != ControlCancelled || tombstone.TerminalResult == nil || tombstone.TerminalResult.ErrorCode == nil || *tombstone.TerminalResult.ErrorCode != "ABANDONED_BEFORE_START" {
		t.Fatalf("unexpected tombstone: %+v", tombstone)
	}
	_, err = client.Status(ctx, tombstoneID)
	if err != nil {
		t.Fatalf("tombstone status was not durable: %v", err)
	}

	completedID := uuid.NewString()
	requestBody["request_id"] = completedID
	requestBody["user_message"] = "deterministic complete"
	body, _ = json.Marshal(requestBody)
	req, _ = http.NewRequest(http.MethodPost, baseURL+"/internal/v1/runs", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Idempotency-Key", completedID)
	response, err = (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("completed run admission status = %d", response.StatusCode)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	completed, err := client.Status(ctx, completedID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != ControlCompleted || completed.TerminalResult == nil || completed.TerminalResult.Content == "" {
		t.Fatalf("completed result was not recoverable: %+v", completed)
	}
}
