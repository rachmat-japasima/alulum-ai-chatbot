package agent_gateway

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const testRequestID = "11111111-1111-4111-8111-111111111111"

func validExecutionRequest() ExecutionRequest {
	return ExecutionRequest{
		ContractVersion: ContractVersion,
		RequestID:       testRequestID,
		TraceID:         "trace-1",
		ConversationID:  "00000000-0000-0000-0000-000000000001",
		Channel:         "web",
		UserMessage:     "question",
		Locale:          "id-ID",
		ValidatedScope:  ValidatedScope{Type: "unit", EducationUnitIDs: []string{"10000000-0000-0000-0000-000000000001"}},
		AllowedTools:    []string{"search_knowledge"},
		ResponseMode:    "stream",
		TimeoutMS:       60000,
	}
}

func TestExecutionRequestRequiresCanonicalRunUUID(t *testing.T) {
	request := validExecutionRequest()
	valid := []string{testRequestID, "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", uuid.NewString()}
	for _, value := range valid {
		request.RequestID = value
		if err := request.Validate(); err != nil {
			t.Fatalf("valid canonical UUID %q was rejected: %v", value, err)
		}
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
	for _, value := range invalid {
		request.RequestID = value
		if err := request.Validate(); !errors.Is(err, ErrInvalidRequestID) {
			t.Fatalf("invalid UUID %q returned %v", value, err)
		}
	}
}

func TestRunUUIDSchemasRequireCanonicalLowercaseUUID(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve contract test path")
	}
	contractDir := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "packages", "contracts", "events")
	const pattern = `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	for _, name := range []string{"agent-runtime.request.v1.schema.json", "agent-runtime.control.v1.schema.json"} {
		contents, err := os.ReadFile(filepath.Join(contractDir, name))
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Format  string `json:"format"`
				Pattern string `json:"pattern"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(contents, &schema); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		requestID := schema.Properties["request_id"]
		if requestID.Format != "uuid" || requestID.Pattern != pattern {
			t.Fatalf("%s request_id config = format %q pattern %q", name, requestID.Format, requestID.Pattern)
		}
	}
}

func TestExecutionRequestScopeCardinality(t *testing.T) {
	tests := []struct {
		name  string
		scope ValidatedScope
	}{
		{name: "unit without ids", scope: ValidatedScope{Type: "unit"}},
		{name: "unit with multiple ids", scope: ValidatedScope{Type: "unit", EducationUnitIDs: []string{"10000000-0000-0000-0000-000000000001", "10000000-0000-0000-0000-000000000002"}}},
		{name: "selected without ids", scope: ValidatedScope{Type: "selected_units"}},
		{name: "all units with ids", scope: ValidatedScope{Type: "all_units", EducationUnitIDs: []string{"10000000-0000-0000-0000-000000000001"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := validExecutionRequest()
			request.ValidatedScope = test.scope
			if err := request.Validate(); err == nil {
				t.Fatal("expected invalid scope")
			}
		})
	}
}

func TestExecutionRequestToolLimits(t *testing.T) {
	request := validExecutionRequest()
	request.AllowedTools = make([]string, 65)
	for index := range request.AllowedTools {
		request.AllowedTools[index] = "tool_" + strings.Repeat("a", index%20)
	}
	if err := request.Validate(); err == nil {
		t.Fatal("expected tool-count validation error")
	}
	request.AllowedTools = []string{"search_knowledge", "search_knowledge"}
	if err := request.Validate(); err == nil {
		t.Fatal("expected duplicate-tool validation error")
	}
}

func TestExecutionRequestUsesCharacterLimit(t *testing.T) {
	request := validExecutionRequest()
	request.UserMessage = strings.Repeat("é", 20000)
	if err := request.Validate(); err != nil {
		t.Fatalf("20000 characters must be valid regardless of UTF-8 byte size: %v", err)
	}
	request.UserMessage = strings.Repeat("é", 20001)
	if err := request.Validate(); err == nil {
		t.Fatal("expected character-limit validation error")
	}
}
