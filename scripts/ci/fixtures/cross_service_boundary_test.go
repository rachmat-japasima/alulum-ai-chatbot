package agent_gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestP83FCrossServiceTruncationBoundary(t *testing.T) {
	baseURL := os.Getenv("TEST_AGENT_RUNTIME_URL")
	token := os.Getenv("TEST_AGENT_RUNTIME_TOKEN")
	if baseURL == "" || token == "" {
		t.Fatal("cross-service runtime environment is required")
	}
	client, err := NewClient(baseURL, token, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		size          int
		expectedLen   int
		expectedError *string
	}{
		{size: 199_999, expectedLen: 199_999},
		{size: 200_000, expectedLen: 200_000},
		{size: 200_001, expectedLen: 200_000, expectedError: stringPointer("OUTPUT_TRUNCATED")},
	}
	for _, test := range tests {
		requestID := uuid.NewString()
		requestBody := map[string]any{
			"contract_version": ContractVersion,
			"request_id":       requestID,
			"trace_id":         "trace-boundary-" + requestID,
			"conversation_id":  uuid.NewString(),
			"channel":          "web",
			"user_message":     "boundary-" + strconv.Itoa(test.size),
			"locale":           "id-ID",
			"context":          map[string]any{},
			"validated_scope":  ValidatedScope{Type: "all_units"},
			"allowed_tools":    []string{},
			"response_mode":    "stream",
			"timeout_ms":       60000,
		}
		body, err := json.Marshal(requestBody)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, baseURL+"/internal/v1/runs", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Idempotency-Key", requestID)
		response, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("boundary admission status = %d", response.StatusCode)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		status, err := client.Status(ctx, requestID)
		cancel()
		if err != nil {
			t.Fatalf("boundary %d status: %v", test.size, err)
		}
		if status.Status != ControlCompleted || status.TerminalResult == nil {
			t.Fatalf("boundary %d terminal snapshot: %+v", test.size, status)
		}
		if len(status.TerminalResult.Content) != test.expectedLen {
			t.Fatalf("boundary %d content length = %d, want %d", test.size, len(status.TerminalResult.Content), test.expectedLen)
		}
		if test.expectedError == nil && status.TerminalResult.ErrorCode != nil {
			t.Fatalf("boundary %d error code = %q", test.size, *status.TerminalResult.ErrorCode)
		}
		if test.expectedError != nil {
			if status.TerminalResult.ErrorCode == nil || *status.TerminalResult.ErrorCode != *test.expectedError {
				t.Fatalf("boundary %d error code = %v, want %s", test.size, status.TerminalResult.ErrorCode, *test.expectedError)
			}
			if !strings.HasSuffix(status.TerminalResult.Content, "[response truncated at 200000 characters]") {
				t.Fatalf("boundary %d is not visibly truncated", test.size)
			}
		}
	}
}

func stringPointer(value string) *string {
	return &value
}
