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
	"gorm.io/gorm/clause"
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
		RETURNING id, owner_user_id, education_unit_id, title, status, last_message_at, created_at, updated_at,
			COALESCE(handling_mode, 'ai') AS handling_mode, assigned_user_id, handling_revision`, channelID, ownerUserID, educationUnitID, title).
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
		SELECT id, owner_user_id, education_unit_id, title, status, last_message_at, created_at, updated_at,
			COALESCE(handling_mode, 'ai') AS handling_mode, assigned_user_id, handling_revision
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
		Select("id, owner_user_id, education_unit_id, title, status, last_message_at, created_at, updated_at, COALESCE(handling_mode, 'ai') AS handling_mode, assigned_user_id, handling_revision").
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
	var rows []struct {
		ID             uuid.UUID
		ConversationID uuid.UUID
		Direction      string
		SenderType     string
		ContentType    string
		Content        string
		Status         string
		Metadata       []byte
		CreatedAt      time.Time
		SenderUserID   *uuid.UUID
		SenderDisplay  *string
	}
	if err := s.db.WithContext(ctx).Table("messages AS m").
		Select(`m.id, m.conversation_id, m.direction, m.sender_type, m.content_type, m.content, m.status,
			m.metadata, m.created_at, m.sender_user_id, u.display_name AS sender_display`).
		Joins("LEFT JOIN users AS u ON u.id = m.sender_user_id").
		Where("m.conversation_id = ?", conversationID).
		Order("m.created_at ASC, m.id ASC").
		Limit(limit).Offset(offset).Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("list messages: %w", err)
	}
	items := make([]Message, 0, len(rows))
	for _, row := range rows {
		message := Message{
			ID: row.ID, ConversationID: row.ConversationID, Direction: row.Direction,
			SenderType: row.SenderType, ContentType: row.ContentType, Content: row.Content,
			Status: row.Status, Metadata: row.Metadata, CreatedAt: row.CreatedAt, SenderUserID: row.SenderUserID,
		}
		if row.SenderUserID != nil && row.SenderDisplay != nil {
			message.SenderUser = &UserRef{ID: *row.SenderUserID, DisplayName: *row.SenderDisplay}
		}
		message.normalizeTimes()
		items = append(items, message)
	}
	return items, total, nil
}

func (s *PostgresStore) StartExecution(ctx context.Context, params StartExecutionParams) (Submission, error) {
	var submission Submission
	var humanConflict bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conversation struct {
			ID               uuid.UUID
			ChannelID        uuid.UUID
			EducationUnitID  uuid.UUID
			Status           string
			HandlingMode     string
			HandlingRevision int64
		}
		err := tx.Raw(`
			SELECT id, channel_id, education_unit_id, status,
				COALESCE(handling_mode, 'ai') AS handling_mode, handling_revision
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
		humanExisting, humanConflictFound, err := loadHumanSubmissionEvent(tx, params.ConversationID, params.IdempotencyKey, params.RequestFingerprint)
		if err != nil {
			return err
		}
		if humanConflictFound {
			humanConflict = true
			return nil
		}
		if humanExisting != nil {
			submission.Human = humanExisting
			return nil
		}
		if conversation.HandlingMode == "human" {
			human, conflict, err := persistHumanSubmission(tx, params.ConversationID, conversation.ChannelID, params.Content,
				params.IdempotencyKey, params.RequestFingerprint, params.RetryOfRunID)
			if err != nil {
				return err
			}
			if conflict {
				humanConflict = true
				return nil
			}
			submission.Human = human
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
		leaseExpiresAt := params.LeaseExpiresAt
		if leaseExpiresAt.IsZero() {
			leaseExpiresAt = time.Now().UTC().Add(20 * time.Second)
		}
		if err := tx.Exec(`
			INSERT INTO agent_runs (
				id, conversation_id, trigger_message_id, request_id, trace_id, status,
				tool_policy, idempotency_key, request_fingerprint, retry_of_run_id,
				lease_expires_at, dispatch_state, recovery_state, handling_revision
			)
			VALUES (?, ?, ?, ?, ?, 'queued', ?::jsonb, ?, ?, ?, ?, 'prepared', 'normal', ?)`,
			runID, params.ConversationID, messageID, runID.String(), params.TraceID,
			string(policy), params.IdempotencyKey, params.RequestFingerprint, params.RetryOfRunID, leaseExpiresAt,
			conversation.HandlingRevision,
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
	if humanConflict {
		return Submission{}, ErrHandlingModeConflict
	}
	return submission, nil
}

// SubmitHumanMessage resolves conversation-wide idempotency and persists an
// owner web inbound message while the conversation is in human handling mode.
// The bool reports whether the request was handled; false leaves state
// untouched so the caller can fall back to the AI path.
func (s *PostgresStore) SubmitHumanMessage(ctx context.Context, params HumanSubmitParams) (Submission, bool, error) {
	var submission Submission
	var handled bool
	var humanConflict bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conversation struct {
			ID              uuid.UUID
			ChannelID       uuid.UUID
			EducationUnitID uuid.UUID
			Status          string
			HandlingMode    string
		}
		if err := tx.Raw(`
			SELECT id, channel_id, education_unit_id, status, COALESCE(handling_mode, 'ai') AS handling_mode
			FROM conversations
			WHERE id = ? AND owner_user_id = ?
			FOR UPDATE`, params.ConversationID, params.OwnerUserID).Scan(&conversation).Error; err != nil {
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
			handled = true
			return nil
		}
		humanExisting, conflict, err := loadHumanSubmissionEvent(tx, params.ConversationID, params.IdempotencyKey, params.RequestFingerprint)
		if err != nil {
			return err
		}
		if conflict {
			humanConflict = true
			handled = true
			return nil
		}
		if humanExisting != nil {
			submission.Human = humanExisting
			handled = true
			return nil
		}
		if conversation.HandlingMode != "human" {
			return nil
		}
		handled = true
		result, conflict, err := persistHumanSubmission(tx, params.ConversationID, conversation.ChannelID, params.Content,
			params.IdempotencyKey, params.RequestFingerprint, params.RetryOfRunID)
		if err != nil {
			return err
		}
		if conflict {
			humanConflict = true
			return nil
		}
		submission.Human = result
		return nil
	})
	if err != nil {
		return Submission{}, false, err
	}
	if humanConflict {
		return Submission{}, handled, ErrHandlingModeConflict
	}
	return submission, handled, nil
}

func loadHumanSubmissionEvent(tx *gorm.DB, conversationID uuid.UUID, idempotencyKey, fingerprint string) (*HumanSubmission, bool, error) {
	var existing struct {
		Fingerprint string
		Payload     []byte
	}
	if err := tx.Raw(`
		SELECT request_fingerprint AS fingerprint, payload
		FROM conversation_events
		WHERE conversation_id = ? AND event_type = 'human_inbound'
		  AND actor_user_id IS NULL AND idempotency_key = ?`,
		conversationID, idempotencyKey).Scan(&existing).Error; err != nil {
		return nil, false, fmt.Errorf("load human inbound idempotency record: %w", err)
	}
	if existing.Fingerprint == "" {
		return nil, false, nil
	}
	if existing.Fingerprint != fingerprint {
		return nil, false, ErrIdempotencyKeyReused
	}
	var payload struct {
		ConversationID uuid.UUID `json:"conversation_id"`
		MessageID      uuid.UUID `json:"message_id"`
		CreatedAt      time.Time `json:"created_at"`
		Conflict       bool      `json:"conflict"`
	}
	if err := json.Unmarshal(existing.Payload, &payload); err != nil {
		return nil, false, fmt.Errorf("decode human inbound event: %w", err)
	}
	if payload.Conflict {
		return nil, true, nil
	}
	submission := &HumanSubmission{ConversationID: payload.ConversationID, MessageID: payload.MessageID, CreatedAt: payload.CreatedAt, Existing: true}
	submission.normalizeTimes()
	return submission, false, nil
}

// persistHumanSubmission reports conflict separately from error so the caller
// commits the persisted inbound message before returning HANDLING_MODE_CONFLICT.
func persistHumanSubmission(tx *gorm.DB, conversationID, channelID uuid.UUID, content, idempotencyKey, fingerprint string, retryOfRunID *uuid.UUID) (*HumanSubmission, bool, error) {
	existing, conflict, err := loadHumanSubmissionEvent(tx, conversationID, idempotencyKey, fingerprint)
	if err != nil {
		return nil, false, err
	}
	if existing != nil || conflict {
		return existing, conflict, nil
	}
	var message struct {
		ID        uuid.UUID
		CreatedAt time.Time
	}
	status := "received"
	if err := tx.Raw(`
		INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content, status)
		VALUES (?, ?, ?, 'inbound', 'contact', ?, ?)
		RETURNING id, created_at`, uuid.New(), conversationID, channelID, content, status).Scan(&message).Error; err != nil {
		return nil, false, fmt.Errorf("persist human inbound message: %w", err)
	}
	if err := tx.Exec("UPDATE conversations SET last_message_at = ? WHERE id = ?", message.CreatedAt, conversationID).Error; err != nil {
		return nil, false, fmt.Errorf("update conversation activity: %w", err)
	}
	conflict = retryOfRunID != nil
	payload, _ := json.Marshal(map[string]any{
		"conversation_id": conversationID, "message_id": message.ID,
		"created_at": message.CreatedAt, "conflict": conflict,
	})
	if err := tx.Exec(`
		INSERT INTO conversation_events (conversation_id, event_type, payload, idempotency_key, request_fingerprint)
		VALUES (?, 'human_inbound', ?::jsonb, ?, ?)`,
		conversationID, string(payload), idempotencyKey, fingerprint).Error; err != nil {
		return nil, false, fmt.Errorf("record human inbound event: %w", err)
	}
	if conflict {
		return nil, true, nil
	}
	submission := &HumanSubmission{ConversationID: conversationID, MessageID: message.ID, CreatedAt: message.CreatedAt}
	submission.normalizeTimes()
	return submission, false, nil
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

func (s *PostgresStore) ClaimRunning(ctx context.Context, params ClaimRunningParams) (RunLease, error) {
	var lease RunLease
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock order is conversation row first everywhere: resolve the immutable
		// conversation id without locking, lock the conversation, then the run.
		var claimed struct {
			ConversationID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT conversation_id FROM agent_runs WHERE id = ?`, params.RunID).Scan(&claimed).Error; err != nil {
			return fmt.Errorf("resolve execution conversation for claim: %w", err)
		}
		conversationID := claimed.ConversationID
		if conversationID == uuid.Nil {
			return ErrLeaseLost
		}
		var conversation struct {
			ID               uuid.UUID
			HandlingMode     string
			HandlingRevision int64
		}
		if err := tx.Raw(`
			SELECT id, COALESCE(handling_mode, 'ai') AS handling_mode, handling_revision
			FROM conversations WHERE id = ? FOR UPDATE`, conversationID).Scan(&conversation).Error; err != nil {
			return fmt.Errorf("lock conversation for claim: %w", err)
		}
		if conversation.ID == uuid.Nil {
			return ErrLeaseLost
		}
		var run struct {
			ConversationID   uuid.UUID
			Status           string
			HandlingRevision int64
			LeaseOwner       *string
		}
		if err := tx.Raw(`
			SELECT conversation_id, status, handling_revision, lease_owner
			FROM agent_runs WHERE id = ? FOR UPDATE`, params.RunID).Scan(&run).Error; err != nil {
			return fmt.Errorf("lock execution for claim: %w", err)
		}
		if run.Status == "" || run.Status != "queued" || run.LeaseOwner != nil {
			return ErrLeaseLost
		}
		if conversation.HandlingMode != "ai" || run.HandlingRevision != conversation.HandlingRevision {
			if err := tx.Exec(`
				UPDATE agent_runs
				SET status = 'cancelled', failure_code = 'HANDLING_TAKEOVER', completed_at = now(),
					dispatch_state = 'closed', recovery_state = 'normal',
					lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
				WHERE id = ? AND status = 'queued'`, params.RunID).Error; err != nil {
				return fmt.Errorf("fence queued execution: %w", err)
			}
			return ErrHandlingFenced
		}
		var generation int64
		if err := tx.Raw(`
			UPDATE agent_runs
			SET status = 'running', started_at = COALESCE(started_at, now()),
				lease_owner = ?, lease_expires_at = ?, heartbeat_at = now(),
				runtime_deadline_at = ?, fencing_generation = fencing_generation + 1,
				dispatch_state = 'dispatched', recovery_state = 'normal'
			WHERE id = ? AND status = 'queued' AND lease_owner IS NULL
			RETURNING fencing_generation`, params.OwnerID, params.LeaseExpiresAt, params.Deadline, params.RunID).
			Scan(&generation).Error; err != nil {
			return fmt.Errorf("claim execution ownership: %w", err)
		}
		if generation == 0 {
			return ErrLeaseLost
		}
		lease = RunLease{
			RunID: params.RunID, OwnerID: params.OwnerID, Generation: generation,
			ExpiresAt: params.LeaseExpiresAt, Deadline: params.Deadline,
		}
		return nil
	})
	if err != nil {
		return RunLease{}, err
	}
	return lease, nil
}

func (s *PostgresStore) RenewLease(ctx context.Context, runID uuid.UUID, generation int64, ownerID string, expiresAt time.Time) error {
	result := s.db.WithContext(ctx).Exec(`
		UPDATE agent_runs
		SET lease_expires_at = ?, heartbeat_at = now()
		WHERE id = ? AND status = 'running' AND fencing_generation = ? AND lease_owner = ?`,
		expiresAt, runID, generation, ownerID)
	if result.Error != nil {
		return fmt.Errorf("renew execution lease: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (s *PostgresStore) ReleaseExecutionLease(ctx context.Context, runID uuid.UUID, generation int64, ownerID string) error {
	result := s.db.WithContext(ctx).Exec(`
		UPDATE agent_runs
		SET lease_expires_at = now(), recovery_state = 'lease_expired'
		WHERE id = ? AND status IN ('queued', 'running')
		  AND fencing_generation = ? AND lease_owner = ?`,
		runID, generation, ownerID)
	if result.Error != nil {
		return fmt.Errorf("release execution lease: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (s *PostgresStore) RecordRuntimeReference(ctx context.Context, runID uuid.UUID, generation int64, ownerID, externalRunID, sessionID string) error {
	result := s.db.WithContext(ctx).Exec(`
		UPDATE agent_runs
		SET external_run_id = COALESCE(NULLIF(?, ''), external_run_id),
			session_id = COALESCE(NULLIF(?, ''), session_id),
			dispatch_state = 'accepted'
		WHERE id = ? AND status = 'running' AND fencing_generation = ? AND lease_owner = ?`,
		externalRunID, sessionID, runID, generation, ownerID)
	if result.Error != nil {
		return fmt.Errorf("record runtime reference: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (s *PostgresStore) AppendRunEvent(ctx context.Context, params AppendRunEventParams) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(`
			UPDATE agent_runs SET heartbeat_at = now()
			WHERE id = ? AND status = 'running' AND fencing_generation = ? AND lease_owner = ?`,
			params.RunID, params.FencingGeneration, params.OwnerID)
		if result.Error != nil {
			return fmt.Errorf("validate execution event ownership: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		payload := stringOrEmptyObject(params.Payload)
		if err := tx.Exec(`
			INSERT INTO agent_run_events (run_id, sequence, event_type, payload, fencing_generation)
			VALUES (?, ?, ?, ?::jsonb, ?)
			ON CONFLICT (run_id, sequence) DO NOTHING`,
			params.RunID, params.Sequence, params.EventType, payload, params.FencingGeneration).Error; err != nil {
			return fmt.Errorf("append execution event: %w", err)
		}
		return nil
	})
}

func (s *PostgresStore) CompleteExecution(ctx context.Context, params CompleteExecutionParams) (Message, error) {
	var output Message
	fenced := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conversation struct {
			HandlingMode     string
			HandlingRevision int64
		}
		if err := tx.Raw(`
			SELECT COALESCE(handling_mode, 'ai') AS handling_mode, handling_revision
			FROM conversations WHERE id = ? FOR UPDATE`, params.ConversationID).Scan(&conversation).Error; err != nil {
			return fmt.Errorf("lock conversation for completion: %w", err)
		}
		if conversation.HandlingMode == "" {
			return ErrNotFound
		}
		var run struct {
			Status            string
			HandlingRevision  int64
			FencingGeneration int64
			LeaseOwner        *string
		}
		if err := tx.Raw(`
			SELECT status, handling_revision, fencing_generation, lease_owner
			FROM agent_runs WHERE id = ? AND conversation_id = ? FOR UPDATE`,
			params.RunID, params.ConversationID).Scan(&run).Error; err != nil {
			return fmt.Errorf("lock execution for completion: %w", err)
		}
		if run.Status == "" || run.Status != "running" || run.FencingGeneration != params.FencingGeneration ||
			run.LeaseOwner == nil || *run.LeaseOwner != params.OwnerID {
			return ErrLeaseLost
		}
		if conversation.HandlingMode != "ai" || run.HandlingRevision != conversation.HandlingRevision {
			if err := tx.Exec(`
				UPDATE agent_runs
				SET status = 'cancelled', failure_code = 'HANDLING_TAKEOVER', completed_at = now(),
					dispatch_state = 'closed', recovery_state = 'normal',
					lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
				WHERE id = ? AND status = 'running'`, params.RunID).Error; err != nil {
				return fmt.Errorf("fence execution completion: %w", err)
			}
			if err := settleFencedInbound(tx, params.RunID, params.InputMessageID); err != nil {
				return err
			}
			fenced = true
			return nil
		}
		result := tx.Exec(`
			UPDATE agent_runs
			SET status = 'completed', completed_at = now(), metadata = ?::jsonb,
				external_run_id = COALESCE(NULLIF(?, ''), external_run_id),
				session_id = COALESCE(NULLIF(?, ''), session_id),
				dispatch_state = 'closed', recovery_state = 'normal',
				lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
			WHERE id = ? AND status = 'running' AND fencing_generation = ? AND lease_owner = ?`,
			string(params.Metadata), params.ExternalRunID, params.SessionID,
			params.RunID, params.FencingGeneration, params.OwnerID)
		if result.Error != nil {
			return fmt.Errorf("complete execution: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}

		var channel struct {
			Type           string
			ContactAddress *string
		}
		if err := tx.Raw(`
			SELECT channels.type, contacts.provider_address AS contact_address
			FROM conversations
			JOIN channels ON channels.id = conversations.channel_id
			LEFT JOIN contacts ON contacts.id = conversations.contact_id
			WHERE conversations.id = ?`, params.ConversationID).Scan(&channel).Error; err != nil {
			return fmt.Errorf("load conversation channel: %w", err)
		}
		if channel.Type == "" {
			return fmt.Errorf("load conversation channel: conversation not found")
		}
		if channel.Type == "whatsapp" {
			if channel.ContactAddress == nil || *channel.ContactAddress == "" {
				return fmt.Errorf("persist assistant message: whatsapp contact address is missing")
			}
			if err := tx.Raw(`
				INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, status, agent_run_id, metadata)
				SELECT ?, channel_id, 'outbound', 'agent', ?, 'queued', ?, ?::jsonb
				FROM conversations WHERE id = ?
				RETURNING id, conversation_id, direction, sender_type, content_type, content, status, created_at`,
				params.ConversationID, params.Content, params.RunID, string(params.Metadata), params.ConversationID,
			).Scan(&output).Error; err != nil {
				return fmt.Errorf("persist assistant message: %w", err)
			}
			idempotencyKey := "whatsapp-outbound:" + params.RunID.String()
			if len(idempotencyKey) > 255 {
				return fmt.Errorf("persist whatsapp outbox: idempotency key exceeds limit")
			}
			if err := tx.Exec(`
				INSERT INTO message_outbox (message_id, idempotency_key, payload, status)
				VALUES (?, ?, jsonb_build_object('recipient', CAST(? AS text), 'text', CAST(? AS text)), 'pending')
				ON CONFLICT (message_id) DO NOTHING`,
				output.ID, idempotencyKey, *channel.ContactAddress, params.Content,
			).Error; err != nil {
				return fmt.Errorf("persist whatsapp outbox: %w", err)
			}
			if err := tx.Exec(`
				UPDATE whatsapp_inbound_jobs
				SET status = 'succeeded', lease_owner = NULL, lease_expires_at = NULL, last_error_code = NULL
				WHERE agent_run_id = ? AND status IN ('queued', 'leased')`, params.RunID).Error; err != nil {
				return fmt.Errorf("complete whatsapp inbound job: %w", err)
			}
		} else {
			if err := tx.Raw(`
				INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, status, agent_run_id, metadata)
				SELECT ?, channel_id, 'outbound', 'agent', ?, 'completed', ?, ?::jsonb
				FROM conversations WHERE id = ?
				RETURNING id, conversation_id, direction, sender_type, content_type, content, status, created_at`,
				params.ConversationID, params.Content, params.RunID, string(params.Metadata), params.ConversationID,
			).Scan(&output).Error; err != nil {
				return fmt.Errorf("persist assistant message: %w", err)
			}
		}
		if err := tx.Exec("UPDATE messages SET status = 'completed' WHERE id = ?", params.InputMessageID).Error; err != nil {
			return fmt.Errorf("complete inbound message: %w", err)
		}
		if err := tx.Exec("UPDATE conversations SET last_message_at = ? WHERE id = ?", output.CreatedAt, params.ConversationID).Error; err != nil {
			return err
		}
		if params.RecoveryAction != nil {
			return insertRecoveryAction(tx, *params.RecoveryAction)
		}
		return nil
	})
	if err != nil {
		return Message{}, err
	}
	if fenced {
		return Message{}, ErrHandlingFenced
	}
	output.normalizeTimes()
	return output, nil
}

func (s *PostgresStore) FailExecution(ctx context.Context, params FailExecutionParams) error {
	if !IsTerminal(params.Status) {
		return ErrInvalidTransition
	}
	fenced := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conversation struct {
			HandlingMode     string
			HandlingRevision int64
		}
		if err := tx.Raw(`
			SELECT COALESCE(handling_mode, 'ai') AS handling_mode, handling_revision
			FROM conversations WHERE id = ? FOR UPDATE`, params.ConversationID).Scan(&conversation).Error; err != nil {
			return fmt.Errorf("lock conversation for failure: %w", err)
		}
		var run struct {
			Status            string
			HandlingRevision  int64
			FencingGeneration int64
			LeaseOwner        *string
		}
		if err := tx.Raw(`
			SELECT status, handling_revision, fencing_generation, lease_owner
			FROM agent_runs WHERE id = ? AND conversation_id = ? FOR UPDATE`,
			params.RunID, params.ConversationID).Scan(&run).Error; err != nil {
			return fmt.Errorf("lock execution for failure: %w", err)
		}
		if run.Status == "" || (run.Status != "queued" && run.Status != "running") ||
			run.FencingGeneration != params.FencingGeneration || run.LeaseOwner == nil || *run.LeaseOwner != params.OwnerID {
			return ErrLeaseLost
		}
		status := string(params.Status)
		errorCode := params.ErrorCode
		partial := params.PartialContent
		if conversation.HandlingMode != "ai" || run.HandlingRevision != conversation.HandlingRevision {
			status = string(ExecutionCancelled)
			errorCode = "HANDLING_TAKEOVER"
			partial = ""
			fenced = true
			params.Status = ExecutionCancelled
			params.ErrorCode = "HANDLING_TAKEOVER"
			params.PartialContent = ""
		}
		result := tx.Exec(`
			UPDATE agent_runs
			SET status = ?, failure_code = ?, completed_at = now(), metadata = ?::jsonb,
				external_run_id = COALESCE(NULLIF(?, ''), external_run_id),
				session_id = COALESCE(NULLIF(?, ''), session_id),
				dispatch_state = 'closed', recovery_state = 'normal',
				lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
			WHERE id = ? AND status IN ('queued', 'running')
			  AND fencing_generation = ? AND lease_owner = ?`,
			status, errorCode, stringOrEmptyObject(params.Metadata),
			params.ExternalRunID, params.SessionID, params.RunID,
			params.FencingGeneration, params.OwnerID)
		if result.Error != nil {
			return fmt.Errorf("fail execution: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		if params.InputMessageID != uuid.Nil {
			if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", params.InputMessageID).Error; err != nil {
				return fmt.Errorf("fail inbound message: %w", err)
			}
		}
		if fenced {
			if err := cancelInboundJobForFencedRun(tx, params.RunID); err != nil {
				return err
			}
		}
		if partial == "" {
			if params.RecoveryAction != nil {
				return insertRecoveryAction(tx, *params.RecoveryAction)
			}
			return nil
		}
		var createdAt time.Time
		if err := tx.Raw(`
			INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, status, agent_run_id, metadata)
			SELECT ?, channel_id, 'outbound', 'agent', ?, 'failed', ?, ?::jsonb
			FROM conversations WHERE id = ?
			RETURNING created_at`,
			params.ConversationID, partial, params.RunID, stringOrEmptyObject(params.Metadata), params.ConversationID,
		).Scan(&createdAt).Error; err != nil {
			return fmt.Errorf("persist partial assistant message: %w", err)
		}
		if err := tx.Exec("UPDATE conversations SET last_message_at = ? WHERE id = ?", createdAt, params.ConversationID).Error; err != nil {
			return err
		}
		if params.RecoveryAction != nil {
			return insertRecoveryAction(tx, *params.RecoveryAction)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if fenced {
		return ErrHandlingFenced
	}
	return nil
}

func (s *PostgresStore) ClaimExpiredRuns(ctx context.Context, params ClaimExpiredParams) ([]RecoveryRun, error) {
	if params.Limit <= 0 {
		params.Limit = 20
	}
	if params.LeaseExpiresAt.IsZero() {
		params.LeaseExpiresAt = time.Now().UTC().Add(20 * time.Second)
	}
	claimed := make([]RecoveryRun, 0)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Conversation-row-first: discover candidate conversations, lock them in
		// stable order, then mutate their runs/messages/inbound jobs.
		var candidateConversations []string
		if err := tx.Raw(`
			SELECT c.id
			FROM conversations AS c
			WHERE EXISTS (
				SELECT 1 FROM agent_runs AS runs
				WHERE runs.conversation_id = c.id AND runs.status IN ('queued', 'running')
				  AND (
				    COALESCE(c.handling_mode, 'ai') <> 'ai' OR runs.handling_revision <> c.handling_revision
				    OR (runs.lease_expires_at IS NOT NULL AND runs.lease_expires_at <= now()
				        AND runs.recovery_state <> 'manual')
				  )
			)
			ORDER BY c.id`).Scan(&candidateConversations).Error; err != nil {
			return fmt.Errorf("select recovery conversations: %w", err)
		}
		for _, idValue := range candidateConversations {
			id, err := uuid.Parse(idValue)
			if err != nil {
				return fmt.Errorf("parse recovery conversation id: %w", err)
			}
			var locked struct {
				ID uuid.UUID
			}
			if err := tx.Raw(`SELECT id FROM conversations WHERE id = ? FOR UPDATE`, id).Scan(&locked).Error; err != nil {
				return fmt.Errorf("lock recovery conversation: %w", err)
			}
		}
		if err := tx.Exec(`
			WITH fenced AS (
				UPDATE agent_runs AS runs
				SET status = 'cancelled', failure_code = 'HANDLING_TAKEOVER', completed_at = now(),
					dispatch_state = 'closed', recovery_state = 'normal',
					lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
				FROM conversations AS c
				WHERE c.id = runs.conversation_id
				  AND runs.status IN ('queued', 'running')
				  AND (COALESCE(c.handling_mode, 'ai') <> 'ai' OR runs.handling_revision <> c.handling_revision)
				RETURNING runs.id, runs.trigger_message_id
			), failed_messages AS (
				UPDATE messages SET status = 'failed'
				WHERE id IN (
					SELECT trigger_message_id FROM fenced
					WHERE trigger_message_id IS NOT NULL
					  AND trigger_message_id <> '00000000-0000-0000-0000-000000000000'::uuid
				)
			), cancelled_jobs AS (
				UPDATE whatsapp_inbound_jobs
				SET status = 'cancelled', last_error_code = 'HANDLING_TAKEOVER',
					lease_owner = NULL, lease_expires_at = NULL
				WHERE agent_run_id IN (SELECT id FROM fenced) AND status IN ('queued', 'leased')
			)
			SELECT count(*) FROM fenced`).Error; err != nil {
			return fmt.Errorf("fence expired executions: %w", err)
		}
		var candidates []struct {
			ID     uuid.UUID
			Status string
		}
		if err := tx.Table("agent_runs AS runs").
			Select("runs.id, runs.status").
			Joins("JOIN conversations AS c ON c.id = runs.conversation_id").
			Where("runs.status IN ?", []string{"queued", "running"}).
			Where("COALESCE(c.handling_mode, 'ai') = 'ai' AND runs.handling_revision = c.handling_revision").
			Where("runs.lease_expires_at IS NOT NULL AND runs.lease_expires_at <= now()").
			Where("runs.recovery_state <> 'manual'").
			Order("runs.lease_expires_at, runs.id").
			Limit(params.Limit).
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Scan(&candidates).Error; err != nil {
			return fmt.Errorf("select expired executions: %w", err)
		}
		for _, candidate := range candidates {
			var run RecoveryRun
			if err := tx.Raw(`
				UPDATE agent_runs
				SET lease_owner = ?, lease_expires_at = ?, heartbeat_at = now(),
					fencing_generation = fencing_generation + 1,
					recovery_state = 'reclaiming', recovery_attempts = recovery_attempts + 1
				WHERE id = ? AND status IN ('queued', 'running')
				  AND lease_expires_at IS NOT NULL AND lease_expires_at <= now()
				  AND recovery_state <> 'manual'
				RETURNING id, conversation_id,
					COALESCE(trigger_message_id, '00000000-0000-0000-0000-000000000000'::uuid) AS input_message_id,
					request_id, status,
					fencing_generation, lease_owner, external_run_id, session_id, runtime_deadline_at,
					recovery_attempts`,
				params.OwnerID, params.LeaseExpiresAt, candidate.ID,
			).Scan(&run).Error; err != nil {
				return fmt.Errorf("claim expired execution: %w", err)
			}
			if run.ID == uuid.Nil {
				continue
			}
			if err := tx.Raw(`
				SELECT COALESCE(string_agg(payload ->> 'content_delta', '' ORDER BY sequence), '')
				FROM agent_run_events
				WHERE run_id = ? AND event_type = 'message.delta'`, candidate.ID,
			).Scan(&run.PartialContent).Error; err != nil {
				return fmt.Errorf("load durable execution prefix: %w", err)
			}
			claimed = append(claimed, run)
			if err := insertRecoveryAction(tx, RecoveryActionParams{
				RunID: run.ID, FencingGeneration: run.FencingGeneration, OwnerID: params.OwnerID,
				Action: "claim", ObservedState: string(run.Status), Outcome: "claimed",
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for index := range claimed {
		if claimed[index].RuntimeDeadlineAt != nil {
			normalized := claimed[index].RuntimeDeadlineAt.UTC()
			claimed[index].RuntimeDeadlineAt = &normalized
		}
	}
	return claimed, nil
}

func (s *PostgresStore) ScheduleRecoveryRetry(ctx context.Context, runID uuid.UUID, generation int64, ownerID string, expiresAt time.Time, action RecoveryActionParams) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var claimed struct {
			ConversationID uuid.UUID
		}
		if err := tx.Raw(`SELECT conversation_id FROM agent_runs WHERE id = ?`, runID).Scan(&claimed).Error; err != nil {
			return fmt.Errorf("resolve recovery conversation: %w", err)
		}
		conversationID := claimed.ConversationID
		if conversationID == uuid.Nil {
			return ErrLeaseLost
		}
		var locked struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`SELECT id FROM conversations WHERE id = ? FOR UPDATE`, conversationID).Scan(&locked).Error; err != nil {
			return fmt.Errorf("lock recovery conversation: %w", err)
		}
		if locked.ID == uuid.Nil {
			return ErrLeaseLost
		}
		result := tx.Exec(`
			UPDATE agent_runs AS runs
			SET lease_expires_at = ?, heartbeat_at = now(), recovery_state = 'awaiting_runtime'
			FROM conversations AS c
			WHERE c.id = runs.conversation_id
			  AND runs.id = ? AND runs.status IN ('queued', 'running')
			  AND runs.fencing_generation = ? AND runs.lease_owner = ?
			  AND COALESCE(c.handling_mode, 'ai') = 'ai' AND runs.handling_revision = c.handling_revision`,
			expiresAt, runID, generation, ownerID)
		if result.Error != nil {
			return fmt.Errorf("schedule recovery retry: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return insertRecoveryAction(tx, action)
	})
}

func (s *PostgresStore) MarkRecoveryManual(ctx context.Context, action RecoveryActionParams) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(`
			UPDATE agent_runs SET recovery_state = 'manual'
			WHERE id = ? AND status IN ('queued', 'running')
			  AND fencing_generation = ? AND lease_owner = ?`,
			action.RunID, action.FencingGeneration, action.OwnerID)
		if result.Error != nil {
			return fmt.Errorf("mark recovery manual: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrLeaseLost
		}
		return insertRecoveryAction(tx, action)
	})
}

func (s *PostgresStore) RecordRecoveryAction(ctx context.Context, params RecoveryActionParams) error {
	return insertRecoveryAction(s.db.WithContext(ctx), params)
}

func insertRecoveryAction(tx *gorm.DB, params RecoveryActionParams) error {
	details := stringOrEmptyObject(params.Details)
	if err := tx.Exec(`
		INSERT INTO agent_run_recovery_log
			(run_id, fencing_generation, worker_id, action, observed_state, outcome, details)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?::jsonb)
		ON CONFLICT (run_id, fencing_generation, action, outcome) DO NOTHING`,
		params.RunID, params.FencingGeneration, params.OwnerID, params.Action,
		params.ObservedState, params.Outcome, details,
	).Error; err != nil {
		return fmt.Errorf("record recovery action: %w", err)
	}
	return nil
}

func settleFencedInbound(tx *gorm.DB, runID, inputMessageID uuid.UUID) error {
	if inputMessageID != uuid.Nil {
		if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", inputMessageID).Error; err != nil {
			return fmt.Errorf("fail fenced inbound message: %w", err)
		}
	}
	return cancelInboundJobForFencedRun(tx, runID)
}

func cancelInboundJobForFencedRun(tx *gorm.DB, runID uuid.UUID) error {
	if err := tx.Exec(`
		UPDATE whatsapp_inbound_jobs
		SET status = 'cancelled', last_error_code = 'HANDLING_TAKEOVER',
			lease_owner = NULL, lease_expires_at = NULL
		WHERE agent_run_id = ? AND status IN ('queued', 'leased')`, runID).Error; err != nil {
		return fmt.Errorf("cancel fenced inbound job: %w", err)
	}
	return nil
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
