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
	ErrLeaseLost             = errors.New("execution ownership lease was lost")
	ErrShuttingDown          = errors.New("api is shutting down")
	ErrEmptyResponse         = errors.New("agent returned no user-visible response")
	ErrResponseTooLarge      = errors.New("agent response exceeded the persistence limit")
	ErrValidation            = errors.New("conversation input is invalid")
	ErrHandlingFenced        = errors.New("execution was fenced by conversation handling takeover")
	ErrHandlingModeConflict  = errors.New("conversation is in human handling mode")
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
	ID               uuid.UUID  `json:"id"`
	OwnerUserID      uuid.UUID  `json:"owner_user_id"`
	EducationUnitID  uuid.UUID  `json:"education_unit_id"`
	Title            string     `json:"title"`
	Status           string     `json:"status"`
	LastMessageAt    *time.Time `json:"last_message_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	HandlingMode     string     `json:"handling_mode,omitempty"`
	AssignedUserID   *uuid.UUID `json:"assigned_user_id,omitempty"`
	HandlingRevision int64      `json:"handling_revision,omitempty"`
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
	SenderUserID   *uuid.UUID      `json:"sender_user_id,omitempty"`
	SenderUser     *UserRef        `json:"sender_user,omitempty"`
}

type UserRef struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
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

type RunLease struct {
	RunID      uuid.UUID
	OwnerID    string
	Generation int64
	ExpiresAt  time.Time
	Deadline   time.Time
}

type ExistingExecution struct {
	Execution          Execution
	AssistantMessage   *Message
	RequestFingerprint string
}

type HumanSubmission struct {
	MessageID      uuid.UUID
	ConversationID uuid.UUID
	CreatedAt      time.Time
	Existing       bool
}

type Submission struct {
	Pending  *PendingExecution
	Existing *ExistingExecution
	Human    *HumanSubmission
}

type HumanSubmitParams struct {
	ConversationID     uuid.UUID
	OwnerUserID        uuid.UUID
	Content            string
	IdempotencyKey     string
	RequestFingerprint string
	RetryOfRunID       *uuid.UUID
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
	LeaseExpiresAt     time.Time
}

type ClaimRunningParams struct {
	RunID          uuid.UUID
	OwnerID        string
	LeaseExpiresAt time.Time
	Deadline       time.Time
}

type AppendRunEventParams struct {
	RunID             uuid.UUID
	FencingGeneration int64
	OwnerID           string
	Sequence          int
	EventType         string
	Payload           []byte
}

type CompleteExecutionParams struct {
	RunID             uuid.UUID
	InputMessageID    uuid.UUID
	ConversationID    uuid.UUID
	Content           string
	Metadata          []byte
	FencingGeneration int64
	OwnerID           string
	ExternalRunID     string
	SessionID         string
	RecoveryAction    *RecoveryActionParams
}

type FailExecutionParams struct {
	RunID             uuid.UUID
	InputMessageID    uuid.UUID
	ConversationID    uuid.UUID
	Status            ExecutionStatus
	ErrorCode         string
	PartialContent    string
	Metadata          []byte
	FencingGeneration int64
	OwnerID           string
	ExternalRunID     string
	SessionID         string
	RecoveryAction    *RecoveryActionParams
}

type RecoveryRun struct {
	ID                uuid.UUID
	ConversationID    uuid.UUID
	InputMessageID    uuid.UUID
	RequestID         string
	Status            ExecutionStatus
	FencingGeneration int64
	LeaseOwner        string
	ExternalRunID     *string
	SessionID         *string
	RuntimeDeadlineAt *time.Time
	RecoveryAttempts  int
	PartialContent    string
}

type ClaimExpiredParams struct {
	OwnerID        string
	LeaseExpiresAt time.Time
	Limit          int
}

type RecoveryActionParams struct {
	RunID             uuid.UUID
	FencingGeneration int64
	OwnerID           string
	Action            string
	ObservedState     string
	Outcome           string
	Details           []byte
}

type Store interface {
	CreateConversation(ctx context.Context, ownerUserID, educationUnitID uuid.UUID, title string) (Conversation, error)
	GetConversation(ctx context.Context, conversationID, ownerUserID uuid.UUID) (Conversation, error)
	ListConversations(ctx context.Context, ownerUserID uuid.UUID, allUnits bool, unitIDs []uuid.UUID, unitFilter *uuid.UUID, limit, offset int) ([]Conversation, int64, error)
	ListMessages(ctx context.Context, conversationID uuid.UUID, limit, offset int) ([]Message, int64, error)
	StartExecution(ctx context.Context, params StartExecutionParams) (Submission, error)
	ClaimRunning(ctx context.Context, params ClaimRunningParams) (RunLease, error)
	RenewLease(ctx context.Context, runID uuid.UUID, generation int64, ownerID string, expiresAt time.Time) error
	ReleaseExecutionLease(ctx context.Context, runID uuid.UUID, generation int64, ownerID string) error
	RecordRuntimeReference(ctx context.Context, runID uuid.UUID, generation int64, ownerID, externalRunID, sessionID string) error
	AppendRunEvent(ctx context.Context, params AppendRunEventParams) error
	CompleteExecution(ctx context.Context, params CompleteExecutionParams) (Message, error)
	FailExecution(ctx context.Context, params FailExecutionParams) error
	GetExecution(ctx context.Context, runID, ownerUserID uuid.UUID) (Execution, error)
}

type RecoveryStore interface {
	ClaimExpiredRuns(ctx context.Context, params ClaimExpiredParams) ([]RecoveryRun, error)
	ScheduleRecoveryRetry(ctx context.Context, runID uuid.UUID, generation int64, ownerID string, expiresAt time.Time, action RecoveryActionParams) error
	MarkRecoveryManual(ctx context.Context, action RecoveryActionParams) error
	RecordRecoveryAction(ctx context.Context, params RecoveryActionParams) error
}

type HumanSubmitStore interface {
	SubmitHumanMessage(ctx context.Context, params HumanSubmitParams) (*HumanSubmission, bool, error)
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

func (h *HumanSubmission) normalizeTimes() {
	h.CreatedAt = h.CreatedAt.UTC()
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
