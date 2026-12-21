package knowledge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PostgresStore struct {
	db *gorm.DB
}

func NewPostgresStore(db *gorm.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

func (s *PostgresStore) LoadExecutionContext(ctx context.Context, requestID string) (ExecutionContext, error) {
	var row struct {
		RunID              uuid.UUID
		ConversationID     uuid.UUID
		OwnerUserID        *uuid.UUID
		EducationUnitID    *uuid.UUID
		ContactID          *uuid.UUID
		ChannelKey         string
		ChannelType        string
		ChannelProvider    string
		ConversationStatus string
		ExecutionStatus    string
		ToolPolicy         []byte
		RunMetadata        []byte
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT runs.id AS run_id, runs.conversation_id, conversations.owner_user_id,
			conversations.education_unit_id, conversations.contact_id,
			channels.key AS channel_key, channels.type AS channel_type, channels.provider AS channel_provider,
			conversations.status AS conversation_status,
			runs.status AS execution_status, runs.tool_policy, runs.metadata AS run_metadata
		FROM agent_runs AS runs
		JOIN conversations ON conversations.id = runs.conversation_id
		JOIN channels ON channels.id = conversations.channel_id
		JOIN messages AS trigger_message
		  ON trigger_message.id = runs.trigger_message_id
		 AND trigger_message.conversation_id = runs.conversation_id
		WHERE runs.request_id = ?`, requestID).Scan(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, sql.ErrNoRows) || (err == nil && row.RunID == uuid.Nil) {
		return ExecutionContext{}, ErrRunNotFound
	}
	if err != nil {
		return ExecutionContext{}, fmt.Errorf("load execution context: %w", err)
	}
	var policy struct {
		AllowedTools []string `json:"allowed_tools"`
	}
	if err := json.Unmarshal(row.ToolPolicy, &policy); err != nil {
		return ExecutionContext{}, fmt.Errorf("decode run tool policy: %w", err)
	}
	return ExecutionContext{
		RunID: row.RunID, ConversationID: row.ConversationID, OwnerUserID: row.OwnerUserID,
		EducationUnitID: row.EducationUnitID, ContactID: row.ContactID,
		ChannelKey: row.ChannelKey, ChannelType: row.ChannelType, ChannelProvider: row.ChannelProvider,
		ConversationStatus: row.ConversationStatus,
		ExecutionStatus:    row.ExecutionStatus, AllowedTools: policy.AllowedTools,
		RunMetadata: append(json.RawMessage(nil), row.RunMetadata...),
	}, nil
}

func (s *PostgresStore) SearchPublishedChunks(ctx context.Context, educationUnitID uuid.UUID, query string, limit int) ([]Result, error) {
	results := make([]Result, 0, limit)
	err := s.db.WithContext(ctx).Raw(`
		WITH search_query AS (
			SELECT websearch_to_tsquery('simple', ?) AS value
		)
		SELECT chunks.id AS chunk_id,
			documents.id AS document_id,
			documents.title,
			left(chunks.content, 1200) AS content,
			ts_rank_cd(chunks.search_vector, search_query.value) AS score,
			documents.education_unit_id
		FROM knowledge_chunks AS chunks
		JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		CROSS JOIN search_query
		WHERE documents.education_unit_id = ?
		  AND documents.status = 'published'
		  AND documents.archived_at IS NULL
		  AND length(trim(documents.title)) > 0
		  AND versions.status = 'published'
		  AND versions.published_at IS NOT NULL
		  AND (NULLIF(current_setting('alulum.knowledge_as_of', true), '') IS NULL
			OR versions.published_at < ((`+knowledgeAsOfDateSQL+` + 1)::timestamp AT TIME ZONE 'UTC'))
		  AND (versions.valid_from IS NULL OR versions.valid_from <= `+knowledgeAsOfDateSQL+`)
		  AND (versions.valid_until IS NULL OR versions.valid_until >= `+knowledgeAsOfDateSQL+`)
		  AND length(trim(chunks.content)) > 0
		  AND chunks.search_vector @@ search_query.value
		ORDER BY score DESC, versions.published_at DESC, chunks.sequence ASC
		LIMIT ?`, query, educationUnitID, limit).Scan(&results).Error
	if err != nil {
		return nil, fmt.Errorf("search published knowledge: %w", err)
	}
	return results, nil
}

func (s *PostgresStore) SearchPublishedChunksAllUnits(ctx context.Context, query string, limit int) ([]Result, error) {
	results := make([]Result, 0, limit)
	err := s.db.WithContext(ctx).Raw(`
		WITH search_query AS (
			SELECT websearch_to_tsquery('simple', ?) AS value
		)
		SELECT chunks.id AS chunk_id,
			documents.id AS document_id,
			documents.title,
			left(chunks.content, 1200) AS content,
			ts_rank_cd(chunks.search_vector, search_query.value) AS score,
			documents.education_unit_id
		FROM knowledge_chunks AS chunks
		JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		CROSS JOIN search_query
		WHERE documents.status = 'published'
		  AND documents.education_unit_id IS NOT NULL
		  AND documents.archived_at IS NULL
		  AND length(trim(documents.title)) > 0
		  AND versions.status = 'published'
		  AND versions.published_at IS NOT NULL
		  AND (NULLIF(current_setting('alulum.knowledge_as_of', true), '') IS NULL
			OR versions.published_at < ((`+knowledgeAsOfDateSQL+` + 1)::timestamp AT TIME ZONE 'UTC'))
		  AND (versions.valid_from IS NULL OR versions.valid_from <= `+knowledgeAsOfDateSQL+`)
		  AND (versions.valid_until IS NULL OR versions.valid_until >= `+knowledgeAsOfDateSQL+`)
		  AND length(trim(chunks.content)) > 0
		  AND chunks.search_vector @@ search_query.value
		ORDER BY score DESC, versions.published_at DESC, chunks.sequence ASC
		LIMIT ?`, query, limit).Scan(&results).Error
	if err != nil {
		return nil, fmt.Errorf("search published knowledge across units: %w", err)
	}
	return results, nil
}
