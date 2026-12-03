package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
)

const (
	PermissionCreate = "conversations.create"
	PermissionRead   = "conversations.read"
	PermissionReply  = "conversations.reply"
)

var (
	ErrNotFound              = errors.New("conversation or execution not found")
	ErrForbidden             = errors.New("conversation access denied")
	ErrUnitNotFound          = errors.New("education unit not found or inactive")
	ErrActiveExecution       = errors.New("conversation already has an active execution")
	ErrInvalidTransition     = errors.New("invalid execution state transition")
	ErrInvalidIdempotencyKey = errors.New("idempotency key is invalid")
	ErrIdempotencyKeyReused  = errors.New("idempotency key was reused with a different request")
	ErrInvalidRetryReference = errors.New("retry reference is invalid")
	ErrRuntimeUnavailable    = errors.New("agent runtime is not configured")
	ErrEmptyResponse         = errors.New("agent returned no user-visible response")
	ErrResponseTooLarge      = errors.New("agent response exceeded the persistence limit")
	ErrValidation            = errors.New("conversation input is invalid")
)

type ActiveExecutionError struct {
	Execution Execution
}

func (e *ActiveExecutionError) Error() string {
	return ErrActiveExecution.Error()
}

func (e *ActiveExecutionError) Unwrap() error {
	return ErrActiveExecution
}

type Conversation struct {
	ID              uuid.UUID  `json:"id"`
	OwnerUserID     uuid.UUID  `json:"owner_user_id"`
	EducationUnitID uuid.UUID  `json:"education_unit_id"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	LastMessageAt   *time.Time `json:"last_message_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type Message struct {
	ID             uuid.UUID       `json:"id"`
	ConversationID uuid.UUID       `json:"conversation_id"`
	Direction      string          `json:"direction"`
	SenderType     string          `json:"sender_type"`
	ContentType    string          `json:"content_type"`
	Content        string          `json:"content"`
	Status         string          `json:"status"`
	Metadata       json.RawMessage `json:"metadata"`
	CreatedAt      time.Time       `json:"created_at"`
}

type Execution struct {
	ID              uuid.UUID  `json:"id"`
	ConversationID  uuid.UUID  `json:"conversation_id"`
	EducationUnitID uuid.UUID  `json:"education_unit_id"`
	ExternalRunID   *string    `json:"external_run_id,omitempty"`
	Status          string     `json:"status"`
	ErrorCode       *string    `json:"error_code,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

type PendingExecution struct {
	RunID           uuid.UUID
	RequestID       string
	IdempotencyKey  string
	TraceID         string
	ConversationID  uuid.UUID
	EducationUnitID uuid.UUID
	InputMessageID  uuid.UUID
	UserMessage     string
	ValidatedScope  agent_gateway.ValidatedScope
}

type ExistingExecution struct {
	Execution          Execution
	AssistantMessage   *Message
	RequestFingerprint string
}

type Submission struct {
	Pending  *PendingExecution
	Existing *ExistingExecution
}

type SubmitMessageParams struct {
	ConversationID uuid.UUID
	Content        string
	IdempotencyKey string
	RetryOfRunID   *uuid.UUID
	TraceID        string
}

type StartExecutionParams struct {
	ConversationID     uuid.UUID
	OwnerUserID        uuid.UUID
	TraceID            string
	Content            string
	IdempotencyKey     string
	RequestFingerprint string
	RetryOfRunID       *uuid.UUID
}

type CompleteExecutionParams struct {
	RunID          uuid.UUID
	InputMessageID uuid.UUID
	ConversationID uuid.UUID
	Content        string
	Metadata       []byte
}

type FailExecutionParams struct {
	RunID          uuid.UUID
	InputMessageID uuid.UUID
	ConversationID uuid.UUID
	Status         ExecutionStatus
	ErrorCode      string
	PartialContent string
	Metadata       []byte
}

type Store interface {
	CreateConversation(ctx context.Context, ownerUserID, educationUnitID uuid.UUID, title string) (Conversation, error)
	GetConversation(ctx context.Context, conversationID, ownerUserID uuid.UUID) (Conversation, error)
	ListConversations(ctx context.Context, ownerUserID uuid.UUID, allUnits bool, unitIDs []uuid.UUID, unitFilter *uuid.UUID, limit, offset int) ([]Conversation, int64, error)
	ListMessages(ctx context.Context, conversationID uuid.UUID, limit, offset int) ([]Message, int64, error)
	StartExecution(ctx context.Context, params StartExecutionParams) (Submission, error)
	MarkRunning(ctx context.Context, runID uuid.UUID) error
	RecordRuntimeReference(ctx context.Context, runID uuid.UUID, externalRunID, sessionID string) error
	CompleteExecution(ctx context.Context, params CompleteExecutionParams) (Message, error)
	FailExecution(ctx context.Context, params FailExecutionParams) error
	GetExecution(ctx context.Context, runID, ownerUserID uuid.UUID) (Execution, error)
}

type Runtime interface {
	Stream(ctx context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error
}

func (c *Conversation) normalizeTimes() {
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	if c.LastMessageAt != nil {
		normalized := c.LastMessageAt.UTC()
		c.LastMessageAt = &normalized
	}
}

func (m *Message) normalizeTimes() {
	m.CreatedAt = m.CreatedAt.UTC()
}

func (e *Execution) normalizeTimes() {
	e.CreatedAt = e.CreatedAt.UTC()
	if e.StartedAt != nil {
		normalized := e.StartedAt.UTC()
		e.StartedAt = &normalized
	}
	if e.CompletedAt != nil {
		normalized := e.CompletedAt.UTC()
		e.CompletedAt = &normalized
	}
}
