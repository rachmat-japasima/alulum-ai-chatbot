package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"gorm.io/gorm"
)

var (
	ErrEmbeddingJobStale       = errors.New("knowledge embedding job is stale")
	ErrEmbeddingProfileMissing = errors.New("embedding profile not found")
	ErrEmbeddingProfileRetired = errors.New("embedding profile is retired")
)

type embeddingJobRow struct {
	JobID             uuid.UUID
	ChunkID           uuid.UUID
	ConfigID          uuid.UUID
	ContentSHA256     string
	State             string
	Attempts          int
	MaxAttempts       int
	LeaseOwner        *string
	FencingGeneration int64
}

type embeddingSourceRow struct {
	Content        string
	Title          string
	VersionStatus  string
	DocumentStatus string
	ArchivedAt     *time.Time
	PublishedAt    *time.Time
	ConfigStatus   string
	UnitID         *uuid.UUID
}

func (r *PostgresIntakeRepository) embeddingMaxAttemptsValue() int {
	if r.embeddingMaxAttempts >= 1 && r.embeddingMaxAttempts <= EmbeddingMaxAttemptsLimit {
		return r.embeddingMaxAttempts
	}
	return EmbeddingMaxAttemptsLimit
}

func (r *PostgresIntakeRepository) ConfigureEmbeddingMaxAttempts(attempts int) {
	if attempts >= 1 && attempts <= EmbeddingMaxAttemptsLimit {
		r.embeddingMaxAttempts = attempts
	}
}

func loadEmbeddingProfile(ctx context.Context, db *gorm.DB, profileID uuid.UUID) (embeddingProfileRow, error) {
	var row embeddingProfileRow
	if !validEmbeddingProfileID(profileID) {
		return embeddingProfileRow{}, ErrEmbeddingProfileMissing
	}
	result := db.WithContext(ctx).Raw(`
		SELECT id, provider, model, dimension, role, status, adapter_version, settings
		FROM embedding_configs
		WHERE id = ?`, profileID).Scan(&row)
	if result.Error != nil {
		return embeddingProfileRow{}, result.Error
	}
	if row.ID == uuid.Nil {
		return embeddingProfileRow{}, ErrEmbeddingProfileMissing
	}
	return row, nil
}

func loadActiveEmbeddingProfiles(ctx context.Context, db *gorm.DB) ([]embedding.Profile, error) {
	var rows []embeddingProfileRow
	if err := db.WithContext(ctx).Raw(`
		SELECT id, provider, model, dimension, role, status, adapter_version, settings
		FROM embedding_configs
		WHERE status = 'active' AND role IN ('primary', 'fallback')
		ORDER BY CASE role WHEN 'primary' THEN 0 ELSE 1 END, id`).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load active embedding profiles: %w", err)
	}
	profiles := make([]embedding.Profile, 0, len(rows))
	for _, row := range rows {
		profile, err := decodeEmbeddingProfileRow(row)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

func (r *PostgresIntakeRepository) ActiveEmbeddingProfiles(ctx context.Context) ([]embedding.Profile, error) {
	return loadActiveEmbeddingProfiles(ctx, r.db)
}

func enqueueEmbeddingJobsForChunk(tx *gorm.DB, chunkID uuid.UUID, content string, maxAttempts int) error {
	if maxAttempts < 1 || maxAttempts > EmbeddingMaxAttemptsLimit {
		maxAttempts = EmbeddingMaxAttemptsLimit
	}
	digest := sha256Hex([]byte(content))
	if err := tx.Exec(`
		INSERT INTO knowledge_embedding_jobs (chunk_id, embedding_config_id, content_sha256, max_attempts)
		SELECT ?, id, ?, ?
		FROM embedding_configs
		WHERE status = 'active' AND role IN ('primary', 'fallback')
		ON CONFLICT DO NOTHING`, chunkID, digest, maxAttempts).Error; err != nil {
		return fmt.Errorf("enqueue embedding jobs: %w", err)
	}
	return nil
}

func (r *PostgresIntakeRepository) ClaimEmbeddingJobs(ctx context.Context, input ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
	if strings.TrimSpace(input.LeaseOwner) == "" || strings.TrimSpace(input.LeaseOwner) != input.LeaseOwner {
		return nil, errors.New("embedding worker lease owner is invalid")
	}
	if input.Limit < 1 || input.Limit > 1000 {
		return nil, errors.New("embedding claim limit must be between 1 and 1000")
	}
	if input.LeaseFor <= 0 {
		return nil, errors.New("embedding lease duration must be positive")
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	expires := now.Add(input.LeaseFor)
	var profileID any
	if input.ProfileID != nil {
		profileID = *input.ProfileID
	}
	var rows []struct {
		JobID             uuid.UUID
		ChunkID           uuid.UUID
		ContentSHA256     string
		Attempts          int
		MaxAttempts       int
		LeaseOwner        string
		LeaseExpiresAt    time.Time
		FencingGeneration int64
		ConfigID          uuid.UUID
		Provider          string
		Model             string
		Dimension         int
		Role              string
		AdapterVersion    string
		Settings          []byte
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A lease that expired after its final allowed attempt can never be
		// claimed again; finish it as failed so it does not stay leased.
		if err := tx.Exec(`
			UPDATE knowledge_embedding_jobs
			SET state = 'failed', lease_owner = NULL, lease_expires_at = NULL,
				finished_at = $1, last_error_code = COALESCE(last_error_code, 'EMBEDDING_LEASE_EXPIRED')
			WHERE state = 'leased' AND lease_expires_at <= $1
			  AND attempts >= max_attempts
			  AND ($2::uuid IS NULL OR embedding_config_id = $2::uuid)`, now, profileID).Error; err != nil {
			return fmt.Errorf("expire knowledge embedding jobs: %w", err)
		}
		return tx.Raw(`
			WITH target AS (
				SELECT jobs.embedding_config_id
				FROM knowledge_embedding_jobs AS jobs
				JOIN embedding_configs AS config ON config.id = jobs.embedding_config_id
				WHERE (jobs.state = 'queued' OR (jobs.state = 'leased' AND jobs.lease_expires_at <= $1))
				  AND jobs.available_at <= $2
				  AND jobs.attempts < jobs.max_attempts
				  AND config.status <> 'retired'
				  AND ($3::uuid IS NULL OR jobs.embedding_config_id = $3::uuid)
				ORDER BY jobs.available_at, jobs.id
				LIMIT 1
			), candidates AS (
				SELECT jobs.id
				FROM knowledge_embedding_jobs AS jobs
				JOIN embedding_configs AS config ON config.id = jobs.embedding_config_id
				WHERE jobs.embedding_config_id = (SELECT embedding_config_id FROM target)
				  AND (jobs.state = 'queued' OR (jobs.state = 'leased' AND jobs.lease_expires_at <= $1))
				  AND jobs.available_at <= $2
				  AND jobs.attempts < jobs.max_attempts
				  AND config.status <> 'retired'
				ORDER BY jobs.available_at, jobs.id
				FOR UPDATE OF jobs SKIP LOCKED
				LIMIT $6
			), claimed AS (
				UPDATE knowledge_embedding_jobs AS jobs
				SET state = 'leased', attempts = attempts + 1, lease_owner = $4,
					lease_expires_at = $5, fencing_generation = fencing_generation + 1
				FROM candidates
				WHERE jobs.id = candidates.id
				RETURNING jobs.*
			)
			SELECT claimed.id AS job_id, claimed.chunk_id, claimed.content_sha256,
				claimed.attempts, claimed.max_attempts, claimed.lease_owner,
				claimed.lease_expires_at, claimed.fencing_generation,
				config.id AS config_id, config.provider, config.model, config.dimension,
				config.role, config.adapter_version, config.settings
			FROM claimed
			JOIN embedding_configs AS config ON config.id = claimed.embedding_config_id
			ORDER BY claimed.available_at, claimed.id`,
			now, now, profileID, input.LeaseOwner, expires, input.Limit).Scan(&rows).Error
	})
	if err != nil {
		return nil, fmt.Errorf("claim knowledge embedding jobs: %w", err)
	}
	leases := make([]EmbeddingJobLease, 0, len(rows))
	for _, row := range rows {
		profile, err := decodeEmbeddingProfileRow(embeddingProfileRow{
			ID: row.ConfigID, Provider: row.Provider, Model: row.Model,
			Dimension: row.Dimension, Role: row.Role, AdapterVersion: row.AdapterVersion,
			Settings: row.Settings,
		})
		if err != nil {
			return nil, err
		}
		leases = append(leases, EmbeddingJobLease{
			JobID: row.JobID, ChunkID: row.ChunkID, Profile: profile,
			ContentSHA256: row.ContentSHA256, Attempts: row.Attempts,
			MaxAttempts: row.MaxAttempts, LeaseOwner: row.LeaseOwner,
			LeaseExpiresAt: row.LeaseExpiresAt, FencingGeneration: row.FencingGeneration,
		})
	}
	return leases, nil
}

func lockEmbeddingJob(tx *gorm.DB, jobID uuid.UUID) (embeddingJobRow, error) {
	var row embeddingJobRow
	if err := tx.Raw(`
		SELECT id AS job_id, chunk_id, embedding_config_id AS config_id, content_sha256,
			state, attempts, max_attempts, lease_owner, fencing_generation
		FROM knowledge_embedding_jobs
		WHERE id = ? FOR UPDATE`, jobID).Scan(&row).Error; err != nil {
		return embeddingJobRow{}, err
	}
	if row.JobID == uuid.Nil {
		return embeddingJobRow{}, leaseLost(nil)
	}
	return row, nil
}

func verifyFencedEmbeddingLease(job embeddingJobRow, owner string, generation int64) error {
	if job.State != "leased" || job.LeaseOwner == nil || *job.LeaseOwner != owner ||
		job.FencingGeneration != generation {
		return leaseLost(nil)
	}
	return nil
}

func loadEmbeddingSource(tx *gorm.DB, chunkID, profileID uuid.UUID) (embeddingSourceRow, bool, error) {
	var row embeddingSourceRow
	result := tx.Raw(`
		SELECT chunks.content, documents.title, versions.status AS version_status,
			documents.status AS document_status, documents.archived_at,
			versions.published_at, config.status AS config_status,
			documents.education_unit_id AS unit_id
		FROM knowledge_chunks AS chunks
		JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		CROSS JOIN embedding_configs AS config
		WHERE chunks.id = ? AND config.id = ?`, chunkID, profileID).Scan(&row)
	if result.Error != nil {
		return embeddingSourceRow{}, false, result.Error
	}
	if result.RowsAffected == 0 {
		return embeddingSourceRow{}, false, nil
	}
	return row, true, nil
}

func embeddingSourceIndexable(source embeddingSourceRow, expectedHash string) bool {
	// Validity-window dates are ignored while indexing so future-valid
	// published versions are ready when they become valid. Retrieval always
	// enforces the current validity window.
	return source.VersionStatus == "published" &&
		source.DocumentStatus == "published" &&
		source.ArchivedAt == nil &&
		source.PublishedAt != nil &&
		source.UnitID != nil && *source.UnitID != uuid.Nil &&
		source.ConfigStatus != "retired" &&
		strings.TrimSpace(source.Title) != "" &&
		strings.TrimSpace(source.Content) != "" &&
		sha256Hex([]byte(source.Content)) == expectedHash
}

func cancelEmbeddingJob(tx *gorm.DB, jobID uuid.UUID, code string) error {
	if err := tx.Exec(`
		UPDATE knowledge_embedding_jobs
		SET state = 'cancelled', lease_owner = NULL, lease_expires_at = NULL,
			finished_at = now(), last_error_code = ?
		WHERE id = ?`, code, jobID).Error; err != nil {
		return err
	}
	return nil
}

func (r *PostgresIntakeRepository) PrepareEmbeddingJob(ctx context.Context, lease EmbeddingJobLease) (EmbeddingJobWork, error) {
	var work EmbeddingJobWork
	stale := false
	var staleCode string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, err := lockEmbeddingJob(tx, lease.JobID)
		if err != nil {
			return err
		}
		if err := verifyFencedEmbeddingLease(job, lease.LeaseOwner, lease.FencingGeneration); err != nil {
			return err
		}
		source, found, err := loadEmbeddingSource(tx, job.ChunkID, job.ConfigID)
		if err != nil {
			return err
		}
		if !found || !embeddingSourceIndexable(source, strings.TrimSpace(job.ContentSHA256)) {
			stale = true
			staleCode = "EMBEDDING_STALE_SOURCE"
			return cancelEmbeddingJob(tx, job.JobID, staleCode)
		}
		lease.ChunkID = job.ChunkID
		lease.ContentSHA256 = strings.TrimSpace(job.ContentSHA256)
		work = EmbeddingJobWork{Lease: lease, Content: source.Content}
		return nil
	})
	if err != nil {
		return EmbeddingJobWork{}, err
	}
	if stale {
		return EmbeddingJobWork{}, fmt.Errorf("%w: %s", ErrEmbeddingJobStale, staleCode)
	}
	return work, nil
}

func (r *PostgresIntakeRepository) CompleteEmbeddingJob(ctx context.Context, input EmbeddingSuccessInput) error {
	vector, err := embedding.ValidateVector(input.Vector)
	if err != nil {
		return err
	}
	literal, err := embedding.VectorLiteral(vector)
	if err != nil {
		return err
	}
	stale := false
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, err := lockEmbeddingJob(tx, input.JobID)
		if err != nil {
			return err
		}
		if err := verifyFencedEmbeddingLease(job, input.LeaseOwner, input.FencingGeneration); err != nil {
			return err
		}
		source, found, err := loadEmbeddingSource(tx, job.ChunkID, job.ConfigID)
		if err != nil {
			return err
		}
		expectedHash := strings.TrimSpace(job.ContentSHA256)
		if !found || !embeddingSourceIndexable(source, expectedHash) {
			stale = true
			return cancelEmbeddingJob(tx, job.JobID, "EMBEDDING_STALE_SOURCE")
		}
		if err := tx.Exec(`
			INSERT INTO knowledge_chunk_embeddings (chunk_id, embedding_config_id, embedding, content_sha256)
			VALUES (?, ?, ?::vector, ?)
			ON CONFLICT (chunk_id, embedding_config_id) DO UPDATE
			SET embedding = EXCLUDED.embedding, content_sha256 = EXCLUDED.content_sha256`,
			job.ChunkID, job.ConfigID, literal, expectedHash).Error; err != nil {
			return fmt.Errorf("store knowledge chunk embedding: %w", err)
		}
		if err := tx.Exec(`
			UPDATE knowledge_embedding_jobs
			SET state = 'succeeded', lease_owner = NULL, lease_expires_at = NULL,
				finished_at = now(), last_error_code = NULL
			WHERE id = ?`, job.JobID).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if stale {
		return ErrEmbeddingJobStale
	}
	return nil
}

func (r *PostgresIntakeRepository) FailEmbeddingJob(ctx context.Context, input EmbeddingFailureInput) error {
	code := strings.TrimSpace(input.FailureCode)
	if code == "" {
		code = "EMBEDDING_INTERNAL"
	}
	if len(code) > 80 {
		code = code[:80]
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, err := lockEmbeddingJob(tx, input.JobID)
		if err != nil {
			return err
		}
		if err := verifyFencedEmbeddingLease(job, input.LeaseOwner, input.FencingGeneration); err != nil {
			return err
		}
		if input.Retryable && job.Attempts < job.MaxAttempts {
			availableAt := now.Add(embeddingRetryDelay(job.Attempts))
			return tx.Exec(`
				UPDATE knowledge_embedding_jobs
				SET state = 'queued', available_at = ?, lease_owner = NULL, lease_expires_at = NULL,
					finished_at = NULL, last_error_code = ?
				WHERE id = ?`, availableAt, code, job.JobID).Error
		}
		return tx.Exec(`
			UPDATE knowledge_embedding_jobs
			SET state = 'failed', lease_owner = NULL, lease_expires_at = NULL,
				finished_at = ?, last_error_code = ?
			WHERE id = ?`, now, code, job.JobID).Error
	})
}

func (r *PostgresIntakeRepository) ReleaseEmbeddingJob(ctx context.Context, input EmbeddingReleaseInput) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, err := lockEmbeddingJob(tx, input.JobID)
		if err != nil {
			return err
		}
		if err := verifyFencedEmbeddingLease(job, input.LeaseOwner, input.FencingGeneration); err != nil {
			return err
		}
		return tx.Exec(`
			UPDATE knowledge_embedding_jobs
			SET state = 'queued', attempts = GREATEST(attempts - 1, 0), available_at = now(),
				lease_owner = NULL, lease_expires_at = NULL, finished_at = NULL,
				last_error_code = NULL, fencing_generation = fencing_generation + 1
			WHERE id = ?`, job.JobID).Error
	})
}

const embeddingEligibleChunkSQL = `
	knowledge_chunks AS chunks JOIN knowledge_document_versions AS versions ON versions.id = chunks.version_id
	JOIN knowledge_documents AS documents ON documents.id = versions.document_id
	WHERE versions.status = 'published'
	  AND documents.status = 'published'
	  AND documents.archived_at IS NULL
	  AND length(trim(documents.title)) > 0
	  AND documents.education_unit_id IS NOT NULL
	  AND versions.published_at IS NOT NULL
	  AND length(trim(chunks.content)) > 0`

func embeddingPendingFilterSQL() string {
	return `
		NOT EXISTS (
			SELECT 1 FROM knowledge_chunk_embeddings AS existing
			WHERE existing.chunk_id = chunks.id
			  AND existing.embedding_config_id = $1::uuid
			  AND existing.content_sha256 = encode(sha256(convert_to(chunks.content, 'UTF8')), 'hex')
		)
		AND NOT EXISTS (
			SELECT 1 FROM knowledge_embedding_jobs AS existing_jobs
			WHERE existing_jobs.chunk_id = chunks.id
			  AND existing_jobs.embedding_config_id = $1::uuid
			  AND existing_jobs.state IN ('queued', 'leased')
		)`
}

func (r *PostgresIntakeRepository) loadUsableEmbeddingProfile(ctx context.Context, db *gorm.DB, profileID uuid.UUID) (embeddingProfileRow, error) {
	row, err := loadEmbeddingProfile(ctx, db, profileID)
	if err != nil {
		return embeddingProfileRow{}, err
	}
	if row.Status == "retired" {
		return embeddingProfileRow{}, ErrEmbeddingProfileRetired
	}
	return row, nil
}

type embeddingBackfillCounts struct {
	EligibleChunks  int
	ExistingVectors int
	ActiveJobs      int
	PendingChunks   int
	EstimatedTokens int64
}

func loadEmbeddingBackfillCounts(ctx context.Context, db *gorm.DB, profileID uuid.UUID) (embeddingBackfillCounts, error) {
	var counts embeddingBackfillCounts
	err := db.WithContext(ctx).Raw(`
		WITH eligible AS (
			SELECT chunks.id, chunks.content,
				encode(sha256(convert_to(chunks.content, 'UTF8')), 'hex') AS content_sha256
			FROM `+embeddingEligibleChunkSQL+`
		), pending AS (
			SELECT eligible.*
			FROM eligible
			WHERE NOT EXISTS (
				SELECT 1 FROM knowledge_chunk_embeddings AS existing
				WHERE existing.chunk_id = eligible.id
				  AND existing.embedding_config_id = $1::uuid
				  AND existing.content_sha256 = eligible.content_sha256
			) AND NOT EXISTS (
				SELECT 1 FROM knowledge_embedding_jobs AS existing_jobs
				WHERE existing_jobs.chunk_id = eligible.id
				  AND existing_jobs.embedding_config_id = $1::uuid
				  AND existing_jobs.state IN ('queued', 'leased')
			)
		), active AS (
			SELECT jobs.chunk_id
			FROM knowledge_embedding_jobs AS jobs
			JOIN eligible ON eligible.id = jobs.chunk_id
			WHERE jobs.embedding_config_id = $1::uuid AND jobs.state IN ('queued', 'leased')
		)
		SELECT
			(SELECT count(*) FROM eligible) AS eligible_chunks,
			(SELECT count(*) FROM eligible
				WHERE EXISTS (
					SELECT 1 FROM knowledge_chunk_embeddings AS existing
					WHERE existing.chunk_id = eligible.id
					  AND existing.embedding_config_id = $1::uuid
					  AND existing.content_sha256 = eligible.content_sha256
				)) AS existing_vectors,
			(SELECT count(DISTINCT chunk_id) FROM active) AS active_jobs,
			(SELECT count(*) FROM pending) AS pending_chunks,
			(SELECT COALESCE(sum((char_length(content) + 3) / 4), 0) FROM pending) AS estimated_tokens`,
		profileID).Scan(&counts).Error
	if err != nil {
		return embeddingBackfillCounts{}, fmt.Errorf("load embedding backfill counts: %w", err)
	}
	return counts, nil
}

func (r *PostgresIntakeRepository) BackfillEmbeddings(ctx context.Context, input EmbeddingBackfillInput) (EmbeddingBackfillResult, error) {
	maxAttempts := input.MaxAttempts
	if maxAttempts < 1 || maxAttempts > EmbeddingMaxAttemptsLimit {
		maxAttempts = r.embeddingMaxAttemptsValue()
	}
	var result EmbeddingBackfillResult
	var counts embeddingBackfillCounts
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		profileRow, err := r.loadUsableEmbeddingProfile(ctx, tx, input.ProfileID)
		if err != nil {
			return err
		}
		counts, err = loadEmbeddingBackfillCounts(ctx, tx, input.ProfileID)
		if err != nil {
			return err
		}
		result = EmbeddingBackfillResult{
			ProfileID: input.ProfileID, Provider: profileRow.Provider, Model: profileRow.Model,
			DryRun: input.DryRun, EligibleChunks: counts.EligibleChunks,
			ExistingVectors: counts.ExistingVectors, ActiveJobs: counts.ActiveJobs,
			PendingChunks: counts.PendingChunks, EstimatedTokens: counts.EstimatedTokens,
		}
		if input.DryRun {
			return nil
		}
		insert := tx.Exec(`
			INSERT INTO knowledge_embedding_jobs (chunk_id, embedding_config_id, content_sha256, max_attempts)
			SELECT chunks.id, $1::uuid,
				encode(sha256(convert_to(chunks.content, 'UTF8')), 'hex'), $2
			FROM `+embeddingEligibleChunkSQL+`
			AND `+embeddingPendingFilterSQL()+`
			ON CONFLICT DO NOTHING`, input.ProfileID, maxAttempts)
		if insert.Error != nil {
			return fmt.Errorf("backfill embedding jobs: %w", insert.Error)
		}
		result.Enqueued = int(insert.RowsAffected)
		return nil
	})
	if err != nil {
		return EmbeddingBackfillResult{}, err
	}
	return result, nil
}

func (r *PostgresIntakeRepository) EmbeddingStatus(ctx context.Context, profileID *uuid.UUID, now time.Time) (EmbeddingStatusResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var rows []embeddingProfileRow
	query := r.db.WithContext(ctx).Raw(`
		SELECT id, provider, model, dimension, role, status, adapter_version, settings
		FROM embedding_configs`)
	if profileID != nil {
		query = r.db.WithContext(ctx).Raw(`
			SELECT id, provider, model, dimension, role, status, adapter_version, settings
			FROM embedding_configs WHERE id = ?`, *profileID)
	}
	if err := query.Scan(&rows).Error; err != nil {
		return EmbeddingStatusResult{}, fmt.Errorf("load embedding profiles: %w", err)
	}
	if profileID != nil && len(rows) == 0 {
		return EmbeddingStatusResult{}, ErrEmbeddingProfileMissing
	}
	result := EmbeddingStatusResult{GeneratedAt: now, Profiles: make([]EmbeddingProfileStatus, 0, len(rows))}
	for _, row := range rows {
		status := EmbeddingProfileStatus{
			ProfileID: row.ID, Provider: row.Provider, Model: row.Model,
			Role: row.Role, Status: row.Status,
		}
		var counts struct {
			EligibleChunks   int
			VectorizedChunks int
		}
		if err := r.db.WithContext(ctx).Raw(`
			WITH eligible AS (
				SELECT chunks.id, chunks.content,
					encode(sha256(convert_to(chunks.content, 'UTF8')), 'hex') AS content_sha256
				FROM `+embeddingEligibleChunkSQL+`
			)
			SELECT
				(SELECT count(*) FROM eligible) AS eligible_chunks,
				(SELECT count(*) FROM eligible
					WHERE EXISTS (
						SELECT 1 FROM knowledge_chunk_embeddings AS existing
						WHERE existing.chunk_id = eligible.id
						  AND existing.embedding_config_id = ?::uuid
						  AND existing.content_sha256 = eligible.content_sha256
					)) AS vectorized_chunks`, row.ID).Scan(&counts).Error; err != nil {
			return EmbeddingStatusResult{}, fmt.Errorf("load embedding coverage: %w", err)
		}
		status.EligibleChunks = counts.EligibleChunks
		status.VectorizedChunks = counts.VectorizedChunks
		if counts.EligibleChunks > 0 {
			status.Coverage = float64(counts.VectorizedChunks) / float64(counts.EligibleChunks)
		}
		var jobs struct {
			QueuedJobs     int
			LeasedJobs     int
			SucceededJobs  int
			FailedJobs     int
			CancelledJobs  int
			OldestQueuedAt *time.Time
			LastErrorCode  *string
		}
		if err := r.db.WithContext(ctx).Raw(`
			SELECT
				count(*) FILTER (WHERE state = 'queued') AS queued_jobs,
				count(*) FILTER (WHERE state = 'leased') AS leased_jobs,
				count(*) FILTER (WHERE state = 'succeeded') AS succeeded_jobs,
				count(*) FILTER (WHERE state = 'failed') AS failed_jobs,
				count(*) FILTER (WHERE state = 'cancelled') AS cancelled_jobs,
				min(available_at) FILTER (WHERE state = 'queued') AS oldest_queued_at,
				(SELECT last_error_code FROM knowledge_embedding_jobs
				 WHERE embedding_config_id = ?::uuid AND last_error_code IS NOT NULL
				 ORDER BY updated_at DESC LIMIT 1) AS last_error_code
			FROM knowledge_embedding_jobs
			WHERE embedding_config_id = ?::uuid`, row.ID, row.ID).Scan(&jobs).Error; err != nil {
			return EmbeddingStatusResult{}, fmt.Errorf("load embedding job counts: %w", err)
		}
		status.QueuedJobs = jobs.QueuedJobs
		status.LeasedJobs = jobs.LeasedJobs
		status.SucceededJobs = jobs.SucceededJobs
		status.FailedJobs = jobs.FailedJobs
		status.CancelledJobs = jobs.CancelledJobs
		status.OldestQueuedAt = jobs.OldestQueuedAt
		status.LastErrorCode = jobs.LastErrorCode
		result.Profiles = append(result.Profiles, status)
	}
	return result, nil
}

func (r *PostgresIntakeRepository) RequeueEmbeddingJobs(ctx context.Context, input RequeueEmbeddingInput) (RequeueEmbeddingResult, error) {
	var result RequeueEmbeddingResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := r.loadUsableEmbeddingProfile(ctx, tx, input.ProfileID); err != nil {
			return err
		}
		update := tx.Exec(`
			WITH latest AS (
				SELECT DISTINCT ON (jobs.chunk_id) jobs.id
				FROM knowledge_embedding_jobs AS jobs
				WHERE jobs.embedding_config_id = ? AND jobs.state IN ('failed', 'cancelled')
				  AND NOT EXISTS (
					SELECT 1 FROM knowledge_embedding_jobs AS active
					WHERE active.chunk_id = jobs.chunk_id
					  AND active.embedding_config_id = jobs.embedding_config_id
					  AND active.state IN ('queued', 'leased')
				  )
				  AND NOT EXISTS (
					SELECT 1 FROM knowledge_chunk_embeddings AS existing
					WHERE existing.chunk_id = jobs.chunk_id
					  AND existing.embedding_config_id = jobs.embedding_config_id
					  AND existing.content_sha256 = jobs.content_sha256
				  )
				ORDER BY jobs.chunk_id, jobs.updated_at DESC, jobs.id DESC
			)
			UPDATE knowledge_embedding_jobs AS jobs
			SET state = 'queued', attempts = 0, available_at = now(),
				lease_owner = NULL, lease_expires_at = NULL, last_error_code = NULL,
				finished_at = NULL, fencing_generation = fencing_generation + 1
			WHERE jobs.id IN (SELECT id FROM latest)`, input.ProfileID)
		if update.Error != nil {
			return fmt.Errorf("requeue embedding jobs: %w", update.Error)
		}
		result = RequeueEmbeddingResult{ProfileID: input.ProfileID, Requeued: update.RowsAffected}
		return nil
	})
	if err != nil {
		return RequeueEmbeddingResult{}, err
	}
	return result, nil
}
