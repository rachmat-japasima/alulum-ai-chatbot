package agent_gateway

import (
	"strings"
	"testing"
)

func validExecutionRequest() ExecutionRequest {
	return ExecutionRequest{
		ContractVersion: ContractVersion,
		RequestID:       "request-1",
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
