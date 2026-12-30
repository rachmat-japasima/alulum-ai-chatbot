package knowledge

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"gorm.io/gorm"
)

// knowledgeAsOfDateSQL resolves the retrieval as-of date. Runtime requests
// leave the GUC unset and keep CURRENT_DATE; the evaluation harness sets it on
// its isolated scratch connection only.
const knowledgeAsOfDateSQL = `COALESCE(NULLIF(current_setting('alulum.knowledge_as_of', true), ''), CURRENT_DATE::text)::date`

const knowledgeEligibilityPredicates = `
	documents.status = 'published'
	AND documents.archived_at IS NULL
	AND length(trim(documents.title)) > 0
	AND versions.status = 'published'
	AND versions.published_at IS NOT NULL
	AND (NULLIF(current_setting('alulum.knowledge_as_of', true), '') IS NULL
		OR versions.published_at < ((` + knowledgeAsOfDateSQL + ` + 1)::timestamp AT TIME ZONE 'UTC'))
	AND (versions.valid_from IS NULL OR versions.valid_from <= ` + knowledgeAsOfDateSQL + `)
	AND (versions.valid_until IS NULL OR versions.valid_until >= ` + knowledgeAsOfDateSQL + `)
	AND length(trim(chunks.content)) > 0`

// knowledgeVectorCurrentHashPredicate is vector-only: embeddings exists only
// in vector candidate queries. It rejects stale vectors after in-place chunk
// edits until the embedding worker revalidates the content hash.
const knowledgeVectorCurrentHashPredicate = `
	AND embeddings.content_sha256 = encode(sha256(convert_to(chunks.content, 'UTF8')), 'hex')`

const knowledgeScopePredicate = `
	AND documents.education_unit_id IS NOT NULL
	AND (?::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR documents.education_unit_id = ?::uuid)`

const knowledgeJoins = `
	FROM knowledge_chunks AS chunks
	JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
	JOIN knowledge_documents AS documents ON documents.id = versions.document_id`

func scopeUUID(unitID *uuid.UUID) uuid.UUID {
	if unitID == nil {
		return uuid.Nil
	}
	return *unitID
}

func (s *PostgresStore) ActiveEmbeddingProfiles(ctx context.Context) ([]embedding.Profile, error) {
	return loadActiveEmbeddingProfiles(ctx, s.db)
}

func (s *PostgresStore) SearchPublishedChunksRanked(ctx context.Context, unitID *uuid.UUID, query string, limit int) ([]ftsCandidate, error) {
	unit := scopeUUID(unitID)
	rows := make([]ftsCandidate, 0, limit)
	err := s.db.WithContext(ctx).Raw(`
		WITH search_query AS (
			SELECT websearch_to_tsquery('simple', ?) AS value
		)
		SELECT chunks.id AS chunk_id, documents.id AS document_id, documents.title,
			left(chunks.content, 1200) AS content,
			ts_rank_cd(chunks.search_vector, search_query.value) AS score,
			documents.education_unit_id, versions.published_at, chunks.sequence
		`+knowledgeJoins+`
		CROSS JOIN search_query
		WHERE `+knowledgeEligibilityPredicates+kDuplicateScope+`
			AND chunks.search_vector @@ search_query.value
		ORDER BY score DESC, versions.published_at DESC, chunks.sequence ASC, chunks.id ASC
		LIMIT ?`, query, unit, unit, limit).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("search published knowledge ranked: %w", err)
	}
	return rows, nil
}

func profileUUIDLiteral(profileID string) (string, error) {
	parsed, err := uuid.Parse(profileID)
	if err != nil || parsed == uuid.Nil {
		return "", &embedding.ProviderError{Code: embedding.CodeInvalidProfile}
	}
	return parsed.String(), nil
}

func (s *PostgresStore) SearchPublishedChunkVectors(ctx context.Context, unitID *uuid.UUID, profile embedding.Profile, queryVector []float32, limit int) ([]vectorCandidate, error) {
	literal, err := embedding.VectorLiteral(queryVector)
	if err != nil {
		return nil, err
	}
	profileLiteral, err := profileUUIDLiteral(profile.ID)
	if err != nil {
		return nil, err
	}
	unit := scopeUUID(unitID)
	maxDistance := normalizeProfileFloor(profile)
	var floor any
	if maxDistance != nil {
		floor = *maxDistance
	}
	rows := make([]vectorCandidate, 0, limit)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SET LOCAL hnsw.ef_search = ` + fmt.Sprintf("%d", hnswEFSearch)).Error; err != nil {
			return err
		}
		// The profile UUID is embedded as a validated literal so PostgreSQL
		// can prove the partial HNSW index predicate for the pinned profile.
		query := fmt.Sprintf(`
			WITH vector_query AS (
				SELECT ?::vector AS value
			)
			SELECT embeddings.chunk_id, embeddings.embedding <=> vector_query.value AS distance,
				versions.published_at, chunks.sequence
			FROM knowledge_chunk_embeddings AS embeddings
			JOIN knowledge_chunks AS chunks ON chunks.id = embeddings.chunk_id
			JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
			JOIN knowledge_documents AS documents ON documents.id = versions.document_id
			CROSS JOIN vector_query
			WHERE embeddings.embedding_config_id = '%s'::uuid
			  AND %s%s%s
			  AND (?::double precision IS NULL OR embeddings.embedding <=> vector_query.value <= ?::double precision)
			ORDER BY embeddings.embedding <=> vector_query.value ASC
			LIMIT ?`, profileLiteral, knowledgeEligibilityPredicates, kDuplicateScope, knowledgeVectorCurrentHashPredicate)
		return tx.Raw(query, literal, unit, unit, floor, floor, limit).Scan(&rows).Error
	})
	if err != nil {
		return nil, fmt.Errorf("search published knowledge vectors: %w", err)
	}
	return rows, nil
}

func (s *PostgresStore) FetchPublishedChunksByIDs(ctx context.Context, unitID *uuid.UUID, chunkIDs []uuid.UUID) ([]Result, error) {
	if len(chunkIDs) == 0 {
		return []Result{}, nil
	}
	unit := scopeUUID(unitID)
	rows := make([]Result, 0, len(chunkIDs))
	err := s.db.WithContext(ctx).Raw(`
		SELECT chunks.id AS chunk_id, documents.id AS document_id, documents.title,
			left(chunks.content, 1200) AS content, 0::double precision AS score,
			documents.education_unit_id
		`+knowledgeJoins+`
		WHERE chunks.id IN ?
		  AND `+knowledgeEligibilityPredicates+kDuplicateScope,
		chunkIDs, unit, unit).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("load fused knowledge chunks: %w", err)
	}
	return rows, nil
}

const kDuplicateScope = knowledgeScopePredicate

// ExplainVectorQuery returns the PostgreSQL plan for the profile-pinned vector
// candidate query. Tests use it to prove the profile partial HNSW index is
// selected; runtime retrieval always uses SearchPublishedChunkVectors.
func (s *PostgresStore) ExplainVectorQuery(ctx context.Context, unitID *uuid.UUID, profile embedding.Profile, queryVector []float32, limit int) (string, error) {
	literal, err := embedding.VectorLiteral(queryVector)
	if err != nil {
		return "", err
	}
	profileLiteral, err := profileUUIDLiteral(profile.ID)
	if err != nil {
		return "", err
	}
	unit := scopeUUID(unitID)
	maxDistance := normalizeProfileFloor(profile)
	var floor any
	if maxDistance != nil {
		floor = *maxDistance
	}
	var plan string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SET LOCAL enable_seqscan = off`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`SET LOCAL hnsw.ef_search = ` + fmt.Sprintf("%d", hnswEFSearch)).Error; err != nil {
			return err
		}
		query := fmt.Sprintf(`
			EXPLAIN (FORMAT TEXT)
			WITH vector_query AS (SELECT ?::vector AS value)
			SELECT embeddings.chunk_id, embeddings.embedding <=> vector_query.value AS distance,
				versions.published_at, chunks.sequence
			FROM knowledge_chunk_embeddings AS embeddings
			JOIN knowledge_chunks AS chunks ON chunks.id = embeddings.chunk_id
			JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
			JOIN knowledge_documents AS documents ON documents.id = versions.document_id
			CROSS JOIN vector_query
			WHERE embeddings.embedding_config_id = '%s'::uuid
			  AND %s%s%s
			  AND (?::double precision IS NULL OR embeddings.embedding <=> vector_query.value <= ?::double precision)
			ORDER BY embeddings.embedding <=> vector_query.value ASC
			LIMIT ?`, profileLiteral, knowledgeEligibilityPredicates, kDuplicateScope, knowledgeVectorCurrentHashPredicate)
		rows, err := tx.Raw(query, literal, unit, unit, floor, floor, limit).Rows()
		if err != nil {
			return err
		}
		defer rows.Close()
		var builder strings.Builder
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				return err
			}
			builder.WriteString(line)
			builder.WriteByte('\n')
		}
		if err := rows.Err(); err != nil {
			return err
		}
		plan = builder.String()
		return nil
	})
	if err != nil {
		return "", err
	}
	return plan, nil
}

var _ HybridStore = (*PostgresStore)(nil)
