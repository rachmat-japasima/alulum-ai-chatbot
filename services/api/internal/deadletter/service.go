package deadletter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	defaultListLimit = 50
	maxListLimit     = 200
)

var ErrNotFound = errors.New("dead-letter row not found")

type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func newValidationError(message string) error { return &ValidationError{Message: message} }

type PolicyError struct {
	Code   string
	Reason string
}

func (e *PolicyError) Error() string { return e.Code + ": " + e.Reason }

type Service struct{ db *gorm.DB }

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

type ListParams struct {
	Queue     string
	Status    string
	ErrorCode string
	Limit     int
}

type InboundItem struct {
	ID               uuid.UUID  `json:"id"`
	Status           string     `json:"status"`
	Attempts         int        `json:"attempts"`
	MaxAttempts      int        `json:"max_attempts"`
	AvailableAt      time.Time  `json:"available_at"`
	LastErrorCode    *string    `json:"last_error_code"`
	SkipReason       *string    `json:"skip_reason"`
	MessageID        uuid.UUID  `json:"message_id"`
	ConversationID   uuid.UUID  `json:"conversation_id"`
	EducationUnitID  *uuid.UUID `json:"education_unit_id"`
	HandlingMode     string     `json:"handling_mode"`
	HandlingRevision int64      `json:"handling_revision"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type OutboxItem struct {
	ID                       uuid.UUID  `json:"id"`
	Status                   string     `json:"status"`
	Attempts                 int        `json:"attempts"`
	AvailableAt              time.Time  `json:"available_at"`
	LastErrorCode            *string    `json:"last_error_code"`
	MessageID                uuid.UUID  `json:"message_id"`
	ConversationID           uuid.UUID  `json:"conversation_id"`
	EducationUnitID          *uuid.UUID `json:"education_unit_id"`
	SenderType               string     `json:"sender_type"`
	HandlingMode             string     `json:"handling_mode"`
	HandlingRevision         int64      `json:"handling_revision"`
	AgentRunHandlingRevision *int64     `json:"agent_run_handling_revision"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

type ListResult struct {
	Queue     string        `json:"queue"`
	Status    string        `json:"status"`
	ErrorCode string        `json:"error_code,omitempty"`
	Limit     int           `json:"limit"`
	Inbound   []InboundItem `json:"inbound"`
	Outbox    []OutboxItem  `json:"outbox"`
}

type PolicyContext struct {
	HandlingMode             string  `json:"handling_mode"`
	HandlingRevision         int64   `json:"handling_revision"`
	SenderType               *string `json:"sender_type"`
	AgentRunHandlingRevision *int64  `json:"agent_run_handling_revision"`
}

type Inspection struct {
	Queue         string        `json:"queue"`
	Item          any           `json:"item"`
	PolicyContext PolicyContext `json:"policy_context"`
	RequeuePolicy RequeuePolicy `json:"requeue_policy"`
}

type RequeueParams struct {
	Queue  string
	ID     uuid.UUID
	Actor  string
	Reason string
	DryRun bool
}

type RequeueResult struct {
	Queue           string     `json:"queue"`
	ID              uuid.UUID  `json:"id"`
	DryRun          bool       `json:"dry_run"`
	Requeued        bool       `json:"requeued"`
	StatusBefore    string     `json:"status_before"`
	StatusAfter     string     `json:"status_after"`
	AttemptsBefore  int        `json:"attempts_before"`
	AttemptsAfter   int        `json:"attempts_after"`
	ErrorCodeBefore *string    `json:"error_code_before"`
	ErrorCodeAfter  *string    `json:"error_code_after"`
	AuditAction     string     `json:"audit_action"`
	AuditLogID      *uuid.UUID `json:"audit_log_id"`
}

type inboundRow struct {
	ID               uuid.UUID
	Status           string
	Attempts         int
	MaxAttempts      int
	AvailableAt      time.Time
	LastErrorCode    *string
	SkipReason       *string
	MessageID        uuid.UUID
	ConversationID   uuid.UUID
	EducationUnitID  *uuid.UUID
	HandlingMode     string
	HandlingRevision int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type outboxRow struct {
	ID                       uuid.UUID
	Status                   string
	Attempts                 int
	AvailableAt              time.Time
	RawLastError             *string
	MessageID                uuid.UUID
	ConversationID           uuid.UUID
	EducationUnitID          *uuid.UUID
	SenderType               string
	HandlingMode             string
	HandlingRevision         int64
	AgentRunHandlingRevision *int64
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

func (s *Service) List(ctx context.Context, params ListParams) (ListResult, error) {
	queue := strings.TrimSpace(params.Queue)
	if queue == "" {
		queue = QueueAll
	}
	if queue != QueueAll && queue != QueueInbound && queue != QueueOutbox {
		return ListResult{}, newValidationError("--queue must be inbound, outbox, or all")
	}
	status := strings.TrimSpace(params.Status)
	if status == "" {
		status = StatusDeadLettered
	}
	if queue == QueueAll || queue == QueueInbound {
		if !validInboundStatus(status) {
			return ListResult{}, newValidationError("--status is not valid for inbound jobs")
		}
	}
	if queue == QueueAll || queue == QueueOutbox {
		if !validOutboxStatus(status) {
			return ListResult{}, newValidationError("--status is not valid for outbox rows")
		}
	}
	errorCode := strings.TrimSpace(params.ErrorCode)
	if errorCode != "" {
		if len(errorCode) > 80 || hasControl(errorCode) {
			return ListResult{}, newValidationError("--error-code must be at most 80 printable characters")
		}
	}
	limit := params.Limit
	if limit == 0 {
		limit = defaultListLimit
	}
	if limit < 1 || limit > maxListLimit {
		return ListResult{}, newValidationError(fmt.Sprintf("--limit must be between 1 and %d", maxListLimit))
	}
	result := ListResult{
		Queue: queue, Status: status, ErrorCode: errorCode, Limit: limit,
		Inbound: make([]InboundItem, 0), Outbox: make([]OutboxItem, 0),
	}
	if queue == QueueAll || queue == QueueInbound {
		items, err := s.listInbound(ctx, status, errorCode, limit)
		if err != nil {
			return ListResult{}, err
		}
		result.Inbound = items
	}
	if queue == QueueAll || queue == QueueOutbox {
		items, err := s.listOutbox(ctx, status, errorCode, limit)
		if err != nil {
			return ListResult{}, err
		}
		result.Outbox = items
	}
	return result, nil
}

func (s *Service) listInbound(ctx context.Context, status, errorCode string, limit int) ([]InboundItem, error) {
	query := `
		SELECT job.id, job.status, job.attempts, job.max_attempts, job.available_at,
			job.last_error_code, job.skip_reason, job.message_id, job.conversation_id,
			conversation.education_unit_id, conversation.handling_mode,
			conversation.handling_revision, job.created_at, job.updated_at
		FROM whatsapp_inbound_jobs AS job
		JOIN conversations AS conversation ON conversation.id = job.conversation_id
		WHERE job.status = ?`
	args := []any{status}
	if errorCode != "" {
		query += ` AND job.last_error_code = ?`
		args = append(args, errorCode)
	}
	query += ` ORDER BY job.created_at DESC, job.id DESC LIMIT ?`
	args = append(args, limit)
	var rows []inboundRow
	if err := s.db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list inbound dead letters: %w", err)
	}
	items := make([]InboundItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, toInboundItem(row))
	}
	return items, nil
}

func (s *Service) listOutbox(ctx context.Context, status, errorCode string, limit int) ([]OutboxItem, error) {
	query := `
		SELECT outbox.id, outbox.status, outbox.attempts, outbox.available_at,
			outbox.last_error AS raw_last_error, outbox.message_id,
			message.conversation_id, conversation.education_unit_id,
			message.sender_type, conversation.handling_mode, conversation.handling_revision,
			run.handling_revision AS agent_run_handling_revision,
			outbox.created_at, outbox.updated_at
		FROM message_outbox AS outbox
		JOIN messages AS message ON message.id = outbox.message_id
		JOIN conversations AS conversation ON conversation.id = message.conversation_id
		LEFT JOIN agent_runs AS run ON run.id = message.agent_run_id
		WHERE outbox.status = ?`
	args := []any{status}
	if errorCode != "" {
		query += ` AND outbox.last_error = ?`
		args = append(args, errorCode)
	}
	query += ` ORDER BY outbox.created_at DESC, outbox.id DESC LIMIT ?`
	args = append(args, limit)
	var rows []outboxRow
	if err := s.db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list outbox dead letters: %w", err)
	}
	items := make([]OutboxItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, toOutboxItem(row))
	}
	return items, nil
}

func (s *Service) Inspect(ctx context.Context, queue string, id uuid.UUID) (Inspection, error) {
	if id == uuid.Nil {
		return Inspection{}, newValidationError("--id must be a non-nil UUID")
	}
	switch strings.TrimSpace(queue) {
	case QueueInbound:
		row, err := s.getInbound(ctx, id)
		if err != nil {
			return Inspection{}, err
		}
		item := toInboundItem(row)
		return Inspection{
			Queue: QueueInbound, Item: item,
			PolicyContext: PolicyContext{
				HandlingMode: row.HandlingMode, HandlingRevision: row.HandlingRevision,
			},
			RequeuePolicy: inboundPolicy(row.Status, row.HandlingMode),
		}, nil
	case QueueOutbox:
		row, err := s.getOutbox(ctx, id)
		if err != nil {
			return Inspection{}, err
		}
		item := toOutboxItem(row)
		code := ""
		if item.LastErrorCode != nil {
			code = *item.LastErrorCode
		}
		return Inspection{
			Queue: QueueOutbox, Item: item,
			PolicyContext: PolicyContext{
				HandlingMode: row.HandlingMode, HandlingRevision: row.HandlingRevision,
				SenderType: &row.SenderType, AgentRunHandlingRevision: row.AgentRunHandlingRevision,
			},
			RequeuePolicy: outboxPolicy(row.Status, code, row.SenderType, row.HandlingMode, row.HandlingRevision, row.AgentRunHandlingRevision),
		}, nil
	default:
		return Inspection{}, newValidationError("--queue must be inbound or outbox")
	}
}

func (s *Service) getInbound(ctx context.Context, id uuid.UUID) (inboundRow, error) {
	var row inboundRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT job.id, job.status, job.attempts, job.max_attempts, job.available_at,
			job.last_error_code, job.skip_reason, job.message_id, job.conversation_id,
			conversation.education_unit_id, conversation.handling_mode,
			conversation.handling_revision, job.created_at, job.updated_at
		FROM whatsapp_inbound_jobs AS job
		JOIN conversations AS conversation ON conversation.id = job.conversation_id
		WHERE job.id = ?`, id).Scan(&row).Error; err != nil {
		return inboundRow{}, fmt.Errorf("load inbound dead letter: %w", err)
	}
	if row.ID == uuid.Nil {
		return inboundRow{}, ErrNotFound
	}
	return row, nil
}

func (s *Service) getOutbox(ctx context.Context, id uuid.UUID) (outboxRow, error) {
	var row outboxRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT outbox.id, outbox.status, outbox.attempts, outbox.available_at,
			outbox.last_error AS raw_last_error, outbox.message_id,
			message.conversation_id, conversation.education_unit_id,
			message.sender_type, conversation.handling_mode, conversation.handling_revision,
			run.handling_revision AS agent_run_handling_revision,
			outbox.created_at, outbox.updated_at
		FROM message_outbox AS outbox
		JOIN messages AS message ON message.id = outbox.message_id
		JOIN conversations AS conversation ON conversation.id = message.conversation_id
		LEFT JOIN agent_runs AS run ON run.id = message.agent_run_id
		WHERE outbox.id = ?`, id).Scan(&row).Error; err != nil {
		return outboxRow{}, fmt.Errorf("load outbox dead letter: %w", err)
	}
	if row.ID == uuid.Nil {
		return outboxRow{}, ErrNotFound
	}
	return row, nil
}

func toInboundItem(row inboundRow) InboundItem {
	return InboundItem{
		ID: row.ID, Status: row.Status, Attempts: row.Attempts, MaxAttempts: row.MaxAttempts,
		AvailableAt: row.AvailableAt, LastErrorCode: normalizeCode(row.LastErrorCode),
		SkipReason: normalizeCode(row.SkipReason), MessageID: row.MessageID,
		ConversationID: row.ConversationID, EducationUnitID: row.EducationUnitID,
		HandlingMode: row.HandlingMode, HandlingRevision: row.HandlingRevision,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func toOutboxItem(row outboxRow) OutboxItem {
	return OutboxItem{
		ID: row.ID, Status: row.Status, Attempts: row.Attempts,
		AvailableAt: row.AvailableAt, LastErrorCode: normalizeCode(row.RawLastError),
		MessageID: row.MessageID, ConversationID: row.ConversationID,
		EducationUnitID: row.EducationUnitID, SenderType: row.SenderType,
		HandlingMode: row.HandlingMode, HandlingRevision: row.HandlingRevision,
		AgentRunHandlingRevision: row.AgentRunHandlingRevision,
		CreatedAt:                row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func (s *Service) Requeue(ctx context.Context, params RequeueParams) (RequeueResult, error) {
	if params.ID == uuid.Nil {
		return RequeueResult{}, newValidationError("--id must be a non-nil UUID")
	}
	actor, err := validateActor(params.Actor)
	if err != nil {
		return RequeueResult{}, err
	}
	reason, err := validateReason(params.Reason)
	if err != nil {
		return RequeueResult{}, err
	}
	switch strings.TrimSpace(params.Queue) {
	case QueueInbound:
		return s.requeueInbound(ctx, params.ID, actor, reason, params.DryRun)
	case QueueOutbox:
		return s.requeueOutbox(ctx, params.ID, actor, reason, params.DryRun)
	default:
		return RequeueResult{}, newValidationError("--queue must be inbound or outbox")
	}
}

func (s *Service) requeueInbound(ctx context.Context, id uuid.UUID, actor, reason string, dryRun bool) (RequeueResult, error) {
	if dryRun {
		row, err := s.getInbound(ctx, id)
		if err != nil {
			return RequeueResult{}, err
		}
		policy := inboundPolicy(row.Status, row.HandlingMode)
		if !policy.Allowed {
			return RequeueResult{}, &PolicyError{Code: policy.Code, Reason: policy.Reason}
		}
		beforeCode := normalizeCode(row.LastErrorCode)
		return RequeueResult{
			Queue: QueueInbound, ID: id, DryRun: true, Requeued: false,
			StatusBefore: row.Status, StatusAfter: row.Status,
			AttemptsBefore: row.Attempts, AttemptsAfter: row.Attempts,
			ErrorCodeBefore: beforeCode, ErrorCodeAfter: beforeCode,
			AuditAction: AuditAction,
		}, nil
	}
	var result RequeueResult
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lookup struct{ ConversationID uuid.UUID }
		if err := tx.Raw(`SELECT conversation_id FROM whatsapp_inbound_jobs WHERE id = ?`, id).Scan(&lookup).Error; err != nil {
			return fmt.Errorf("resolve inbound conversation: %w", err)
		}
		if lookup.ConversationID == uuid.Nil {
			return ErrNotFound
		}
		var locked struct {
			ID               uuid.UUID
			EducationUnitID  *uuid.UUID
			HandlingMode     string
			HandlingRevision int64
		}
		if err := tx.Raw(`
			SELECT id, education_unit_id, handling_mode, handling_revision
			FROM conversations WHERE id = ? FOR UPDATE`, lookup.ConversationID).Scan(&locked).Error; err != nil {
			return fmt.Errorf("lock inbound conversation: %w", err)
		}
		if locked.ID == uuid.Nil {
			return ErrNotFound
		}
		var row inboundRow
		if err := tx.Raw(`
			SELECT id, status, attempts, max_attempts, available_at, last_error_code,
				skip_reason, message_id, conversation_id, created_at, updated_at
			FROM whatsapp_inbound_jobs WHERE id = ? FOR UPDATE`, id).Scan(&row).Error; err != nil {
			return fmt.Errorf("lock inbound dead letter: %w", err)
		}
		if row.ID == uuid.Nil {
			return ErrNotFound
		}
		policy := inboundPolicy(row.Status, locked.HandlingMode)
		if !policy.Allowed {
			return &PolicyError{Code: policy.Code, Reason: policy.Reason}
		}
		updated := tx.Exec(`
			UPDATE whatsapp_inbound_jobs
			SET status = 'queued', attempts = 0,
				available_at = now(), last_error_code = NULL, skip_reason = NULL,
				lease_owner = NULL, lease_expires_at = NULL, agent_run_id = NULL,
				fencing_generation = fencing_generation + 1
			WHERE id = ? AND status = 'dead_lettered'`, id)
		if updated.Error != nil {
			return fmt.Errorf("requeue inbound dead letter: %w", updated.Error)
		}
		if updated.RowsAffected != 1 {
			return ErrNotFound
		}
		messageUpdate := tx.Exec(`UPDATE messages SET status = 'queued' WHERE id = ?`, row.MessageID)
		if messageUpdate.Error != nil {
			return fmt.Errorf("requeue inbound message: %w", messageUpdate.Error)
		}
		if messageUpdate.RowsAffected != 1 {
			return fmt.Errorf("requeue inbound message: message row missing")
		}
		beforeCode := normalizeCode(row.LastErrorCode)
		auditID, err := recordAudit(tx, auditParams{
			ResourceType: "whatsapp_inbound_job", ResourceID: id,
			EducationUnitID: locked.EducationUnitID,
			Queue:           QueueInbound, Actor: actor, Reason: reason,
			PriorStatus: row.Status, PriorAttempts: row.Attempts, PriorErrorCode: beforeCode,
		})
		if err != nil {
			return err
		}
		result = RequeueResult{
			Queue: QueueInbound, ID: id, DryRun: false, Requeued: true,
			StatusBefore: row.Status, StatusAfter: "queued",
			AttemptsBefore: row.Attempts, AttemptsAfter: 0,
			ErrorCodeBefore: beforeCode, ErrorCodeAfter: nil,
			AuditAction: AuditAction, AuditLogID: &auditID,
		}
		return nil
	})
	if err != nil {
		return RequeueResult{}, err
	}
	return result, nil
}

func (s *Service) requeueOutbox(ctx context.Context, id uuid.UUID, actor, reason string, dryRun bool) (RequeueResult, error) {
	if dryRun {
		row, err := s.getOutbox(ctx, id)
		if err != nil {
			return RequeueResult{}, err
		}
		code := ""
		beforeCode := normalizeCode(row.RawLastError)
		if beforeCode != nil {
			code = *beforeCode
		}
		policy := outboxPolicy(row.Status, code, row.SenderType, row.HandlingMode, row.HandlingRevision, row.AgentRunHandlingRevision)
		if !policy.Allowed {
			return RequeueResult{}, &PolicyError{Code: policy.Code, Reason: policy.Reason}
		}
		return RequeueResult{
			Queue: QueueOutbox, ID: id, DryRun: true, Requeued: false,
			StatusBefore: row.Status, StatusAfter: row.Status,
			AttemptsBefore: row.Attempts, AttemptsAfter: row.Attempts,
			ErrorCodeBefore: beforeCode, ErrorCodeAfter: beforeCode,
			AuditAction: AuditAction,
		}, nil
	}
	var result RequeueResult
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lookup struct{ ConversationID uuid.UUID }
		if err := tx.Raw(`
			SELECT message.conversation_id
			FROM message_outbox AS outbox
			JOIN messages AS message ON message.id = outbox.message_id
			WHERE outbox.id = ?`, id).Scan(&lookup).Error; err != nil {
			return fmt.Errorf("resolve outbox conversation: %w", err)
		}
		if lookup.ConversationID == uuid.Nil {
			return ErrNotFound
		}
		var locked struct {
			ID              uuid.UUID
			EducationUnitID *uuid.UUID
		}
		if err := tx.Raw(`SELECT id, education_unit_id FROM conversations WHERE id = ? FOR UPDATE`, lookup.ConversationID).Scan(&locked).Error; err != nil {
			return fmt.Errorf("lock outbox conversation: %w", err)
		}
		if locked.ID == uuid.Nil {
			return ErrNotFound
		}
		var row outboxRow
		if err := tx.Raw(`
			SELECT outbox.id, outbox.status, outbox.attempts, outbox.available_at,
				outbox.last_error AS raw_last_error, outbox.message_id,
				message.conversation_id, conversation.education_unit_id,
				message.sender_type, conversation.handling_mode, conversation.handling_revision,
				run.handling_revision AS agent_run_handling_revision,
				outbox.created_at, outbox.updated_at
			FROM message_outbox AS outbox
			JOIN messages AS message ON message.id = outbox.message_id
			JOIN conversations AS conversation ON conversation.id = message.conversation_id
			LEFT JOIN agent_runs AS run ON run.id = message.agent_run_id
			WHERE outbox.id = ? FOR UPDATE OF outbox`, id).Scan(&row).Error; err != nil {
			return fmt.Errorf("lock outbox dead letter: %w", err)
		}
		if row.ID == uuid.Nil {
			return ErrNotFound
		}
		beforeCode := normalizeCode(row.RawLastError)
		code := ""
		if beforeCode != nil {
			code = *beforeCode
		}
		policy := outboxPolicy(row.Status, code, row.SenderType, row.HandlingMode, row.HandlingRevision, row.AgentRunHandlingRevision)
		if !policy.Allowed {
			return &PolicyError{Code: policy.Code, Reason: policy.Reason}
		}
		updated := tx.Exec(`
			UPDATE message_outbox
			SET status = 'pending', attempts = 0, available_at = now(),
				last_error = NULL, lease_owner = NULL, lease_expires_at = NULL,
				fencing_generation = fencing_generation + 1
			WHERE id = ? AND status = 'dead_lettered'`, id)
		if updated.Error != nil {
			return fmt.Errorf("requeue outbox dead letter: %w", updated.Error)
		}
		if updated.RowsAffected != 1 {
			return ErrNotFound
		}
		messageUpdate := tx.Exec(`UPDATE messages SET status = 'queued' WHERE id = ?`, row.MessageID)
		if messageUpdate.Error != nil {
			return fmt.Errorf("requeue outbox message: %w", messageUpdate.Error)
		}
		if messageUpdate.RowsAffected != 1 {
			return fmt.Errorf("requeue outbox message: message row missing")
		}
		auditID, err := recordAudit(tx, auditParams{
			ResourceType: "message_outbox", ResourceID: id,
			EducationUnitID: locked.EducationUnitID,
			Queue:           QueueOutbox, Actor: actor, Reason: reason,
			PriorStatus: row.Status, PriorAttempts: row.Attempts, PriorErrorCode: beforeCode,
		})
		if err != nil {
			return err
		}
		result = RequeueResult{
			Queue: QueueOutbox, ID: id, DryRun: false, Requeued: true,
			StatusBefore: row.Status, StatusAfter: "pending",
			AttemptsBefore: row.Attempts, AttemptsAfter: 0,
			ErrorCodeBefore: beforeCode, ErrorCodeAfter: nil,
			AuditAction: AuditAction, AuditLogID: &auditID,
		}
		return nil
	})
	if err != nil {
		return RequeueResult{}, err
	}
	return result, nil
}

type auditParams struct {
	ResourceType    string
	ResourceID      uuid.UUID
	EducationUnitID *uuid.UUID
	Queue           string
	Actor           string
	Reason          string
	PriorStatus     string
	PriorAttempts   int
	PriorErrorCode  *string
}

func recordAudit(tx *gorm.DB, params auditParams) (uuid.UUID, error) {
	metadata := map[string]any{
		"queue":          params.Queue,
		"actor":          params.Actor,
		"reason":         params.Reason,
		"prior_status":   params.PriorStatus,
		"prior_attempts": params.PriorAttempts,
	}
	if params.PriorErrorCode != nil {
		metadata["prior_error_code"] = *params.PriorErrorCode
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return uuid.Nil, fmt.Errorf("encode dead-letter audit metadata: %w", err)
	}
	var unit any
	if params.EducationUnitID != nil {
		unit = *params.EducationUnitID
	}
	var auditIDValue string
	if err := tx.Raw(`
		INSERT INTO audit_logs (action, resource_type, resource_id, education_unit_id, metadata)
		VALUES (?, ?, ?, ?, ?::jsonb)
		RETURNING id`,
		AuditAction, params.ResourceType, params.ResourceID.String(), unit, string(encoded),
	).Scan(&auditIDValue).Error; err != nil {
		return uuid.Nil, fmt.Errorf("record dead-letter audit: %w", err)
	}
	auditID, err := uuid.Parse(auditIDValue)
	if err != nil || auditID == uuid.Nil {
		return uuid.Nil, errors.New("record dead-letter audit: invalid audit id")
	}
	return auditID, nil
}
