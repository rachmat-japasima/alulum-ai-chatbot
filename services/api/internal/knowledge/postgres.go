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
		OwnerUserID        uuid.UUID
		EducationUnitID    uuid.UUID
		ConversationStatus string
		ExecutionStatus    string
		ToolPolicy         []byte
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT runs.id AS run_id, runs.conversation_id, conversations.owner_user_id,
			conversations.education_unit_id, conversations.status AS conversation_status,
			runs.status AS execution_status, runs.tool_policy
		FROM agent_runs AS runs
		JOIN conversations ON conversations.id = runs.conversation_id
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
	if row.EducationUnitID == uuid.Nil || row.OwnerUserID == uuid.Nil {
		return ExecutionContext{}, ErrRunNotFound
	}
	var policy struct {
		AllowedTools []string `json:"allowed_tools"`
	}
	if err := json.Unmarshal(row.ToolPolicy, &policy); err != nil {
		return ExecutionContext{}, fmt.Errorf("decode run tool policy: %w", err)
	}
	return ExecutionContext{
		RunID: row.RunID, ConversationID: row.ConversationID, OwnerUserID: row.OwnerUserID,
		EducationUnitID: row.EducationUnitID, ConversationStatus: row.ConversationStatus,
		ExecutionStatus: row.ExecutionStatus, AllowedTools: policy.AllowedTools,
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
		  AND (versions.valid_from IS NULL OR versions.valid_from <= CURRENT_DATE)
		  AND (versions.valid_until IS NULL OR versions.valid_until >= CURRENT_DATE)
		  AND length(trim(chunks.content)) > 0
		  AND chunks.search_vector @@ search_query.value
		ORDER BY score DESC, versions.published_at DESC, chunks.sequence ASC
		LIMIT ?`, query, educationUnitID, limit).Scan(&results).Error
	if err != nil {
		return nil, fmt.Errorf("search published knowledge: %w", err)
	}
	return results, nil
}
