package agent_gateway

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const ContractVersion = "1.1"

var allowedToolName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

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
	if err := validateRunRequestID(r.RequestID); err != nil {
		return err
	}
	if r.TraceID == "" || r.ConversationID == "" || r.UserMessage == "" {
		return fmt.Errorf("trace_id, conversation_id, and user_message are required")
	}
	if len(r.TraceID) > 64 || strings.TrimSpace(r.TraceID) != r.TraceID {
		return fmt.Errorf("trace_id exceeds contract limits or contains surrounding whitespace")
	}
	if utf8.RuneCountInString(r.UserMessage) > 20000 {
		return fmt.Errorf("user_message must not exceed 20000 characters")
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
	case "unit":
		if len(r.ValidatedScope.EducationUnitIDs) != 1 {
			return fmt.Errorf("unit scope requires exactly one education_unit_id")
		}
	case "selected_units":
		if len(r.ValidatedScope.EducationUnitIDs) == 0 {
			return fmt.Errorf("unit scopes require education_unit_ids")
		}
	default:
		return fmt.Errorf("validated_scope.type is unsupported")
	}
	if r.ValidatedScope.Type == "unit" || r.ValidatedScope.Type == "selected_units" {
		seen := make(map[string]struct{}, len(r.ValidatedScope.EducationUnitIDs))
		for _, unitID := range r.ValidatedScope.EducationUnitIDs {
			if _, err := uuid.Parse(unitID); err != nil {
				return fmt.Errorf("education_unit_ids must be UUIDs")
			}
			if _, exists := seen[unitID]; exists {
				return fmt.Errorf("education_unit_ids must be unique")
			}
			seen[unitID] = struct{}{}
		}
	}
	if len(r.AllowedTools) > 64 {
		return fmt.Errorf("allowed_tools must not contain more than 64 entries")
	}
	seenTools := make(map[string]struct{}, len(r.AllowedTools))
	for _, tool := range r.AllowedTools {
		if !allowedToolName.MatchString(tool) {
			return fmt.Errorf("allowed_tools contains an invalid tool name")
		}
		if _, exists := seenTools[tool]; exists {
			return fmt.Errorf("allowed_tools must be unique")
		}
		seenTools[tool] = struct{}{}
	}
	return nil
}

func validateRunRequestID(value string) error {
	parsed, err := uuid.Parse(value)
	if err != nil || parsed.String() != value {
		return fmt.Errorf("%w: must use canonical lowercase 8-4-4-4-12 UUID format", ErrInvalidRequestID)
	}
	return nil
}
