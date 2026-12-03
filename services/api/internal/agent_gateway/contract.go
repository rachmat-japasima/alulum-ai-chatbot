package agent_gateway

import (
	"encoding/json"
	"fmt"
	"time"
)

const ContractVersion = "1.0"

type ExecutionRequest struct {
	ContractVersion string         `json:"contract_version"`
	RequestID       string         `json:"request_id"`
	TraceID         string         `json:"trace_id"`
	ConversationID  string         `json:"conversation_id"`
	Channel         string         `json:"channel"`
	UserMessage     string         `json:"user_message"`
	Locale          string         `json:"locale"`
	Context         map[string]any `json:"context,omitempty"`
	ValidatedScope  ValidatedScope `json:"validated_scope"`
	AllowedTools    []string       `json:"allowed_tools"`
	ResponseMode    string         `json:"response_mode"`
}

type ValidatedScope struct {
	Type             string   `json:"type"`
	EducationUnitIDs []string `json:"education_unit_ids,omitempty"`
}

type Event struct {
	ContractVersion string          `json:"contract_version"`
	RunID           string          `json:"run_id"`
	EventType       string          `json:"event_type"`
	AgentID         string          `json:"agent_id,omitempty"`
	Status          string          `json:"status"`
	ContentDelta    string          `json:"content_delta,omitempty"`
	Structured      json.RawMessage `json:"structured,omitempty"`
	ToolName        string          `json:"tool_name,omitempty"`
	Evidence        []Evidence      `json:"evidence,omitempty"`
	Usage           *Usage          `json:"usage,omitempty"`
	ErrorCode       string          `json:"error_code,omitempty"`
	Timestamp       time.Time       `json:"timestamp"`
}

type Evidence struct {
	SourceID      string `json:"source_id"`
	DocumentTitle string `json:"document_title,omitempty"`
	Reference     string `json:"reference,omitempty"`
}

type Usage struct {
	Provider         string  `json:"provider,omitempty"`
	Model            string  `json:"model,omitempty"`
	InputTokens      int     `json:"input_tokens,omitempty"`
	OutputTokens     int     `json:"output_tokens,omitempty"`
	EstimatedCostUSD *string `json:"estimated_cost_usd,omitempty"`
}

func (r ExecutionRequest) Validate() error {
	if r.ContractVersion != ContractVersion {
		return fmt.Errorf("contract_version must be %q", ContractVersion)
	}
	if r.RequestID == "" || r.TraceID == "" || r.ConversationID == "" || r.UserMessage == "" {
		return fmt.Errorf("request_id, trace_id, conversation_id, and user_message are required")
	}
	if r.ResponseMode != "stream" {
		return fmt.Errorf("response_mode must be stream")
	}
	if r.ValidatedScope.Type == "" {
		return fmt.Errorf("validated_scope.type is required")
	}
	return nil
}
