package conversations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PostgresStore struct {
	db *gorm.DB
}

func NewPostgresStore(db *gorm.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

func (s *PostgresStore) CreateConversation(ctx context.Context, ownerUserID, educationUnitID uuid.UUID, title string) (Conversation, error) {
	var channelIDValue string
	if err := s.db.WithContext(ctx).Raw("SELECT id FROM channels WHERE key = 'web' AND status = 'active'").Scan(&channelIDValue).Error; err != nil {
		return Conversation{}, fmt.Errorf("load web channel: %w", err)
	}
	if channelIDValue == "" {
		return Conversation{}, errors.New("active web channel is not configured")
	}
	channelID, err := uuid.Parse(channelIDValue)
	if err != nil {
		return Conversation{}, fmt.Errorf("parse web channel ID: %w", err)
	}

	var educationUnitExists bool
	if err := s.db.WithContext(ctx).Raw(
		"SELECT EXISTS (SELECT 1 FROM education_units WHERE id = ? AND status = 'active' AND deleted_at IS NULL)",
		educationUnitID,
	).Scan(&educationUnitExists).Error; err != nil {
		return Conversation{}, fmt.Errorf("validate education unit: %w", err)
	}
	if !educationUnitExists {
		return Conversation{}, ErrUnitNotFound
	}

	var conversation Conversation
	err = s.db.WithContext(ctx).Raw(`
		INSERT INTO conversations (channel_id, owner_user_id, education_unit_id, title)
		VALUES (?, ?, ?, ?)
		RETURNING id, owner_user_id, education_unit_id, title, status, last_message_at, created_at, updated_at`, channelID, ownerUserID, educationUnitID, title).
		Scan(&conversation).Error
	if err != nil {
		return Conversation{}, fmt.Errorf("create conversation: %w", err)
	}
	conversation.normalizeTimes()
	return conversation, nil
}

func (s *PostgresStore) GetConversation(ctx context.Context, conversationID, ownerUserID uuid.UUID) (Conversation, error) {
	var conversation Conversation
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, owner_user_id, education_unit_id, title, status, last_message_at, created_at, updated_at
		FROM conversations
		WHERE id = ? AND owner_user_id = ? AND education_unit_id IS NOT NULL`, conversationID, ownerUserID).
		Scan(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, sql.ErrNoRows) || (err == nil && conversation.ID == uuid.Nil) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("load conversation: %w", err)
	}
	conversation.normalizeTimes()
	return conversation, nil
}

func (s *PostgresStore) ListConversations(ctx context.Context, ownerUserID uuid.UUID, allUnits bool, unitIDs []uuid.UUID, unitFilter *uuid.UUID, limit, offset int) ([]Conversation, int64, error) {
	base := func() *gorm.DB {
		query := s.db.WithContext(ctx).Table("conversations").
			Where("owner_user_id = ? AND education_unit_id IS NOT NULL", ownerUserID)
		if unitFilter != nil {
			query = query.Where("education_unit_id = ?", *unitFilter)
		} else if !allUnits {
			query = query.Where("education_unit_id IN ?", unitIDs)
		}
		return query
	}

	var total int64
	if err := base().Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count conversations: %w", err)
	}
	items := make([]Conversation, 0)
	if err := base().
		Select("id, owner_user_id, education_unit_id, title, status, last_message_at, created_at, updated_at").
		Order("COALESCE(last_message_at, created_at) DESC, id DESC").
		Limit(limit).Offset(offset).Scan(&items).Error; err != nil {
		return nil, 0, fmt.Errorf("list conversations: %w", err)
	}
	for index := range items {
		items[index].normalizeTimes()
	}
	return items, total, nil
}

func (s *PostgresStore) ListMessages(ctx context.Context, conversationID uuid.UUID, limit, offset int) ([]Message, int64, error) {
	base := func() *gorm.DB {
		return s.db.WithContext(ctx).Table("messages").Where("conversation_id = ?", conversationID)
	}
	var total int64
	if err := base().Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count messages: %w", err)
	}
	items := make([]Message, 0)
	if err := base().
		Select("id, conversation_id, direction, sender_type, content_type, content, status, metadata, created_at").
		Order("created_at, id").
		Limit(limit).Offset(offset).Scan(&items).Error; err != nil {
		return nil, 0, fmt.Errorf("list messages: %w", err)
	}
	for index := range items {
		items[index].normalizeTimes()
	}
	return items, total, nil
}

func (s *PostgresStore) StartExecution(ctx context.Context, params StartExecutionParams) (Submission, error) {
	var submission Submission
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conversation struct {
			ID              uuid.UUID
			ChannelID       uuid.UUID
			EducationUnitID uuid.UUID
			Status          string
		}
		err := tx.Raw(`
			SELECT id, channel_id, education_unit_id, status
			FROM conversations
			WHERE id = ? AND owner_user_id = ?
			FOR UPDATE`, params.ConversationID, params.OwnerUserID).Scan(&conversation).Error
		if err != nil {
			return fmt.Errorf("lock conversation: %w", err)
		}
		if conversation.ID == uuid.Nil {
			return ErrNotFound
		}
		if conversation.Status != "active" {
			return ErrInvalidTransition
		}
		existing, err := loadExistingExecution(tx, params.ConversationID, conversation.EducationUnitID, params.IdempotencyKey)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.RequestFingerprint != params.RequestFingerprint {
				return ErrIdempotencyKeyReused
			}
			submission.Existing = existing
			return nil
		}
		var retryTrigger struct {
			MessageID uuid.UUID
			Content   string
		}
		if params.RetryOfRunID != nil {
			if err := tx.Raw(`
				SELECT runs.trigger_message_id AS message_id, messages.content
				FROM agent_runs AS runs
				JOIN messages ON messages.id = runs.trigger_message_id
				WHERE runs.id = ? AND runs.conversation_id = ?
				  AND runs.status IN ('failed', 'cancelled', 'timed_out')
				FOR UPDATE OF messages`, *params.RetryOfRunID, params.ConversationID).Scan(&retryTrigger).Error; err != nil {
				return fmt.Errorf("validate retry reference: %w", err)
			}
			if retryTrigger.MessageID == uuid.Nil || retryTrigger.Content != params.Content {
				return ErrInvalidRetryReference
			}
		}

		var active Execution
		if err := tx.Raw(`
			SELECT id, external_run_id, status, failure_code AS error_code,
				started_at, completed_at, created_at
			FROM agent_runs
			WHERE conversation_id = ? AND status IN ('queued', 'running')
			LIMIT 1`, params.ConversationID).Scan(&active).Error; err != nil {
			return fmt.Errorf("load active execution: %w", err)
		}
		if active.ID != uuid.Nil {
			active.ConversationID = params.ConversationID
			active.EducationUnitID = conversation.EducationUnitID
			active.normalizeTimes()
			return &ActiveExecutionError{Execution: active}
		}

		messageID := retryTrigger.MessageID
		if params.RetryOfRunID == nil {
			messageID = uuid.New()
			var messageCreatedAt Message
			if err := tx.Raw(`
				INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content, status)
				VALUES (?, ?, ?, 'inbound', 'contact', ?, 'queued')
				RETURNING id, conversation_id, direction, sender_type, content_type, content, status, created_at`,
				messageID, params.ConversationID, conversation.ChannelID, params.Content,
			).Scan(&messageCreatedAt).Error; err != nil {
				return fmt.Errorf("persist inbound message: %w", err)
			}
			if err := tx.Exec("UPDATE conversations SET last_message_at = ? WHERE id = ?", messageCreatedAt.CreatedAt, params.ConversationID).Error; err != nil {
				return fmt.Errorf("update conversation activity: %w", err)
			}
		} else if err := tx.Exec("UPDATE messages SET status = 'queued' WHERE id = ?", messageID).Error; err != nil {
			return fmt.Errorf("requeue retry input message: %w", err)
		}

		policy, err := json.Marshal(map[string]any{"allowed_tools": allowedTools})
		if err != nil {
			return fmt.Errorf("encode run tool policy: %w", err)
		}
		runID := uuid.New()
		if err := tx.Exec(`
			INSERT INTO agent_runs (
				id, conversation_id, trigger_message_id, request_id, trace_id, status,
				tool_policy, idempotency_key, request_fingerprint, retry_of_run_id
			)
			VALUES (?, ?, ?, ?, ?, 'queued', ?::jsonb, ?, ?, ?)`,
			runID, params.ConversationID, messageID, runID.String(), params.TraceID,
			string(policy), params.IdempotencyKey, params.RequestFingerprint, params.RetryOfRunID,
		).Error; err != nil {
			return fmt.Errorf("persist queued execution: %w", err)
		}
		submission.Pending = &PendingExecution{
			RunID: runID, RequestID: runID.String(), IdempotencyKey: params.IdempotencyKey, TraceID: params.TraceID,
			ConversationID: params.ConversationID, EducationUnitID: conversation.EducationUnitID,
			InputMessageID: messageID, UserMessage: params.Content,
		}
		return nil
	})
	if err != nil {
		return Submission{}, err
	}
	return submission, nil
}

func loadExistingExecution(tx *gorm.DB, conversationID, educationUnitID uuid.UUID, idempotencyKey string) (*ExistingExecution, error) {
	var row struct {
		RunID              uuid.UUID
		ExternalRunID      *string
		Status             string
		FailureCode        *string
		StartedAt          *time.Time
		CompletedAt        *time.Time
		CreatedAt          time.Time
		RequestFingerprint string
	}
	if err := tx.Raw(`
		SELECT id AS run_id, external_run_id, status, failure_code,
			started_at, completed_at, created_at, request_fingerprint
		FROM agent_runs
		WHERE conversation_id = ? AND idempotency_key = ?`, conversationID, idempotencyKey).Scan(&row).Error; err != nil {
		return nil, fmt.Errorf("load existing idempotent execution: %w", err)
	}
	if row.RunID == uuid.Nil {
		return nil, nil
	}
	execution := Execution{
		ID: row.RunID, ConversationID: conversationID, EducationUnitID: educationUnitID,
		ExternalRunID: row.ExternalRunID, Status: row.Status, ErrorCode: row.FailureCode,
		StartedAt: row.StartedAt, CompletedAt: row.CompletedAt, CreatedAt: row.CreatedAt,
	}
	execution.normalizeTimes()
	existing := &ExistingExecution{Execution: execution, RequestFingerprint: row.RequestFingerprint}
	var output Message
	if err := tx.Raw(`
		SELECT id, conversation_id, direction, sender_type, content_type, content, status, metadata, created_at
		FROM messages
		WHERE agent_run_id = ? AND direction = 'outbound'
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, row.RunID).Scan(&output).Error; err != nil {
		return nil, fmt.Errorf("load idempotent execution output: %w", err)
	}
	if output.ID != uuid.Nil {
		output.normalizeTimes()
		existing.AssistantMessage = &output
	}
	return existing, nil
}

func (s *PostgresStore) MarkRunning(ctx context.Context, runID uuid.UUID) error {
	result := s.db.WithContext(ctx).Exec(`
		UPDATE agent_runs SET status = 'running', started_at = now()
		WHERE id = ? AND status = 'queued'`, runID)
	if result.Error != nil {
		return fmt.Errorf("mark execution running: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrInvalidTransition
	}
	return nil
}

func (s *PostgresStore) RecordRuntimeReference(ctx context.Context, runID uuid.UUID, externalRunID, sessionID string) error {
	result := s.db.WithContext(ctx).Exec(`
		UPDATE agent_runs
		SET external_run_id = COALESCE(NULLIF(?, ''), external_run_id),
			session_id = COALESCE(NULLIF(?, ''), session_id)
		WHERE id = ? AND status = 'running'`, externalRunID, sessionID, runID)
	if result.Error != nil {
		return fmt.Errorf("record runtime reference: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrInvalidTransition
	}
	return nil
}

func (s *PostgresStore) CompleteExecution(ctx context.Context, params CompleteExecutionParams) (Message, error) {
	var output Message
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(`
			UPDATE agent_runs
			SET status = 'completed', completed_at = now(), metadata = ?::jsonb
			WHERE id = ? AND status = 'running'`, string(params.Metadata), params.RunID)
		if result.Error != nil {
			return fmt.Errorf("complete execution: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrInvalidTransition
		}

		if err := tx.Raw(`
			INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, status, agent_run_id, metadata)
			SELECT ?, channel_id, 'outbound', 'agent', ?, 'completed', ?, ?::jsonb
			FROM conversations WHERE id = ?
			RETURNING id, conversation_id, direction, sender_type, content_type, content, status, created_at`,
			params.ConversationID, params.Content, params.RunID, string(params.Metadata), params.ConversationID,
		).Scan(&output).Error; err != nil {
			return fmt.Errorf("persist assistant message: %w", err)
		}
		if err := tx.Exec("UPDATE messages SET status = 'completed' WHERE id = ?", params.InputMessageID).Error; err != nil {
			return fmt.Errorf("complete inbound message: %w", err)
		}
		return tx.Exec("UPDATE conversations SET last_message_at = ? WHERE id = ?", output.CreatedAt, params.ConversationID).Error
	})
	if err != nil {
		return Message{}, err
	}
	output.normalizeTimes()
	return output, nil
}

func (s *PostgresStore) FailExecution(ctx context.Context, params FailExecutionParams) error {
	if !IsTerminal(params.Status) {
		return ErrInvalidTransition
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(`
			UPDATE agent_runs
			SET status = ?, failure_code = ?, completed_at = now(), metadata = ?::jsonb
			WHERE id = ? AND status IN ('queued', 'running')`,
			string(params.Status), params.ErrorCode, stringOrEmptyObject(params.Metadata), params.RunID)
		if result.Error != nil {
			return fmt.Errorf("fail execution: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrInvalidTransition
		}
		if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", params.InputMessageID).Error; err != nil {
			return fmt.Errorf("fail inbound message: %w", err)
		}
		if params.PartialContent == "" {
			return nil
		}
		return tx.Exec(`
			INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, status, agent_run_id, metadata)
			SELECT ?, channel_id, 'outbound', 'agent', ?, 'failed', ?, ?::jsonb
			FROM conversations WHERE id = ?`,
			params.ConversationID, params.PartialContent, params.RunID, stringOrEmptyObject(params.Metadata), params.ConversationID,
		).Error
	})
}

func (s *PostgresStore) GetExecution(ctx context.Context, runID, ownerUserID uuid.UUID) (Execution, error) {
	var execution Execution
	err := s.db.WithContext(ctx).Raw(`
		SELECT runs.id, runs.conversation_id, conversations.education_unit_id,
			runs.external_run_id, runs.status, runs.failure_code AS error_code,
			runs.started_at, runs.completed_at, runs.created_at
		FROM agent_runs AS runs
		JOIN conversations ON conversations.id = runs.conversation_id
		WHERE runs.id = ? AND conversations.owner_user_id = ?`, runID, ownerUserID).Scan(&execution).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, sql.ErrNoRows) || (err == nil && execution.ID == uuid.Nil) {
		return Execution{}, ErrNotFound
	}
	if err != nil {
		return Execution{}, fmt.Errorf("load execution: %w", err)
	}
	execution.normalizeTimes()
	return execution, nil
}

func stringOrEmptyObject(value []byte) string {
	if len(value) == 0 {
		return "{}"
	}
	return string(value)
}
