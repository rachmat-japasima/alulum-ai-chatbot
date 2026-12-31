package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (r *PostgresIntakeRepository) ClaimJobs(ctx context.Context, input ClaimJobsInput) ([]JobLease, error) {
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	expires := now.Add(input.LeaseFor)
	var rows []struct {
		JobID             uuid.UUID
		VersionID         uuid.UUID
		DocumentID        uuid.UUID
		UnitID            uuid.UUID
		Kind              string
		ObjectKey         string
		Filename          string
		MIMEType          string
		SizeBytes         *int64
		Attempts          int
		MaxAttempts       int
		FencingGeneration int64
		LeaseOwner        string
		LeaseExpiresAt    time.Time
	}
	err := r.db.WithContext(ctx).Raw(`
		WITH candidates AS (
			SELECT jobs.id
			FROM knowledge_ingestion_jobs AS jobs
			JOIN knowledge_document_versions AS versions ON versions.id = jobs.version_id
			JOIN knowledge_documents AS documents ON documents.id = versions.document_id
			WHERE jobs.job_kind = ?
			  AND (jobs.state = 'queued' OR (jobs.state = 'leased' AND jobs.lease_expires_at <= ?))
			  AND jobs.available_at <= ? AND jobs.attempts < jobs.max_attempts
			  AND versions.status = 'processing' AND documents.archived_at IS NULL
			ORDER BY jobs.available_at, jobs.id
			FOR UPDATE OF jobs SKIP LOCKED
			LIMIT ?
		), claimed AS (
			UPDATE knowledge_ingestion_jobs AS jobs
			SET state = 'leased', attempts = attempts + 1, lease_owner = ?, lease_expires_at = ?,
				fencing_generation = fencing_generation + 1
			FROM candidates WHERE jobs.id = candidates.id
			RETURNING jobs.*
		)
		SELECT claimed.id AS job_id, versions.id AS version_id, documents.id AS document_id,
			documents.education_unit_id AS unit_id, claimed.job_kind AS kind,
			versions.source_object_key AS object_key,
			versions.original_filename AS filename, versions.mime_type, versions.size_bytes,
			claimed.attempts, claimed.max_attempts, claimed.fencing_generation,
			claimed.lease_owner, claimed.lease_expires_at
		FROM claimed
		JOIN knowledge_document_versions AS versions ON versions.id = claimed.version_id
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		ORDER BY claimed.available_at, claimed.id`, jobKindOrDefault(input.Kind), now, now, input.Limit, input.LeaseOwner, expires).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("claim knowledge ingestion jobs: %w", err)
	}
	leases := make([]JobLease, 0, len(rows))
	for _, row := range rows {
		leases = append(leases, JobLease{JobID: row.JobID, VersionID: row.VersionID, DocumentID: row.DocumentID, UnitID: row.UnitID, Kind: row.Kind, ObjectKey: row.ObjectKey, Filename: row.Filename, MIMEType: row.MIMEType, SizeBytes: row.SizeBytes, Attempts: row.Attempts, MaxAttempts: row.MaxAttempts, FencingGeneration: row.FencingGeneration, LeaseOwner: row.LeaseOwner, LeaseExpiresAt: row.LeaseExpiresAt})
	}
	return leases, nil
}

type claimedJobRow struct {
	ID                uuid.UUID
	VersionID         uuid.UUID
	DocumentID        uuid.UUID
	UnitID            uuid.UUID
	State             string
	Attempts          int
	MaxAttempts       int
	FencingGeneration int64
	LeaseOwner        *string
}

func (r *PostgresIntakeRepository) CompleteExtraction(ctx context.Context, params CompleteExtractionParams) (VersionSummary, error) {
	var summary VersionSummary
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, version, err := lockClaimedLease(tx, params.JobID, params.LeaseOwner, params.FencingGeneration)
		if err != nil {
			return err
		}
		metadata := ExtractionMetadata{Extractor: params.Extractor, ExtractorVersion: params.ExtractorVersion, ContentSHA256: params.ContentSHA256, ExtractionCharCount: utf8.RuneCountInString(params.Text), ExtractionByteCount: int64(len(params.Text)), Warnings: params.Warnings, Media: params.Media, OCR: params.OCR}
		if len(version.ExtractionMetadata) > 0 {
			var existing ExtractionMetadata
			if json.Unmarshal(version.ExtractionMetadata, &existing) == nil {
				// Preserve transition provenance from reprocess while clearing
				// any stale manual editor identity from the previous extraction.
				metadata.LatestExtractionTransitionReason = existing.LatestExtractionTransitionReason
				metadata.DiscardedManualEdit = existing.DiscardedManualEdit
			}
		}
		if metadata.Warnings == nil {
			metadata.Warnings = []ExtractionWarning{}
		}
		encoded, _ := json.Marshal(metadata)
		if err := tx.Exec(`UPDATE knowledge_ingestion_jobs SET state = 'succeeded', lease_owner = NULL, lease_expires_at = NULL, finished_at = now(), last_error_code = NULL WHERE id = ?`, job.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec(`
			UPDATE knowledge_document_versions SET extraction = ?, extraction_metadata = ?::jsonb,
				extraction_char_count = ?, extraction_byte_count = ?, extracted_at = now(), status = 'pending_review',
				failure_code = NULL, revision = revision + 1
			WHERE id = ? AND status = 'processing'`, params.Text, string(encoded), metadata.ExtractionCharCount, metadata.ExtractionByteCount, job.VersionID).Error; err != nil {
			return err
		}
		if err := recomputeDocumentStatus(tx, job.DocumentID); err != nil {
			return err
		}
		versions, err := r.loadVersionSummaries(tx, []uuid.UUID{job.VersionID})
		if err != nil {
			return err
		}
		summary = versions[job.VersionID]
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.extraction.succeeded", ResourceType: "knowledge_version", ResourceID: job.VersionID, UnitID: job.UnitID, ActorUserID: nil, Request: params.Request, Metadata: map[string]any{"job_id": job.ID, "document_id": job.DocumentID, "content_sha256": params.ContentSHA256, "char_count": metadata.ExtractionCharCount, "byte_count": metadata.ExtractionByteCount}})
	})
	return summary, err
}

func (r *PostgresIntakeRepository) FailExtraction(ctx context.Context, params FailExtractionParams) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, _, err := lockClaimedLease(tx, params.JobID, params.LeaseOwner, params.FencingGeneration)
		if err != nil {
			return err
		}
		if params.Retryable && job.Attempts < job.MaxAttempts {
			delay := 5 * time.Second
			if job.Attempts >= 2 {
				delay = 30 * time.Second
			}
			if err := tx.Exec(`UPDATE knowledge_ingestion_jobs SET state = 'queued', available_at = now() + (? * interval '1 second'), lease_owner = NULL, lease_expires_at = NULL, last_error_code = ? WHERE id = ?`, int(delay.Seconds()), params.FailureCode, job.ID).Error; err != nil {
				return err
			}
			return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.extraction.retry", ResourceType: "knowledge_version", ResourceID: job.VersionID, UnitID: job.UnitID, ActorUserID: nil, Request: params.Request, Metadata: map[string]any{"job_id": job.ID, "attempts": job.Attempts, "failure_code": params.FailureCode}})
		}
		if err := tx.Exec(`UPDATE knowledge_ingestion_jobs SET state = 'failed', lease_owner = NULL, lease_expires_at = NULL, finished_at = now(), last_error_code = ? WHERE id = ?`, params.FailureCode, job.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE knowledge_document_versions SET status = 'failed', failure_code = ?, approved_at = NULL, revision = revision + 1 WHERE id = ? AND status = 'processing'`, params.FailureCode, job.VersionID).Error; err != nil {
			return err
		}
		if err := recomputeDocumentStatus(tx, job.DocumentID); err != nil {
			return err
		}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.extraction.failed", ResourceType: "knowledge_version", ResourceID: job.VersionID, UnitID: job.UnitID, ActorUserID: nil, Request: params.Request, Metadata: map[string]any{"job_id": job.ID, "attempts": job.Attempts, "failure_code": params.FailureCode}})
	})
}

func (r *PostgresIntakeRepository) RenewLease(ctx context.Context, input RenewLeaseInput) (time.Time, error) {
	var expires time.Time
	err := r.db.WithContext(ctx).Raw(`
		UPDATE knowledge_ingestion_jobs AS jobs
		SET lease_expires_at = ?
		FROM knowledge_document_versions AS versions
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		WHERE jobs.id = ? AND jobs.version_id = versions.id
		  AND jobs.state = 'leased' AND jobs.lease_owner = ? AND jobs.fencing_generation = ?
		  AND versions.status = 'processing' AND documents.archived_at IS NULL
		RETURNING jobs.lease_expires_at`,
		time.Now().UTC().Add(input.LeaseFor), input.JobID, input.LeaseOwner, input.FencingGeneration).Scan(&expires).Error
	if err != nil {
		return time.Time{}, fmt.Errorf("renew knowledge job lease: %w", err)
	}
	if expires.IsZero() {
		return time.Time{}, leaseLost(nil)
	}
	return expires, nil
}

func (r *PostgresIntakeRepository) ReleaseExtraction(ctx context.Context, params ReleaseExtractionParams) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, _, err := lockClaimedLease(tx, params.JobID, params.LeaseOwner, params.FencingGeneration)
		if err != nil {
			return err
		}
		// Claim increments attempts on lease; release is attempt-neutral so the
		// same attempt budget remains available after shutdown.
		if err := tx.Exec(`
			UPDATE knowledge_ingestion_jobs
			SET state = 'queued', attempts = GREATEST(attempts - 1, 0), available_at = now(),
				lease_owner = NULL, lease_expires_at = NULL, finished_at = NULL,
				last_error_code = NULL, fencing_generation = fencing_generation + 1
			WHERE id = ?`, job.ID).Error; err != nil {
			return err
		}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.extraction.released", ResourceType: "knowledge_version", ResourceID: job.VersionID, UnitID: job.UnitID, ActorUserID: nil, Request: params.Request, Metadata: map[string]any{"job_id": job.ID, "document_id": job.DocumentID, "fencing_generation": job.FencingGeneration}})
	})
}

// lockClaimedLease locks the document and version first, then the job row. Every
// document-mutating transaction uses this document/version-before-job order so
// worker completion, failure, release, and archive cannot deadlock each other.
func lockClaimedLease(tx *gorm.DB, jobID uuid.UUID, owner string, generation int64) (claimedJobRow, VersionScope, error) {
	var identity struct {
		VersionID  uuid.UUID
		DocumentID uuid.UUID
	}
	if err := tx.Raw(`
		SELECT jobs.version_id, versions.document_id
		FROM knowledge_ingestion_jobs AS jobs
		JOIN knowledge_document_versions AS versions ON versions.id = jobs.version_id
		WHERE jobs.id = ?`, jobID).Scan(&identity).Error; err != nil {
		return claimedJobRow{}, VersionScope{}, err
	}
	if identity.VersionID == uuid.Nil {
		return claimedJobRow{}, VersionScope{}, leaseLost(nil)
	}
	version, err := lockVersion(tx, identity.DocumentID, identity.VersionID)
	if err != nil {
		return claimedJobRow{}, VersionScope{}, leaseLost(err)
	}
	if version.VersionStatus != "processing" {
		return claimedJobRow{}, VersionScope{}, leaseLost(nil)
	}
	job, err := lockClaimedJob(tx, jobID, owner, generation)
	if err != nil {
		return claimedJobRow{}, VersionScope{}, err
	}
	return job, version, nil
}

func lockClaimedJob(tx *gorm.DB, jobID uuid.UUID, owner string, generation int64) (claimedJobRow, error) {
	var row claimedJobRow
	if err := tx.Raw(`
		SELECT jobs.id, jobs.version_id, versions.document_id, documents.education_unit_id AS unit_id,
			jobs.state, jobs.attempts, jobs.max_attempts, jobs.fencing_generation, jobs.lease_owner
		FROM knowledge_ingestion_jobs AS jobs
		JOIN knowledge_document_versions AS versions ON versions.id = jobs.version_id
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		WHERE jobs.id = ? FOR UPDATE OF jobs`, jobID).Scan(&row).Error; err != nil {
		return claimedJobRow{}, err
	}
	if row.ID == uuid.Nil || row.State != "leased" || row.LeaseOwner == nil || *row.LeaseOwner != owner || row.FencingGeneration != generation {
		return claimedJobRow{}, leaseLost(nil)
	}
	return row, nil
}

func leaseLost(cause error) error {
	return domainError("REVISION_CONFLICT", "The worker lease is no longer current.", map[string]any{"reason": "fencing_generation_changed"}, cause)
}

// SampleOCRQueue returns the aggregate depth and oldest age of claimable OCR
// jobs. It selects no identifiers or content.
func (r *PostgresIntakeRepository) SampleOCRQueue(ctx context.Context, now time.Time) (OCRQueueState, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var row struct {
		Depth  int
		Oldest *time.Time
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) AS depth, MIN(jobs.created_at) AS oldest
		FROM knowledge_ingestion_jobs AS jobs
		JOIN knowledge_document_versions AS versions ON versions.id = jobs.version_id
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		WHERE jobs.job_kind = ? AND jobs.state = 'queued' AND jobs.available_at <= ?
		  AND versions.status = 'processing' AND documents.archived_at IS NULL`,
		JobKindOCR, now).Scan(&row).Error
	if err != nil {
		return OCRQueueState{}, fmt.Errorf("sample knowledge ocr queue: %w", err)
	}
	state := OCRQueueState{Depth: row.Depth}
	if row.Oldest != nil {
		if age := now.Sub(*row.Oldest); age > 0 {
			state.MaxAge = age
		}
	}
	return state, nil
}
