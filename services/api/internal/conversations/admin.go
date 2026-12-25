package conversations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
)

const (
	PermissionAdminRead  = "conversations.admin_read"
	PermissionTakeover   = "conversations.takeover"
	PermissionReassign   = "conversations.reassign"
	PermissionReturnToAI = "conversations.return_to_ai"
	PermissionAdminReply = "conversations.admin_reply"
	PermissionAssignUnit = "conversations.assign_unit"
)

var (
	ErrHandlingConflict            = errors.New("conversation handling revision conflict")
	ErrConversationAlreadyAssigned = errors.New("conversation is already assigned to another user")
	ErrConversationUnitAssigned    = errors.New("conversation education unit is already assigned")
	ErrAssigneeNotEligible         = errors.New("assignee is not eligible")
	ErrChannelNotReplyable         = errors.New("channel is not replyable")
	ErrEducationUnitUnavailable    = errors.New("education unit unavailable")
	ErrAuditUnavailable            = errors.New("security audit is unavailable")
	ErrAdminUnavailable            = errors.New("conversation administration is unavailable")
)

type HandlingConflictError struct {
	Expected int64
	Current  int64
	Mode     string
	Assignee *uuid.UUID
}

func (e *HandlingConflictError) Error() string { return ErrHandlingConflict.Error() }
func (e *HandlingConflictError) Unwrap() error { return ErrHandlingConflict }

type AdminListParams struct {
	Mode       string
	Assignee   string // me, unassigned, or UUID string resolved by handler
	AssigneeID *uuid.UUID
	Unassigned bool
	Status     string
	Unit       *uuid.UUID
}

type AdminChannel struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Provider string `json:"provider"`
}

type AdminContactSummary struct {
	DisplayName   *string `json:"display_name"`
	AddressMasked string  `json:"address_masked"`
}

type AdminOwner struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
}

type AdminRunSummary struct {
	ID     uuid.UUID `json:"id"`
	Status string    `json:"status"`
}

type AdminRunDetail struct {
	ID          uuid.UUID  `json:"id"`
	Status      string     `json:"status"`
	ErrorCode   *string    `json:"error_code"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type AdminConversationSummary struct {
	ID               uuid.UUID            `json:"id"`
	Title            string               `json:"title"`
	Status           string               `json:"status"`
	HandlingMode     string               `json:"handling_mode"`
	AssignedUserID   *uuid.UUID           `json:"assigned_user_id"`
	Assignee         *UserRef             `json:"assignee"`
	HandlingRevision int64                `json:"handling_revision"`
	EducationUnitID  *uuid.UUID           `json:"education_unit_id"`
	UnitState        string               `json:"unit_state"`
	Channel          AdminChannel         `json:"channel"`
	Contact          *AdminContactSummary `json:"contact"`
	OwnerUserID      *uuid.UUID           `json:"owner_user_id"`
	LastMessageAt    *time.Time           `json:"last_message_at"`
	ActiveRun        *AdminRunSummary     `json:"active_run"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
}

type AdminContactDetail struct {
	ID            uuid.UUID `json:"id"`
	DisplayName   *string   `json:"display_name"`
	AddressMasked string    `json:"address_masked"`
}

type AdminConversationDetail struct {
	AdminConversationSummary
	Contact   *AdminContactDetail `json:"contact"`
	Owner     *AdminOwner         `json:"owner"`
	LatestRun *AdminRunDetail     `json:"latest_run"`
}

type AdminMessageDelivery struct {
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	LastAttemptAt *time.Time `json:"last_attempt_at"`
	ErrorCode     *string    `json:"error_code"`
}

type AdminMessage struct {
	ID             uuid.UUID             `json:"id"`
	ConversationID uuid.UUID             `json:"conversation_id"`
	Direction      string                `json:"direction"`
	SenderType     string                `json:"sender_type"`
	ContentType    string                `json:"content_type"`
	Content        string                `json:"content"`
	Status         string                `json:"status"`
	Metadata       json.RawMessage       `json:"metadata"`
	CreatedAt      time.Time             `json:"created_at"`
	SenderUser     *UserRef              `json:"sender_user"`
	Delivery       *AdminMessageDelivery `json:"delivery"`
	Replayed       bool                  `json:"-"`
}

type ConversationHandling struct {
	ConversationID   uuid.UUID  `json:"conversation_id"`
	HandlingMode     string     `json:"handling_mode"`
	AssignedUserID   *uuid.UUID `json:"assigned_user_id"`
	Assignee         *UserRef   `json:"assignee"`
	HandlingRevision int64      `json:"handling_revision"`
	Changed          bool       `json:"changed"`
	FencedRunID      *uuid.UUID `json:"fenced_run_id"`
	UpdatedAt        time.Time  `json:"updated_at"`
	Replayed         bool       `json:"-"`
	FencedRunRunning bool       `json:"-"`
}

type ConversationUnitAssignment struct {
	ConversationID   uuid.UUID `json:"conversation_id"`
	EducationUnitID  uuid.UUID `json:"education_unit_id"`
	UnitState        string    `json:"unit_state"`
	HandlingRevision int64     `json:"handling_revision"`
	UpdatedAt        time.Time `json:"updated_at"`
	Replayed         bool      `json:"-"`
}

type HandlingMutationParams struct {
	ConversationID     uuid.UUID
	ExpectedRevision   int64
	AssigneeUserID     *uuid.UUID
	IdempotencyKey     string
	RequestFingerprint string
}

type AssignUnitParams struct {
	ConversationID     uuid.UUID
	ExpectedRevision   int64
	EducationUnitID    uuid.UUID
	IdempotencyKey     string
	RequestFingerprint string
}

type StaffReplyParams struct {
	ConversationID     uuid.UUID
	Message            string
	IdempotencyKey     string
	RequestFingerprint string
}

type AdminStore interface {
	ListAdminConversations(ctx context.Context, principal access.Principal, params AdminListParams, limit, offset int) ([]AdminConversationSummary, int64, error)
	GetAdminConversation(ctx context.Context, principal access.Principal, conversationID uuid.UUID) (AdminConversationDetail, error)
	ListAdminAssignees(ctx context.Context, principal access.Principal, conversationID *uuid.UUID) ([]UserRef, error)
	ListAdminMessages(ctx context.Context, principal access.Principal, conversationID uuid.UUID, limit, offset int) ([]AdminMessage, int64, error)
	TakeoverConversation(ctx context.Context, principal access.Principal, params HandlingMutationParams, recorder *audit.Service) (ConversationHandling, error)
	ReassignConversation(ctx context.Context, principal access.Principal, params HandlingMutationParams, recorder *audit.Service) (ConversationHandling, error)
	ReturnConversationToAI(ctx context.Context, principal access.Principal, params HandlingMutationParams, recorder *audit.Service) (ConversationHandling, error)
	AssignConversationUnit(ctx context.Context, principal access.Principal, params AssignUnitParams, recorder *audit.Service) (ConversationUnitAssignment, error)
	StaffReplyConversation(ctx context.Context, principal access.Principal, params StaffReplyParams, recorder *audit.Service) (AdminMessage, error)
}

func (s *Service) SetAuditRecorder(recorder *audit.Service) {
	s.audit = recorder
}

func (s *Service) adminStore() (AdminStore, error) {
	store, ok := s.store.(AdminStore)
	if !ok {
		return nil, ErrAdminUnavailable
	}
	return store, nil
}

func (s *Service) ListAdmin(ctx context.Context, principal access.Principal, params AdminListParams, limit, offset int) ([]AdminConversationSummary, int64, error) {
	if !principal.HasPermission(PermissionAdminRead) {
		return nil, 0, ErrForbidden
	}
	all, units := principal.AuthorizedUnits(PermissionAdminRead)
	if !all && len(units) == 0 {
		return nil, 0, ErrForbidden
	}
	if params.Unit != nil && !all {
		allowed := false
		for _, candidate := range units {
			if candidate == *params.Unit {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, 0, ErrForbidden
		}
	}
	store, err := s.adminStore()
	if err != nil {
		return nil, 0, err
	}
	return store.ListAdminConversations(ctx, principal, params, limit, offset)
}

func (s *Service) GetAdmin(ctx context.Context, principal access.Principal, conversationID uuid.UUID) (AdminConversationDetail, error) {
	if !principal.HasPermission(PermissionAdminRead) {
		return AdminConversationDetail{}, ErrForbidden
	}
	store, err := s.adminStore()
	if err != nil {
		return AdminConversationDetail{}, err
	}
	return store.GetAdminConversation(ctx, principal, conversationID)
}

func (s *Service) AdminAssignees(ctx context.Context, principal access.Principal, conversationID *uuid.UUID) ([]UserRef, error) {
	if !principal.HasPermission(PermissionAdminRead) {
		return nil, ErrForbidden
	}
	all, units := principal.AuthorizedUnits(PermissionAdminRead)
	if !all && len(units) == 0 {
		return nil, ErrForbidden
	}
	store, err := s.adminStore()
	if err != nil {
		return nil, err
	}
	return store.ListAdminAssignees(ctx, principal, conversationID)
}

func (s *Service) AdminMessages(ctx context.Context, principal access.Principal, conversationID uuid.UUID, limit, offset int) ([]AdminMessage, int64, error) {
	if !principal.HasPermission(PermissionAdminRead) {
		return nil, 0, ErrForbidden
	}
	store, err := s.adminStore()
	if err != nil {
		return nil, 0, err
	}
	return store.ListAdminMessages(ctx, principal, conversationID, limit, offset)
}

func adminFingerprint(value any) string {
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	return fmt.Sprintf("%x", digest)
}

func validateAdminKey(key string) error {
	if !validAdminIdempotencyKey(key) {
		return fmt.Errorf("%w: expected 1 to 128 characters matching [A-Za-z0-9._-]", ErrInvalidIdempotencyKey)
	}
	return nil
}

func validAdminIdempotencyKey(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func (s *Service) Takeover(ctx context.Context, principal access.Principal, conversationID uuid.UUID, expected int64, assignee *uuid.UUID, key string) (ConversationHandling, error) {
	if !principal.HasPermission(PermissionTakeover) {
		return ConversationHandling{}, ErrForbidden
	}
	if err := validateAdminKey(key); err != nil {
		return ConversationHandling{}, err
	}
	if expected < 1 {
		return ConversationHandling{}, ErrValidation
	}
	if assignee == nil {
		self := principal.UserID
		assignee = &self
	}
	store, err := s.adminStore()
	if err != nil {
		return ConversationHandling{}, err
	}
	fp := adminFingerprint(struct {
		Operation    string    `json:"operation"`
		Actor        uuid.UUID `json:"actor_user_id"`
		Conversation uuid.UUID `json:"conversation_id"`
		Expected     int64     `json:"expected_handling_revision"`
		Assignee     uuid.UUID `json:"assignee_user_id"`
	}{"takeover", principal.UserID, conversationID, expected, *assignee})
	result, err := store.TakeoverConversation(ctx, principal, HandlingMutationParams{ConversationID: conversationID, ExpectedRevision: expected, AssigneeUserID: assignee, IdempotencyKey: key, RequestFingerprint: fp}, s.audit)
	if err != nil {
		return ConversationHandling{}, err
	}
	if result.FencedRunRunning && result.FencedRunID != nil && s.runControl != nil {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = s.runControl.Cancel(cancelCtx, result.FencedRunID.String())
		cancel()
	}
	return result, nil
}

func (s *Service) Reassign(ctx context.Context, principal access.Principal, conversationID uuid.UUID, expected int64, assignee uuid.UUID, key string) (ConversationHandling, error) {
	if !principal.HasPermission(PermissionReassign) {
		return ConversationHandling{}, ErrForbidden
	}
	if err := validateAdminKey(key); err != nil {
		return ConversationHandling{}, err
	}
	if expected < 1 || assignee == uuid.Nil {
		return ConversationHandling{}, ErrValidation
	}
	store, err := s.adminStore()
	if err != nil {
		return ConversationHandling{}, err
	}
	fp := adminFingerprint(struct {
		Operation    string    `json:"operation"`
		Actor        uuid.UUID `json:"actor_user_id"`
		Conversation uuid.UUID `json:"conversation_id"`
		Expected     int64     `json:"expected_handling_revision"`
		Assignee     uuid.UUID `json:"assignee_user_id"`
	}{"reassign", principal.UserID, conversationID, expected, assignee})
	return store.ReassignConversation(ctx, principal, HandlingMutationParams{ConversationID: conversationID, ExpectedRevision: expected, AssigneeUserID: &assignee, IdempotencyKey: key, RequestFingerprint: fp}, s.audit)
}

func (s *Service) ReturnToAI(ctx context.Context, principal access.Principal, conversationID uuid.UUID, expected int64, key string) (ConversationHandling, error) {
	if !principal.HasPermission(PermissionReturnToAI) {
		return ConversationHandling{}, ErrForbidden
	}
	if err := validateAdminKey(key); err != nil {
		return ConversationHandling{}, err
	}
	if expected < 1 {
		return ConversationHandling{}, ErrValidation
	}
	store, err := s.adminStore()
	if err != nil {
		return ConversationHandling{}, err
	}
	fp := adminFingerprint(struct {
		Operation    string    `json:"operation"`
		Actor        uuid.UUID `json:"actor_user_id"`
		Conversation uuid.UUID `json:"conversation_id"`
		Expected     int64     `json:"expected_handling_revision"`
	}{"return-to-ai", principal.UserID, conversationID, expected})
	return store.ReturnConversationToAI(ctx, principal, HandlingMutationParams{ConversationID: conversationID, ExpectedRevision: expected, IdempotencyKey: key, RequestFingerprint: fp}, s.audit)
}

func (s *Service) AssignUnit(ctx context.Context, principal access.Principal, conversationID uuid.UUID, expected int64, unitID uuid.UUID, key string) (ConversationUnitAssignment, error) {
	if !principal.HasPermission(PermissionAdminRead) || !principal.HasPermission(PermissionAssignUnit) {
		return ConversationUnitAssignment{}, ErrForbidden
	}
	readAll, _ := principal.AuthorizedUnits(PermissionAdminRead)
	assignAll, _ := principal.AuthorizedUnits(PermissionAssignUnit)
	if !readAll || !assignAll {
		return ConversationUnitAssignment{}, ErrForbidden
	}
	if err := validateAdminKey(key); err != nil {
		return ConversationUnitAssignment{}, err
	}
	if expected < 1 || unitID == uuid.Nil {
		return ConversationUnitAssignment{}, ErrValidation
	}
	store, err := s.adminStore()
	if err != nil {
		return ConversationUnitAssignment{}, err
	}
	fp := adminFingerprint(struct {
		Operation    string    `json:"operation"`
		Actor        uuid.UUID `json:"actor_user_id"`
		Conversation uuid.UUID `json:"conversation_id"`
		Expected     int64     `json:"expected_handling_revision"`
		Unit         uuid.UUID `json:"education_unit_id"`
	}{"assign-unit", principal.UserID, conversationID, expected, unitID})
	return store.AssignConversationUnit(ctx, principal, AssignUnitParams{ConversationID: conversationID, ExpectedRevision: expected, EducationUnitID: unitID, IdempotencyKey: key, RequestFingerprint: fp}, s.audit)
}

func (s *Service) StaffReply(ctx context.Context, principal access.Principal, conversationID uuid.UUID, message, key string) (AdminMessage, error) {
	if !principal.HasPermission(PermissionAdminReply) {
		return AdminMessage{}, ErrForbidden
	}
	if err := validateAdminKey(key); err != nil {
		return AdminMessage{}, err
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return AdminMessage{}, fmt.Errorf("%w: message must not be empty", ErrValidation)
	}
	if len([]rune(message)) > maxUserMessageRunes {
		return AdminMessage{}, fmt.Errorf("%w: message must not exceed %d characters", ErrValidation, maxUserMessageRunes)
	}
	store, err := s.adminStore()
	if err != nil {
		return AdminMessage{}, err
	}
	fp := adminFingerprint(struct {
		Operation    string    `json:"operation"`
		Actor        uuid.UUID `json:"actor_user_id"`
		Conversation uuid.UUID `json:"conversation_id"`
		Message      string    `json:"message"`
	}{"staff-reply", principal.UserID, conversationID, message})
	return store.StaffReplyConversation(ctx, principal, StaffReplyParams{ConversationID: conversationID, Message: message, IdempotencyKey: key, RequestFingerprint: fp}, s.audit)
}
