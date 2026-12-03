package agent_gateway

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const ContractVersion = "1.1"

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
	TimeoutMS       int64          `json:"timeout_ms"`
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
	SessionID       string          `json:"session_id,omitempty"`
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
	if len(r.RequestID) > 128 || len(r.TraceID) > 64 || len(r.UserMessage) > 20000 {
		return fmt.Errorf("request identifiers or user_message exceed contract limits")
	}
	if _, err := uuid.Parse(r.ConversationID); err != nil {
		return fmt.Errorf("conversation_id must be a UUID")
	}
	if r.Channel != "web" && r.Channel != "whatsapp" {
		return fmt.Errorf("channel must be web or whatsapp")
	}
	if r.Locale != "id-ID" {
		return fmt.Errorf("locale must be id-ID")
	}
	if r.ResponseMode != "stream" {
		return fmt.Errorf("response_mode must be stream")
	}
	if r.TimeoutMS <= 0 || r.TimeoutMS > 300000 {
		return fmt.Errorf("timeout_ms must be between 1 and 300000")
	}
	if r.ValidatedScope.Type == "" {
		return fmt.Errorf("validated_scope.type is required")
	}
	switch r.ValidatedScope.Type {
	case "system", "all_units":
		if len(r.ValidatedScope.EducationUnitIDs) != 0 {
			return fmt.Errorf("education_unit_ids are only valid for unit scopes")
		}
	case "unit", "selected_units":
		if len(r.ValidatedScope.EducationUnitIDs) == 0 {
			return fmt.Errorf("unit scopes require education_unit_ids")
		}
		for _, unitID := range r.ValidatedScope.EducationUnitIDs {
			if _, err := uuid.Parse(unitID); err != nil {
				return fmt.Errorf("education_unit_ids must be UUIDs")
			}
		}
	default:
		return fmt.Errorf("validated_scope.type is unsupported")
	}
	return nil
}
