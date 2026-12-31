package knowledge

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"gorm.io/gorm"
)

type PostgresIntakeRepository struct {
	db                   *gorm.DB
	attentionAfter       time.Duration
	embeddingMaxAttempts int
	// afterSupersede, afterArchiveDocumentLock, and afterPublishChunks are
	// test-only fault injection points. Production leaves them nil.
	afterSupersede           func(*gorm.DB) error
	afterArchiveDocumentLock func(*gorm.DB) error
	afterPublishChunks       func(*gorm.DB) error
}

var _ IntakeRepository = (*PostgresIntakeRepository)(nil)

func NewPostgresIntakeRepository(db *gorm.DB) *PostgresIntakeRepository {
	return &PostgresIntakeRepository{db: db, attentionAfter: DefaultJobAttentionAfter, embeddingMaxAttempts: EmbeddingMaxAttemptsLimit}
}

type versionSummaryRow struct {
	ID                     uuid.UUID
	DocumentID             uuid.UUID
	VersionNumber          int
	Status                 string
	SourceObjectKey        string
	OriginalFilename       string
	MIMEType               string
	SizeBytes              *int64
	ExtractionCharCount    *int
	ExtractionByteCount    *int64
	Language               string
	Revision               int
	CreatedBy              uuid.UUID
	CreatedAt              time.Time
	UpdatedAt              time.Time
	CreatedByDisplayName   string
	AcademicYear           *string
	ValidFrom              *time.Time
	ValidUntil             *time.Time
	FailureCode            *string
	ExtractedAt            *time.Time
	ApprovedAt             *time.Time
	PublishedAt            *time.Time
	SupersededAt           *time.Time
	ArchivedAt             *time.Time
	ReviewedBy             *uuid.UUID
	ReviewedByDisplayName  *string
	PublishedBy            *uuid.UUID
	PublishedByDisplayName *string
	JobID                  *uuid.UUID
	JobKind                *string
	JobState               *string
	JobAttempts            *int
	JobMaxAttempts         *int
	JobAvailableAt         *time.Time
	JobLeaseExpiresAt      *time.Time
	JobLastErrorCode       *string
	JobUpdatedAt           *time.Time
	JobCreatedAt           *time.Time
	ContentSHA256          *string
	VersionNotes           *string
}

type documentSummaryRow struct {
	ID                   uuid.UUID
	Title                string
	Category             string
	EducationUnitID      uuid.UUID
	Status               string
	Revision             int
	CreatedBy            uuid.UUID
	CreatedAt            time.Time
	UpdatedAt            time.Time
	ArchivedAt           *time.Time
	ArchivedBy           *uuid.UUID
	ArchiveReason        *string
	LatestVersionID      uuid.UUID
	PublishedVersionID   *uuid.UUID
	VersionCount         int
	LatestReviewDecision *string
}

func (r *PostgresIntakeRepository) LoadDocumentScope(ctx context.Context, documentID uuid.UUID) (DocumentScope, error) {
	var row struct {
		DocumentID            uuid.UUID
		UnitID                uuid.UUID
		Revision              int
		Status                string
		LatestVersionID       uuid.UUID
		LatestVersionStatus   string
		LatestVersionRevision int
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT documents.id AS document_id, documents.education_unit_id AS unit_id,
			documents.revision, documents.status, latest.id AS latest_version_id,
			latest.status AS latest_version_status, latest.revision AS latest_version_revision
		FROM knowledge_documents AS documents
		JOIN LATERAL (
			SELECT id, status, revision FROM knowledge_document_versions
			WHERE document_id = documents.id
			ORDER BY version_number DESC, id DESC LIMIT 1
		) AS latest ON true
		WHERE documents.id = ? AND documents.education_unit_id IS NOT NULL`, documentID).Scan(&row).Error
	if err != nil {
		return DocumentScope{}, fmt.Errorf("load knowledge document scope: %w", err)
	}
	if row.DocumentID == uuid.Nil {
		return DocumentScope{}, documentNotFound(documentID)
	}
	return DocumentScope{
		DocumentID: row.DocumentID, UnitID: row.UnitID, Revision: row.Revision, Status: row.Status,
		LatestVersionID: row.LatestVersionID, LatestVersionStatus: row.LatestVersionStatus,
		LatestVersionRevision: row.LatestVersionRevision,
	}, nil
}

func (r *PostgresIntakeRepository) LoadVersionScope(ctx context.Context, documentID, versionID uuid.UUID) (VersionScope, error) {
	var row struct {
		DocumentID            uuid.UUID
		UnitID                uuid.UUID
		DocumentRevision      int
		DocumentStatus        string
		LatestVersionID       uuid.UUID
		LatestVersionStatus   string
		LatestVersionRevision int
		VersionID             uuid.UUID
		VersionNumber         int
		VersionStatus         string
		VersionRevision       int
		Extraction            *string
		ExtractionMetadata    []byte
		ValidFrom             *time.Time
		ValidUntil            *time.Time
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT documents.id AS document_id, documents.education_unit_id AS unit_id,
			documents.revision AS document_revision, documents.status AS document_status,
			latest.id AS latest_version_id, latest.status AS latest_version_status,
			latest.revision AS latest_version_revision, versions.id AS version_id,
			versions.version_number, versions.status AS version_status,
			versions.revision AS version_revision, versions.extraction,
			versions.extraction_metadata, versions.valid_from, versions.valid_until
		FROM knowledge_document_versions AS versions
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		JOIN LATERAL (
			SELECT id, status, revision FROM knowledge_document_versions
			WHERE document_id = documents.id
			ORDER BY version_number DESC, id DESC LIMIT 1
		) AS latest ON true
		WHERE versions.document_id = ? AND versions.id = ?
		  AND documents.education_unit_id IS NOT NULL`, documentID, versionID).Scan(&row).Error
	if err != nil {
		return VersionScope{}, fmt.Errorf("load knowledge version scope: %w", err)
	}
	if row.VersionID == uuid.Nil {
		return VersionScope{}, versionNotFound(documentID, versionID)
	}
	contentHash := ""
	if row.Extraction != nil {
		contentHash = sha256Hex([]byte(*row.Extraction))
	} else if len(row.ExtractionMetadata) > 0 {
		var metadata ExtractionMetadata
		if json.Unmarshal(row.ExtractionMetadata, &metadata) == nil {
			contentHash = metadata.ContentSHA256
		}
	}
	return VersionScope{
		DocumentScope: DocumentScope{
			DocumentID: row.DocumentID, UnitID: row.UnitID, Revision: row.DocumentRevision,
			Status: row.DocumentStatus, LatestVersionID: row.LatestVersionID,
			LatestVersionStatus: row.LatestVersionStatus, LatestVersionRevision: row.LatestVersionRevision,
		},
		VersionID: row.VersionID, VersionNumber: row.VersionNumber, VersionStatus: row.VersionStatus,
		VersionRevision: row.VersionRevision, Extraction: row.Extraction,
		ExtractionMetadata: row.ExtractionMetadata, ContentSHA256: contentHash,
		ValidFrom: row.ValidFrom, ValidUntil: row.ValidUntil,
	}, nil
}

func (r *PostgresIntakeRepository) LoadSource(ctx context.Context, documentID, versionID uuid.UUID) (SourceLookup, error) {
	var row struct {
		DocumentID uuid.UUID
		VersionID  uuid.UUID
		UnitID     uuid.UUID
		ObjectKey  string
		Filename   string
		MIMEType   string
		SizeBytes  *int64
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT versions.document_id, versions.id AS version_id,
			documents.education_unit_id AS unit_id, versions.source_object_key AS object_key,
			versions.original_filename AS filename, versions.mime_type, versions.size_bytes
		FROM knowledge_document_versions AS versions
		JOIN knowledge_documents AS documents ON documents.id = versions.document_id
		WHERE versions.document_id = ? AND versions.id = ?`, documentID, versionID).Scan(&row).Error
	if err != nil {
		return SourceLookup{}, fmt.Errorf("load knowledge source: %w", err)
	}
	if row.VersionID == uuid.Nil {
		return SourceLookup{}, versionNotFound(documentID, versionID)
	}
	return SourceLookup{DocumentID: row.DocumentID, VersionID: row.VersionID, UnitID: row.UnitID, ObjectKey: row.ObjectKey, Filename: row.Filename, MIMEType: row.MIMEType, SizeBytes: row.SizeBytes}, nil
}

func (r *PostgresIntakeRepository) ListDocuments(ctx context.Context, input ListDocumentsInput, all bool, unitIDs []uuid.UUID) ([]DocumentSummary, int64, error) {
	where, args := documentListWhere(input, all, unitIDs)
	var total int64
	if err := r.db.WithContext(ctx).Raw(`SELECT count(*) FROM (`+documentSummaryBase+where+`) AS visible`, args...).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count knowledge documents: %w", err)
	}
	query := documentSummaryBase + where + ` ORDER BY documents.updated_at DESC, documents.id DESC LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), input.Limit, input.Offset)
	rows, err := r.scanDocumentRows(r.db.WithContext(ctx), query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	items, err := r.buildDocumentSummaries(r.db.WithContext(ctx), rows)
	return items, total, err
}

const documentSummaryBase = `
	SELECT documents.id, documents.title, documents.category, documents.education_unit_id,
		documents.status, documents.revision, documents.created_by, documents.created_at,
		documents.updated_at, documents.archived_at, documents.archived_by,
		documents.archive_reason, latest.id AS latest_version_id,
		published.id AS published_version_id,
		latest_review.decision AS latest_review_decision,
		(SELECT count(*) FROM knowledge_document_versions AS all_versions WHERE all_versions.document_id = documents.id) AS version_count
	FROM knowledge_documents AS documents
	JOIN LATERAL (
		SELECT id, status FROM knowledge_document_versions WHERE document_id = documents.id
		ORDER BY version_number DESC, id DESC LIMIT 1
	) AS latest ON true
	LEFT JOIN LATERAL (
		SELECT decision FROM knowledge_reviews WHERE version_id = latest.id
		ORDER BY created_at DESC, id DESC LIMIT 1
	) AS latest_review ON true
	LEFT JOIN LATERAL (
		SELECT id FROM knowledge_document_versions WHERE document_id = documents.id AND status = 'published'
		ORDER BY version_number DESC, id DESC LIMIT 1
	) AS published ON true
	LEFT JOIN LATERAL (
		SELECT state, created_at, lease_expires_at FROM knowledge_ingestion_jobs
		WHERE version_id = latest.id ORDER BY updated_at DESC, id DESC LIMIT 1
	) AS latest_job ON true`

func documentListWhere(input ListDocumentsInput, all bool, unitIDs []uuid.UUID) (string, []any) {
	conditions := []string{"documents.education_unit_id IS NOT NULL"}
	args := []any{}
	if !all {
		conditions = append(conditions, "documents.education_unit_id IN ?")
		args = append(args, unitIDs)
	}
	if len(input.Statuses) > 0 {
		conditions = append(conditions, "documents.status IN ?")
		args = append(args, input.Statuses)
	}
	if len(input.LatestStatuses) > 0 {
		conditions = append(conditions, "latest.status IN ?")
		args = append(args, input.LatestStatuses)
	}
	if input.LatestReviewDecision != "" {
		conditions = append(conditions, "latest_review.decision = ?")
		args = append(args, input.LatestReviewDecision)
	}
	if query := strings.TrimSpace(input.Query); query != "" {
		conditions = append(conditions, "documents.title ILIKE ?")
		args = append(args, "%"+query+"%")
	}
	if input.Category != "" {
		conditions = append(conditions, "documents.category = ?")
		args = append(args, input.Category)
	}
	if input.EducationUnitID != nil {
		conditions = append(conditions, "documents.education_unit_id = ?")
		args = append(args, *input.EducationUnitID)
	}
	if input.HasPublishedVersion != nil {
		if *input.HasPublishedVersion {
			conditions = append(conditions, "published.id IS NOT NULL")
		} else {
			conditions = append(conditions, "published.id IS NULL")
		}
	}
	if input.JobAttention {
		conditions = append(conditions, "(latest_job.state = 'failed' OR (latest_job.state = 'queued' AND latest_job.created_at < now() - interval '10 minutes') OR (latest_job.state = 'leased' AND latest_job.lease_expires_at < now()))")
	}
	return " WHERE " + strings.Join(conditions, " AND "), args
}

func (r *PostgresIntakeRepository) scanDocumentRows(db *gorm.DB, query string, args ...any) ([]documentSummaryRow, error) {
	rows := make([]documentSummaryRow, 0)
	if err := db.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list knowledge documents: %w", err)
	}
	return rows, nil
}

func (r *PostgresIntakeRepository) buildDocumentSummaries(db *gorm.DB, rows []documentSummaryRow) ([]DocumentSummary, error) {
	versionIDs := make([]uuid.UUID, 0, len(rows)*2)
	for _, row := range rows {
		versionIDs = append(versionIDs, row.LatestVersionID)
		if row.PublishedVersionID != nil {
			versionIDs = append(versionIDs, *row.PublishedVersionID)
		}
	}
	versions, err := r.loadVersionSummaries(db, versionIDs)
	if err != nil {
		return nil, err
	}
	items := make([]DocumentSummary, 0, len(rows))
	for _, row := range rows {
		latest, ok := versions[row.LatestVersionID]
		if !ok {
			continue
		}
		item := DocumentSummary{
			ID: row.ID, Title: row.Title, Category: row.Category, EducationUnitID: row.EducationUnitID,
			Status: row.Status, Revision: row.Revision, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt, ArchivedAt: row.ArchivedAt, LatestVersion: latest,
			LatestVersionStatus: latest.Status, VersionCount: row.VersionCount, ArchiveReason: row.ArchiveReason,
		}
		if row.LatestReviewDecision != nil {
			decision := ReviewDecision(*row.LatestReviewDecision)
			item.LatestReviewDecision = &decision
		}
		if row.PublishedVersionID != nil {
			published := versions[*row.PublishedVersionID]
			item.PublishedVersion = &published
			item.HasPublishedVersion = true
		}
		items = append(items, item)
	}
	return items, nil
}

func (r *PostgresIntakeRepository) loadVersionSummaries(db *gorm.DB, ids []uuid.UUID) (map[uuid.UUID]VersionSummary, error) {
	result := make(map[uuid.UUID]VersionSummary, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	ids = uniqueUUIDs(ids)
	rows := make([]versionSummaryRow, 0, len(ids))
	if err := db.Raw(versionSummaryQuery+` WHERE versions.id IN ?`, ids).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load knowledge version summaries: %w", err)
	}
	now := time.Now().UTC()
	for _, row := range rows {
		summary := VersionSummary{
			ID: row.ID, DocumentID: row.DocumentID, VersionNumber: row.VersionNumber, Status: row.Status,
			OriginalFilename: row.OriginalFilename, MIMEType: row.MIMEType, SizeBytes: row.SizeBytes,
			ExtractionCharCount: row.ExtractionCharCount, ExtractionByteCount: row.ExtractionByteCount,
			Language: row.Language, Revision: row.Revision, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt, CreatedByDisplayName: row.CreatedByDisplayName,
			AcademicYear: row.AcademicYear, ValidFrom: row.ValidFrom, ValidUntil: row.ValidUntil,
			FailureCode: row.FailureCode, ExtractedAt: row.ExtractedAt, ApprovedAt: row.ApprovedAt,
			PublishedAt: row.PublishedAt, SupersededAt: row.SupersededAt, ArchivedAt: row.ArchivedAt,
			ReviewedBy: row.ReviewedBy, ReviewedByDisplayName: row.ReviewedByDisplayName,
			PublishedBy: row.PublishedBy, PublishedByDisplayName: row.PublishedByDisplayName,
			ContentSHA256: row.ContentSHA256, VersionNotes: row.VersionNotes,
		}
		if row.JobID != nil && row.JobState != nil {
			job := &IngestionJobSummary{ID: *row.JobID, Kind: valueOr(row.JobKind, "extract"), State: JobState(*row.JobState)}
			if row.JobAttempts != nil {
				job.Attempts = *row.JobAttempts
			}
			if row.JobMaxAttempts != nil {
				job.MaxAttempts = *row.JobMaxAttempts
			}
			if row.JobAvailableAt != nil {
				job.AvailableAt = *row.JobAvailableAt
			}
			job.LeaseExpiresAt = row.JobLeaseExpiresAt
			job.LastErrorCode = row.JobLastErrorCode
			if row.JobUpdatedAt != nil {
				job.UpdatedAt = *row.JobUpdatedAt
			}
			if row.JobCreatedAt != nil {
				job.AgeSeconds = max(0, int64(now.Sub(*row.JobCreatedAt).Seconds()))
			}
			switch job.State {
			case JobFailed:
				job.Attention = true
			case JobQueued:
				job.Attention = row.JobCreatedAt != nil && now.Sub(*row.JobCreatedAt) > r.attentionAfter
			case JobLeased:
				job.Attention = job.LeaseExpiresAt != nil && job.LeaseExpiresAt.Before(now)
			}
			summary.LatestJob = job
		}
		result[row.ID] = summary
	}
	return result, nil
}

const versionSummaryQuery = `
	SELECT versions.id, versions.document_id, versions.version_number, versions.status,
		versions.source_object_key, versions.original_filename, versions.mime_type,
		versions.size_bytes, versions.extraction_char_count, versions.extraction_byte_count,
		versions.language, versions.revision, versions.created_by, versions.created_at, versions.updated_at,
		COALESCE(creator.display_name, '') AS created_by_display_name,
		versions.academic_year, versions.valid_from, versions.valid_until, versions.failure_code,
		versions.extracted_at, versions.approved_at, versions.published_at, versions.superseded_at,
		versions.archived_at, versions.reviewed_by, reviewer.display_name AS reviewed_by_display_name,
		versions.published_by, publisher.display_name AS published_by_display_name,
		versions.version_notes,
		CASE WHEN versions.extraction IS NULL THEN NULL
			ELSE encode(digest(versions.extraction, 'sha256'), 'hex') END AS content_sha256,
		job.id AS job_id, job.job_kind AS job_kind, job.state AS job_state, job.attempts AS job_attempts,
		job.max_attempts AS job_max_attempts, job.available_at AS job_available_at,
		job.lease_expires_at AS job_lease_expires_at, job.last_error_code AS job_last_error_code,
		job.updated_at AS job_updated_at, job.created_at AS job_created_at
	FROM knowledge_document_versions AS versions
	JOIN users AS creator ON creator.id = versions.created_by
	LEFT JOIN users AS reviewer ON reviewer.id = versions.reviewed_by
	LEFT JOIN users AS publisher ON publisher.id = versions.published_by
	LEFT JOIN LATERAL (
		SELECT * FROM knowledge_ingestion_jobs WHERE version_id = versions.id
		ORDER BY updated_at DESC, id DESC LIMIT 1
	) AS job ON true`

func (r *PostgresIntakeRepository) GetDocumentDetail(ctx context.Context, documentID uuid.UUID) (DocumentDetail, error) {
	rows, err := r.scanDocumentRows(r.db.WithContext(ctx), documentSummaryBase+` WHERE documents.id = ? AND documents.education_unit_id IS NOT NULL`, documentID)
	if err != nil {
		return DocumentDetail{}, err
	}
	if len(rows) == 0 {
		return DocumentDetail{}, documentNotFound(documentID)
	}
	summaries, err := r.buildDocumentSummaries(r.db.WithContext(ctx), rows)
	if err != nil {
		return DocumentDetail{}, err
	}
	if len(summaries) == 0 {
		return DocumentDetail{}, documentNotFound(documentID)
	}
	row := rows[0]
	metadata, previousHash, reviews, _, err := r.loadVersionDetailExtras(r.db.WithContext(ctx), row.LatestVersionID)
	if err != nil {
		return DocumentDetail{}, err
	}
	_ = previousHash
	var lastReview *ReviewSummary
	if len(reviews) > 0 {
		lastReview = &reviews[0]
	}
	detail := DocumentDetail{DocumentSummary: summaries[0], LatestReview: lastReview, LatestExtractionMetadata: metadata}
	if row.ArchivedAt != nil {
		detail.Archive = &ArchiveDetail{ArchivedBy: row.ArchivedBy}
	}
	return detail, nil
}

func (r *PostgresIntakeRepository) ListVersions(ctx context.Context, documentID uuid.UUID, statuses []string, limit, offset int) ([]VersionSummary, int64, error) {
	where := ` FROM knowledge_document_versions AS versions WHERE versions.document_id = ?`
	args := []any{documentID}
	if len(statuses) > 0 {
		where += ` AND versions.status IN ?`
		args = append(args, statuses)
	}
	var total int64
	if err := r.db.WithContext(ctx).Raw(`SELECT count(*)`+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count knowledge versions: %w", err)
	}
	var idValues []string
	if err := r.db.WithContext(ctx).Raw(`SELECT versions.id`+where+` ORDER BY versions.version_number DESC, versions.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...).Scan(&idValues).Error; err != nil {
		return nil, 0, fmt.Errorf("list knowledge versions: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(idValues))
	for _, value := range idValues {
		id, parseErr := uuid.Parse(value)
		if parseErr != nil {
			return nil, 0, fmt.Errorf("parse knowledge version id: %w", parseErr)
		}
		ids = append(ids, id)
	}
	byID, err := r.loadVersionSummaries(r.db.WithContext(ctx), ids)
	if err != nil {
		return nil, 0, err
	}
	items := make([]VersionSummary, 0, len(ids))
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			items = append(items, item)
		}
	}
	return items, total, nil
}

func (r *PostgresIntakeRepository) GetVersionDetail(ctx context.Context, documentID, versionID uuid.UUID) (VersionDetail, error) {
	byID, err := r.loadVersionSummaries(r.db.WithContext(ctx), []uuid.UUID{versionID})
	if err != nil {
		return VersionDetail{}, err
	}
	summary, ok := byID[versionID]
	if !ok || summary.DocumentID != documentID {
		return VersionDetail{}, versionNotFound(documentID, versionID)
	}
	metadata, previousHash, reviews, reviewCount, err := r.loadVersionDetailExtras(r.db.WithContext(ctx), versionID)
	if err != nil {
		return VersionDetail{}, err
	}
	var lastReview *ReviewSummary
	if len(reviews) > 0 {
		lastReview = &reviews[0]
	}
	return VersionDetail{VersionSummary: summary, ExtractionMetadata: metadata, LastReview: lastReview, Reviews: reviews, ReviewCount: reviewCount, PreviousExtractionSHA256: previousHash}, nil
}

func (r *PostgresIntakeRepository) loadVersionDetailExtras(db *gorm.DB, versionID uuid.UUID) (ExtractionMetadata, *string, []ReviewSummary, int, error) {
	var row struct {
		Extraction         *string
		ExtractionMetadata []byte
		PreviousHash       *string
	}
	if err := db.Raw(`SELECT extraction, extraction_metadata, previous_extraction_sha256 FROM knowledge_document_versions WHERE id = ?`, versionID).Scan(&row).Error; err != nil {
		return ExtractionMetadata{}, nil, nil, 0, fmt.Errorf("load extraction metadata: %w", err)
	}
	metadata := decodeExtractionMetadata(row.ExtractionMetadata, row.Extraction)
	var reviewRows []struct {
		Decision            string
		Notes               string
		ReviewerID          uuid.UUID
		ReviewerDisplayName string
		CreatedAt           time.Time
		Total               int
	}
	if err := db.Raw(`
		SELECT reviews.decision, reviews.notes, reviews.reviewer_id,
			users.display_name AS reviewer_display_name, reviews.created_at,
			count(*) OVER () AS total
		FROM knowledge_reviews AS reviews JOIN users ON users.id = reviews.reviewer_id
		WHERE reviews.version_id = ?
		ORDER BY reviews.created_at DESC, reviews.id DESC
		LIMIT ?`, versionID, ReviewHistoryLimit).Scan(&reviewRows).Error; err != nil {
		return ExtractionMetadata{}, nil, nil, 0, fmt.Errorf("load knowledge review history: %w", err)
	}
	reviews := make([]ReviewSummary, 0, len(reviewRows))
	total := 0
	for _, review := range reviewRows {
		total = review.Total
		reviews = append(reviews, ReviewSummary{Decision: ReviewDecision(review.Decision), Notes: review.Notes, ReviewerID: review.ReviewerID, ReviewerDisplayName: review.ReviewerDisplayName, CreatedAt: review.CreatedAt})
	}
	return metadata, row.PreviousHash, reviews, total, nil
}

func decodeExtractionMetadata(raw []byte, extraction *string) ExtractionMetadata {
	metadata := ExtractionMetadata{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &metadata)
	}
	if metadata.Extractor == "" {
		metadata.Extractor = "legacy"
	}
	if metadata.Warnings == nil {
		metadata.Warnings = []ExtractionWarning{}
	}
	if extraction != nil {
		metadata.ContentSHA256 = sha256Hex([]byte(*extraction))
		metadata.ExtractionCharCount = utf8.RuneCountInString(*extraction)
		metadata.ExtractionByteCount = int64(len(*extraction))
	}
	return metadata
}

func documentNotFound(documentID uuid.UUID) error {
	return domainError("KNOWLEDGE_DOCUMENT_NOT_FOUND", "The document is not available.", map[string]any{"id": documentID}, sql.ErrNoRows)
}

func versionNotFound(documentID, versionID uuid.UUID) error {
	return domainError("KNOWLEDGE_VERSION_NOT_FOUND", "The version is not part of this document.", map[string]any{"id": documentID, "version_id": versionID}, sql.ErrNoRows)
}

func uniqueUUIDs(values []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(values))
	result := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		if _, exists := seen[value]; !exists {
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

func jobKindOrDefault(kind string) string {
	if kind == JobKindOCR {
		return JobKindOCR
	}
	return JobKindExtract
}

func valueOr(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	return *value
}

type intakeRequestRow struct {
	ID                 uuid.UUID
	CreatedBy          uuid.UUID
	Operation          string
	ScopeKey           string
	IdempotencyKey     string
	UploadAttempts     int
	RequestFingerprint string
	FileSHA256         string
	PlannedDocumentID  uuid.UUID
	PlannedVersionID   uuid.UUID
	PlannedObjectKey   string
	DocumentID         *uuid.UUID
	VersionID          *uuid.UUID
	State              string
	InProgressUntil    *time.Time
	ResponseStatus     *int
	ResponseJSON       []byte
	CreatedAt          time.Time
	CompletedAt        *time.Time
}

func (r *PostgresIntakeRepository) ReserveIntake(ctx context.Context, params IntakeReservationRequest) (IntakeReservation, error) {
	if params.Actor.UserID == uuid.Nil || (params.Operation != OperationCreateDocument && params.Operation != OperationCreateVersion) {
		return IntakeReservation{}, domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
	}
	var reservation IntakeReservation
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing intakeRequestRow
		err := tx.Raw(`
			SELECT * FROM knowledge_intake_requests
			WHERE created_by = ? AND operation = ? AND scope_key = ? AND idempotency_key = ?
			FOR UPDATE`, params.Actor.UserID, params.Operation, params.ScopeKey, params.IdempotencyKey).Scan(&existing).Error
		if err != nil {
			return fmt.Errorf("load knowledge intake reservation: %w", err)
		}
		now := time.Now().UTC()
		if existing.ID != uuid.Nil {
			if existing.RequestFingerprint != params.RequestFingerprint {
				return domainError("IDEMPOTENCY_KEY_REUSED", "Use a new key for a different upload.", map[string]any{"operation": params.Operation, "scope": params.ScopeKey}, nil)
			}
			if params.UploadAttempt > DefaultMaxUploadAttempts {
				return domainError("UPLOAD_ATTEMPTS_EXHAUSTED", "This upload has used all three attempts.", map[string]any{"attempts": existing.UploadAttempts, "max_attempts": DefaultMaxUploadAttempts}, nil)
			}
			switch existing.State {
			case "completed":
				var replay CreateIntakeResult
				if len(existing.ResponseJSON) == 0 || json.Unmarshal(existing.ResponseJSON, &replay) != nil {
					return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
				}
				reservation = IntakeReservation{ID: existing.ID, Operation: params.Operation, PlannedDocumentID: existing.PlannedDocumentID, PlannedVersionID: existing.PlannedVersionID, PlannedObjectKey: existing.PlannedObjectKey, PlannedVersionNumber: versionNumberFromObjectKey(existing.PlannedObjectKey), Fingerprint: existing.RequestFingerprint, Replay: &replay}
				return nil
			case "in_progress":
				if existing.InProgressUntil != nil && existing.InProgressUntil.After(now) {
					return domainError("IDEMPOTENCY_IN_PROGRESS", "The previous upload is still finishing. Retry shortly.", map[string]any{"retry_after_seconds": 1}, nil)
				}
				if err := tx.Exec(`UPDATE knowledge_intake_requests SET state = 'unmatched' WHERE id = ? AND state = 'in_progress'`, existing.ID).Error; err != nil {
					return err
				}
				existing.State = "unmatched"
			case "unmatched":
			default:
				return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
			}
			if params.UploadAttempt <= existing.UploadAttempts {
				return domainError("INVALID_UPLOAD_ATTEMPT", "Upload attempts must increase after lookup returns found=false.", map[string]any{"attempt": params.UploadAttempt, "previous_attempts": existing.UploadAttempts}, nil)
			}
			if err := tx.Exec(`
				UPDATE knowledge_intake_requests
				SET upload_attempts = ?, state = 'in_progress', in_progress_until = now() + interval '130 seconds',
					response_status = NULL, response_json = NULL, completed_at = NULL
				WHERE id = ?`, params.UploadAttempt, existing.ID).Error; err != nil {
				return err
			}
			reservation = IntakeReservation{ID: existing.ID, Operation: params.Operation, PlannedDocumentID: existing.PlannedDocumentID, PlannedVersionID: existing.PlannedVersionID, PlannedObjectKey: existing.PlannedObjectKey, PlannedVersionNumber: versionNumberFromObjectKey(existing.PlannedObjectKey), Fingerprint: existing.RequestFingerprint}
			return nil
		}

		var plannedDocumentID, plannedVersionID uuid.UUID
		versionNumber := 1
		if params.Operation == OperationCreateDocument {
			plannedDocumentID, plannedVersionID = uuid.New(), uuid.New()
		} else {
			if params.DocumentID == nil || *params.DocumentID == uuid.Nil {
				return domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
			}
			var document struct {
				ID           uuid.UUID
				ArchivedAt   *time.Time
				LatestStatus string
				MaxVersion   *int
			}
			if err := tx.Raw(`
				SELECT documents.id, documents.archived_at, latest.status AS latest_status,
					(SELECT max(version_number) FROM knowledge_document_versions WHERE document_id = documents.id) AS max_version
				FROM knowledge_documents AS documents
				LEFT JOIN LATERAL (
					SELECT status FROM knowledge_document_versions WHERE document_id = documents.id
					ORDER BY version_number DESC, id DESC LIMIT 1
				) AS latest ON true
				WHERE documents.id = ? FOR UPDATE OF documents`, *params.DocumentID).Scan(&document).Error; err != nil {
				return err
			}
			if document.ID == uuid.Nil {
				return documentNotFound(*params.DocumentID)
			}
			if document.ArchivedAt != nil || document.LatestStatus != "published" && document.LatestStatus != "rejected" && document.LatestStatus != "failed" {
				return domainError("INVALID_STATE_TRANSITION", "Refresh. This action is no longer available.", map[string]any{"latest_version_status": document.LatestStatus}, nil)
			}
			var active int64
			if err := tx.Raw(`SELECT count(*) FROM knowledge_intake_requests WHERE operation = 'create_version' AND scope_key = ? AND state = 'in_progress' AND in_progress_until > now()`, params.ScopeKey).Scan(&active).Error; err != nil {
				return err
			}
			if active > 0 {
				return domainError("IDEMPOTENCY_IN_PROGRESS", "A version upload is still finishing for this document.", map[string]any{"retry_after_seconds": 1}, nil)
			}
			if document.MaxVersion != nil {
				versionNumber = *document.MaxVersion + 1
			}
			plannedDocumentID, plannedVersionID = *params.DocumentID, uuid.New()
		}
		extension := strings.TrimPrefix(strings.ToLower(path.Ext(params.Filename)), ".")
		if extension == "" {
			extension = "bin"
		}
		plannedObjectKey := fmt.Sprintf("knowledge/%s/%s/v%d/%s.%s", params.EducationUnitID, plannedDocumentID, versionNumber, plannedVersionID, extension)
		if err := ValidateObjectKey(plannedObjectKey); err != nil {
			return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, err)
		}
		if err := tx.Exec(`
			INSERT INTO knowledge_intake_requests
				(created_by, operation, scope_key, idempotency_key, upload_attempts,
				 request_fingerprint, file_sha256, planned_document_id, planned_version_id,
				 planned_object_key, state, in_progress_until)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'in_progress', now() + interval '130 seconds')`,
			params.Actor.UserID, params.Operation, params.ScopeKey, params.IdempotencyKey,
			params.UploadAttempt, params.RequestFingerprint, params.FileSHA256,
			plannedDocumentID, plannedVersionID, plannedObjectKey).Error; err != nil {
			return fmt.Errorf("reserve knowledge intake: %w", err)
		}
		reservation = IntakeReservation{Operation: params.Operation, PlannedDocumentID: plannedDocumentID, PlannedVersionID: plannedVersionID, PlannedVersionNumber: versionNumber, PlannedObjectKey: plannedObjectKey, Fingerprint: params.RequestFingerprint}
		var reservationIDValue string
		if err := tx.Raw(`SELECT id FROM knowledge_intake_requests WHERE created_by = ? AND operation = ? AND scope_key = ? AND idempotency_key = ?`, params.Actor.UserID, params.Operation, params.ScopeKey, params.IdempotencyKey).Scan(&reservationIDValue).Error; err != nil {
			return err
		}
		reservation.ID, err = uuid.Parse(reservationIDValue)
		if err != nil {
			return err
		}
		return nil
	})
	return reservation, err
}

func (r *PostgresIntakeRepository) FinalizeIntake(ctx context.Context, params FinalizeIntakeParams) (CreateIntakeResult, error) {
	var result CreateIntakeResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var request intakeRequestRow
		if err := tx.Raw(`SELECT * FROM knowledge_intake_requests WHERE id = ? FOR UPDATE`, params.Reservation.ID).Scan(&request).Error; err != nil {
			return err
		}
		if request.ID == uuid.Nil {
			return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
		}
		if request.RequestFingerprint != params.Reservation.Fingerprint {
			return domainError("IDEMPOTENCY_KEY_REUSED", "Use a new key for a different upload.", nil, nil)
		}
		if request.State == "completed" {
			return json.Unmarshal(request.ResponseJSON, &result)
		}
		if request.State != "in_progress" && request.State != "unmatched" {
			return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
		}
		if request.PlannedDocumentID != params.Reservation.PlannedDocumentID || request.PlannedVersionID != params.Reservation.PlannedVersionID {
			return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
		}
		if request.Operation == string(OperationCreateDocument) {
			if err := tx.Exec(`
				INSERT INTO knowledge_documents
					(id, title, education_unit_id, category, status, created_by)
				VALUES (?, ?, ?, ?, 'processing', ?)`, params.Reservation.PlannedDocumentID, params.Title, params.EducationUnitID, params.Category, params.Actor.UserID).Error; err != nil {
				return fmt.Errorf("create knowledge document: %w", err)
			}
		} else {
			var document struct {
				ID         uuid.UUID
				UnitID     uuid.UUID
				ArchivedAt *time.Time
			}
			if err := tx.Raw(`SELECT id, education_unit_id AS unit_id, archived_at FROM knowledge_documents WHERE id = ? FOR UPDATE`, params.Reservation.PlannedDocumentID).Scan(&document).Error; err != nil {
				return err
			}
			if document.ID == uuid.Nil {
				return documentNotFound(params.Reservation.PlannedDocumentID)
			}
			if document.ArchivedAt != nil {
				return invalidDocumentTransition(document.ID, "archived")
			}
			if params.EducationUnitID != document.UnitID {
				return domainError("SCOPE_FORBIDDEN", "This item is outside your authorized unit scope.", nil, nil)
			}
		}
		versionNumber := params.Reservation.PlannedVersionNumber
		if versionNumber <= 0 {
			versionNumber = versionNumberFromObjectKey(request.PlannedObjectKey)
		}
		if err := tx.Exec(`
			INSERT INTO knowledge_document_versions
				(id, document_id, version_number, status, source_object_key, original_filename,
				 mime_type, created_by, size_bytes, language, academic_year, valid_from, valid_until, version_notes)
			VALUES (?, ?, ?, 'processing', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			params.Reservation.PlannedVersionID, params.Reservation.PlannedDocumentID, versionNumber,
			request.PlannedObjectKey, params.Filename, params.MIMEType, params.Actor.UserID, params.SizeBytes,
			defaultLanguage(params.Language), params.AcademicYear, params.ValidFrom, params.ValidUntil, params.VersionNotes).Error; err != nil {
			return fmt.Errorf("create knowledge version: %w", err)
		}
		if err := tx.Exec(`INSERT INTO knowledge_ingestion_jobs (version_id, job_kind, state) VALUES (?, ?::varchar, 'queued')`, params.Reservation.PlannedVersionID, jobKindOrDefault(params.JobKind)).Error; err != nil {
			return fmt.Errorf("create knowledge ingestion job: %w", err)
		}
		if err := recomputeDocumentStatus(tx, params.Reservation.PlannedDocumentID); err != nil {
			return err
		}
		docByID, err := r.loadDocumentSummariesByID(tx, params.Reservation.PlannedDocumentID)
		if err != nil {
			return err
		}
		versionByID, err := r.loadVersionSummaries(tx, []uuid.UUID{params.Reservation.PlannedVersionID})
		if err != nil {
			return err
		}
		if len(docByID) == 0 || versionByID[params.Reservation.PlannedVersionID].ID == uuid.Nil {
			return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
		}
		result = CreateIntakeResult{Document: docByID[0], Version: versionByID[params.Reservation.PlannedVersionID]}
		snapshot, _ := json.Marshal(result)
		if err := tx.Exec(`
			UPDATE knowledge_intake_requests SET state = 'completed', document_id = ?, version_id = ?,
				response_status = 201, response_json = ?::jsonb, completed_at = now(), in_progress_until = NULL
			WHERE id = ?`, params.Reservation.PlannedDocumentID, params.Reservation.PlannedVersionID, string(snapshot), params.Reservation.ID).Error; err != nil {
			return fmt.Errorf("complete knowledge intake: %w", err)
		}
		action := "knowledge.version.create"
		resourceID := params.Reservation.PlannedVersionID
		if request.Operation == string(OperationCreateDocument) {
			action = "knowledge.document.create"
			resourceID = params.Reservation.PlannedDocumentID
		}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: action, ResourceType: request.Operation, ResourceID: resourceID, UnitID: params.EducationUnitID, ActorUserID: actorPointer(params.Actor.UserID), Request: params.Request, Metadata: map[string]any{"document_id": params.Reservation.PlannedDocumentID, "version_id": params.Reservation.PlannedVersionID, "file_sha256": request.FileSHA256, "size_bytes": params.SizeBytes, "version_notes": params.VersionNotes}})
	})
	return result, err
}

func (r *PostgresIntakeRepository) MarkIntakeUnmatched(ctx context.Context, id uuid.UUID, fingerprint string) error {
	return r.db.WithContext(ctx).Exec(`UPDATE knowledge_intake_requests SET state = 'unmatched', response_status = NULL, response_json = NULL, completed_at = NULL WHERE id = ? AND request_fingerprint = ? AND state IN ('in_progress', 'unmatched')`, id, fingerprint).Error
}

func (r *PostgresIntakeRepository) LookupIntake(ctx context.Context, actor access.Principal, operation IntakeOperation, documentID *uuid.UUID, key string, policy IntakePolicy) (IntakeLookup, error) {
	scopeKey := "global"
	if operation == OperationCreateVersion {
		if documentID == nil {
			return IntakeLookup{}, domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
		}
		scopeKey = "document:" + documentID.String()
	}
	var row intakeRequestRow
	if err := r.db.WithContext(ctx).Raw(`SELECT * FROM knowledge_intake_requests WHERE created_by = ? AND operation = ? AND scope_key = ? AND idempotency_key = ?`, actor.UserID, operation, scopeKey, key).Scan(&row).Error; err != nil {
		return IntakeLookup{}, err
	}
	if row.ID == uuid.Nil {
		return IntakeLookup{Found: false, Attempts: 0}, nil
	}
	lookup := IntakeLookup{Attempts: row.UploadAttempts}
	switch row.State {
	case "completed":
		state := "completed"
		lookup.Found = true
		lookup.State = &state
		var result CreateIntakeResult
		if len(row.ResponseJSON) == 0 || json.Unmarshal(row.ResponseJSON, &result) != nil {
			return IntakeLookup{}, domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
		}
		lookup.Result = &result
	case "in_progress":
		if row.InProgressUntil != nil && !row.InProgressUntil.After(time.Now().UTC()) {
			var finalCount int
			_ = r.db.WithContext(ctx).Raw(`SELECT count(*) FROM knowledge_document_versions WHERE id = ? AND document_id = ?`, row.PlannedVersionID, row.PlannedDocumentID).Scan(&finalCount).Error
			if finalCount == 0 {
				_ = r.db.WithContext(ctx).Exec(`UPDATE knowledge_intake_requests SET state = 'unmatched' WHERE id = ? AND state = 'in_progress'`, row.ID).Error
				return lookup, nil
			}
		}
		state := "in_progress"
		lookup.Found = true
		lookup.State = &state
	case "unmatched":
	default:
		return IntakeLookup{}, domainError("INTERNAL_ERROR", "An internal error occurred.", nil, nil)
	}
	return lookup, nil
}

func (r *PostgresIntakeRepository) loadDocumentSummariesByID(db *gorm.DB, id uuid.UUID) ([]DocumentSummary, error) {
	rows, err := r.scanDocumentRows(db, documentSummaryBase+` WHERE documents.id = ? AND documents.education_unit_id IS NOT NULL`, id)
	if err != nil {
		return nil, err
	}
	return r.buildDocumentSummaries(db, rows)
}

func versionNumberFromObjectKey(key string) int {
	parts := strings.Split(key, "/")
	for _, part := range parts {
		if strings.HasPrefix(part, "v") {
			var value int
			if _, err := fmt.Sscanf(part, "v%d", &value); err == nil {
				return value
			}
		}
	}
	return 0
}

func actorPointer(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func invalidDocumentTransition(id uuid.UUID, status string) error {
	return domainError("INVALID_STATE_TRANSITION", "Refresh. This action is no longer available.", map[string]any{"document_id": id, "current_status": status}, nil)
}

func recomputeDocumentStatus(tx *gorm.DB, documentID uuid.UUID) error {
	return tx.Exec(`
		UPDATE knowledge_documents AS documents
		SET status = CASE
			WHEN documents.archived_at IS NOT NULL THEN 'archived'
			WHEN EXISTS (SELECT 1 FROM knowledge_document_versions AS published WHERE published.document_id = documents.id AND published.status = 'published') THEN 'published'
			ELSE COALESCE((
				SELECT CASE latest.status
					WHEN 'processing' THEN 'processing' WHEN 'pending_review' THEN 'pending_review'
					WHEN 'approved' THEN 'approved' WHEN 'rejected' THEN 'rejected'
					WHEN 'failed' THEN 'failed' WHEN 'published' THEN 'published' ELSE 'draft' END
				FROM knowledge_document_versions AS latest WHERE latest.document_id = documents.id
				ORDER BY latest.version_number DESC, latest.id DESC LIMIT 1
			), 'draft') END
		WHERE documents.id = ?`, documentID).Error
}

func lockVersion(tx *gorm.DB, documentID, versionID uuid.UUID) (VersionScope, error) {
	var document struct {
		DocumentID       uuid.UUID
		UnitID           uuid.UUID
		DocumentRevision int
		DocumentStatus   string
		ArchivedAt       *time.Time
	}
	// Always lock document then version, then job. Archive locks the document
	// first, so a single join lock could invert the order under a versions-first plan.
	if err := tx.Raw(`
		SELECT id AS document_id, education_unit_id AS unit_id, revision AS document_revision,
			status AS document_status, archived_at
		FROM knowledge_documents WHERE id = ? FOR UPDATE`, documentID).Scan(&document).Error; err != nil {
		return VersionScope{}, err
	}
	if document.DocumentID == uuid.Nil {
		return VersionScope{}, versionNotFound(documentID, versionID)
	}
	if document.ArchivedAt != nil {
		return VersionScope{}, invalidDocumentTransition(documentID, "archived")
	}
	var row struct {
		VersionNumber      int
		VersionStatus      string
		VersionRevision    int
		Extraction         *string
		ExtractionMetadata []byte
		ValidFrom          *time.Time
		ValidUntil         *time.Time
		PreviousHash       *string
	}
	if err := tx.Raw(`
		SELECT version_number, status AS version_status, revision AS version_revision,
			extraction, extraction_metadata, valid_from, valid_until,
			previous_extraction_sha256 AS previous_hash
		FROM knowledge_document_versions
		WHERE document_id = ? AND id = ? FOR UPDATE`, documentID, versionID).Scan(&row).Error; err != nil {
		return VersionScope{}, err
	}
	if row.VersionNumber == 0 {
		return VersionScope{}, versionNotFound(documentID, versionID)
	}
	return VersionScope{DocumentScope: DocumentScope{DocumentID: document.DocumentID, UnitID: document.UnitID, Revision: document.DocumentRevision, Status: document.DocumentStatus}, VersionID: versionID, VersionNumber: row.VersionNumber, VersionStatus: row.VersionStatus, VersionRevision: row.VersionRevision, Extraction: row.Extraction, ExtractionMetadata: row.ExtractionMetadata, ValidFrom: row.ValidFrom, ValidUntil: row.ValidUntil}, nil
}

func (r *PostgresIntakeRepository) UpdateExtraction(ctx context.Context, params UpdateExtractionParams) (ExtractionUpdateResult, error) {
	var result ExtractionUpdateResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope, err := lockVersion(tx, params.DocumentID, params.VersionID)
		if err != nil {
			return err
		}
		if scope.VersionRevision != params.ExpectedRevision {
			return revisionConflict(scope, params.ExpectedRevision)
		}
		if scope.VersionStatus != "pending_review" && scope.VersionStatus != "approved" {
			return stateConflict(scope, params.ExpectedRevision)
		}
		previousHash := hashNullableText(scope.Extraction)
		metadata := decodeExtractionMetadata(scope.ExtractionMetadata, scope.Extraction)
		now := time.Now().UTC()
		actorID := params.Actor.UserID
		metadata.Extractor = "manual-v1"
		metadata.ExtractorVersion = "1"
		metadata.ContentSHA256 = params.ContentSHA256
		metadata.ExtractionCharCount = utf8.RuneCountInString(params.Text)
		metadata.ExtractionByteCount = int64(len(params.Text))
		metadata.ManualEditedBy = &actorID
		metadata.ManualEditedAt = &now
		metadata.LatestExtractionTransitionReason = &params.Reason
		metadata.DiscardedManualEdit = false
		if metadata.Warnings == nil {
			metadata.Warnings = []ExtractionWarning{}
		}
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return err
		}
		if err := tx.Exec(`
			UPDATE knowledge_document_versions
			SET extraction = ?, extraction_char_count = ?, extraction_byte_count = ?,
				extraction_metadata = ?::jsonb, extracted_at = now(), status = 'pending_review',
				reviewed_by = CASE WHEN status = 'approved' THEN NULL ELSE reviewed_by END,
				approved_at = CASE WHEN status = 'approved' THEN NULL ELSE approved_at END,
				failure_code = NULL, latest_extraction_transition_reason = ?, revision = revision + 1
			WHERE id = ?`, params.Text, utf8.RuneCountInString(params.Text), len(params.Text), string(encoded), params.Reason, params.VersionID).Error; err != nil {
			return err
		}
		if err := recomputeDocumentStatus(tx, params.DocumentID); err != nil {
			return err
		}
		versions, err := r.loadVersionSummaries(tx, []uuid.UUID{params.VersionID})
		if err != nil {
			return err
		}
		result = ExtractionUpdateResult{Version: versions[params.VersionID], PreviousSHA256: previousHash, ContentSHA256: params.ContentSHA256, Reason: params.Reason}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.extraction.update", ResourceType: "knowledge_version", ResourceID: params.VersionID, UnitID: scope.UnitID, ActorUserID: actorPointer(params.Actor.UserID), Request: params.Request, Metadata: map[string]any{"document_id": params.DocumentID, "previous_sha256": nullableString(previousHash), "content_sha256": params.ContentSHA256, "reason": params.Reason}})
	})
	return result, err
}

func (r *PostgresIntakeRepository) ReviewVersion(ctx context.Context, params ReviewParams) (ReviewResult, error) {
	var result ReviewResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope, err := lockVersion(tx, params.DocumentID, params.VersionID)
		if err != nil {
			return err
		}
		if scope.VersionRevision != params.ExpectedRevision {
			return revisionConflict(scope, params.ExpectedRevision)
		}
		if scope.VersionStatus != "pending_review" {
			return stateConflict(scope, params.ExpectedRevision)
		}
		newStatus := "pending_review"
		var approvedAt any
		switch params.Decision {
		case ReviewApproved:
			newStatus = "approved"
			approvedAt = time.Now().UTC()
		case ReviewChangesRequested:
			newStatus = "pending_review"
			approvedAt = nil
		case ReviewRejected:
			newStatus = "rejected"
			approvedAt = nil
		default:
			return domainError("INVALID_DECISION", "Choose approve, request changes, or reject.", nil, nil)
		}
		reviewID := uuid.New()
		var createdAt time.Time
		if err := tx.Raw(`INSERT INTO knowledge_reviews (id, version_id, reviewer_id, decision, notes) VALUES (?, ?, ?, ?, ?) RETURNING created_at`, reviewID, params.VersionID, params.Actor.UserID, string(params.Decision), params.Notes).Scan(&createdAt).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE knowledge_document_versions SET status = ?, reviewed_by = ?, approved_at = ?, revision = revision + 1 WHERE id = ?`, newStatus, params.Actor.UserID, approvedAt, params.VersionID).Error; err != nil {
			return err
		}
		if err := recomputeDocumentStatus(tx, params.DocumentID); err != nil {
			return err
		}
		versions, err := r.loadVersionSummaries(tx, []uuid.UUID{params.VersionID})
		if err != nil {
			return err
		}
		result = ReviewResult{Version: versions[params.VersionID], Review: ReviewSummary{Decision: params.Decision, Notes: params.Notes, ReviewerID: params.Actor.UserID, ReviewerDisplayName: params.Actor.DisplayName, CreatedAt: createdAt}}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.review." + string(params.Decision), ResourceType: "knowledge_version", ResourceID: params.VersionID, UnitID: scope.UnitID, ActorUserID: actorPointer(params.Actor.UserID), Request: params.Request, Metadata: map[string]any{"document_id": params.DocumentID, "review_id": reviewID, "decision": params.Decision, "notes": params.Notes}})
	})
	return result, err
}

func revisionConflict(scope VersionScope, expected int) error {
	return domainError("REVISION_CONFLICT", "This item changed after it was loaded. Reload and retry.", map[string]any{"resource_type": "version", "current_revision": scope.VersionRevision, "expected_revision": expected, "current_status": scope.VersionStatus, "latest_version_status": scope.LatestVersionStatus}, nil)
}

func stateConflict(scope VersionScope, expected int) error {
	return domainError("INVALID_STATE_TRANSITION", "Refresh. This action is no longer available.", map[string]any{"current_revision": scope.VersionRevision, "expected_revision": expected, "current_status": scope.VersionStatus, "latest_version_status": scope.LatestVersionStatus}, nil)
}

func hashNullableText(text *string) *string {
	if text == nil {
		return nil
	}
	hash := sha256Hex([]byte(*text))
	return &hash
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func (r *PostgresIntakeRepository) PublishVersion(ctx context.Context, params PublishParams) (VersionResult, error) {
	var result VersionResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope, err := lockVersion(tx, params.DocumentID, params.VersionID)
		if err != nil {
			return err
		}
		if scope.VersionRevision != params.ExpectedRevision {
			return revisionConflict(scope, params.ExpectedRevision)
		}
		if scope.VersionStatus != "approved" {
			return stateConflict(scope, params.ExpectedRevision)
		}
		if err := validateValidity(params.ValidFrom, params.ValidUntil); err != nil {
			return err
		}
		if scope.Extraction == nil || strings.TrimSpace(*scope.Extraction) == "" {
			return domainError("EXTRACTION_EMPTY", "The extraction is empty.", map[string]any{"version_id": params.VersionID}, nil)
		}
		if sha256Hex([]byte(*scope.Extraction)) != params.ContentSHA256 {
			return domainError("REVISION_CONFLICT", "The extraction changed before publish.", map[string]any{"expected_content_sha256": params.ContentSHA256}, nil)
		}
		if len(params.Chunks) == 0 {
			return domainError("EXTRACTION_EMPTY", "The extraction is empty.", nil, nil)
		}
		if err := tx.Exec(`UPDATE knowledge_document_versions SET valid_from = ?, valid_until = ? WHERE id = ? AND status = 'approved'`, params.ValidFrom, params.ValidUntil, params.VersionID).Error; err != nil {
			return err
		}
		var previousPublishedID *uuid.UUID
		var candidateIDValue string
		if err := tx.Raw(`SELECT id FROM knowledge_document_versions WHERE document_id = ? AND status = 'published' ORDER BY version_number DESC, id DESC LIMIT 1`, params.DocumentID).Scan(&candidateIDValue).Error; err != nil {
			return err
		}
		if candidateIDValue != "" {
			candidateID, parseErr := uuid.Parse(candidateIDValue)
			if parseErr != nil {
				return parseErr
			}
			previousPublishedID = &candidateID
		}
		if err := tx.Exec(`UPDATE knowledge_document_versions SET status = 'superseded', superseded_at = now(), revision = revision + 1 WHERE document_id = ? AND status = 'published' AND id <> ?`, params.DocumentID, params.VersionID).Error; err != nil {
			return err
		}
		if r.afterSupersede != nil {
			if err := r.afterSupersede(tx); err != nil {
				return err
			}
		}
		chunkIDs := make([]uuid.UUID, 0, len(params.Chunks))
		for _, chunk := range params.Chunks {
			chunkID := uuid.New()
			metadata, _ := json.Marshal(map[string]any{"char_offset": chunk.CharOffset, "extractor": "publish-v1"})
			if err := tx.Exec(`INSERT INTO knowledge_chunks (id, version_id, sequence, content, metadata, embedding) VALUES (?, ?, ?, ?, ?::jsonb, NULL)`, chunkID, params.VersionID, chunk.Sequence, chunk.Content, string(metadata)).Error; err != nil {
				return fmt.Errorf("insert published knowledge chunk: %w", err)
			}
			chunkIDs = append(chunkIDs, chunkID)
		}
		if r.afterPublishChunks != nil {
			if err := r.afterPublishChunks(tx); err != nil {
				return err
			}
		}
		for index, chunkID := range chunkIDs {
			if err := enqueueEmbeddingJobsForChunk(tx, chunkID, params.Chunks[index].Content, r.embeddingMaxAttemptsValue()); err != nil {
				return err
			}
		}
		if err := tx.Exec(`UPDATE knowledge_document_versions SET status = 'published', published_by = ?, published_at = now(), revision = revision + 1, failure_code = NULL WHERE id = ?`, params.Actor.UserID, params.VersionID).Error; err != nil {
			return err
		}
		if err := recomputeDocumentStatus(tx, params.DocumentID); err != nil {
			return err
		}
		versions, err := r.loadVersionSummaries(tx, []uuid.UUID{params.VersionID})
		if err != nil {
			return err
		}
		published := versions[params.VersionID]
		result = VersionResult{Version: published, PublishedVersion: &published}
		metadata := map[string]any{"document_id": params.DocumentID, "content_sha256": params.ContentSHA256, "chunk_count": len(params.Chunks), "previous_published_version_id": previousPublishedID}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.version.publish", ResourceType: "knowledge_version", ResourceID: params.VersionID, UnitID: scope.UnitID, ActorUserID: actorPointer(params.Actor.UserID), Request: params.Request, Metadata: metadata})
	})
	return result, err
}

func (r *PostgresIntakeRepository) ReprocessVersion(ctx context.Context, params ReprocessParams) (ReprocessResult, error) {
	var result ReprocessResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope, err := lockVersion(tx, params.DocumentID, params.VersionID)
		if err != nil {
			return err
		}
		if scope.VersionRevision != params.ExpectedRevision {
			return revisionConflict(scope, params.ExpectedRevision)
		}
		if scope.VersionStatus != "failed" && scope.VersionStatus != "pending_review" && scope.VersionStatus != "approved" {
			return stateConflict(scope, params.ExpectedRevision)
		}
		previousHash := hashNullableText(scope.Extraction)
		metadata := decodeExtractionMetadata(scope.ExtractionMetadata, scope.Extraction)
		discardedManual := metadata.Extractor == "manual-v1"
		reason := "reprocess"
		metadata = ExtractionMetadata{Extractor: "legacy", Warnings: []ExtractionWarning{}, LatestExtractionTransitionReason: &reason, DiscardedManualEdit: discardedManual}
		encoded, _ := json.Marshal(metadata)
		if err := tx.Exec(`
			UPDATE knowledge_document_versions
			SET status = 'processing', extraction = NULL, extraction_metadata = ?::jsonb,
				extraction_char_count = NULL, extraction_byte_count = NULL, extracted_at = NULL,
				failure_code = NULL, reviewed_by = NULL, approved_at = NULL,
				previous_extraction_sha256 = ?, latest_extraction_transition_reason = 'reprocess',
				revision = revision + 1
			WHERE id = ?`, string(encoded), previousHash, params.VersionID).Error; err != nil {
			return err
		}
		var mimeType string
		if err := tx.Raw(`SELECT mime_type FROM knowledge_document_versions WHERE id = ?`, params.VersionID).Scan(&mimeType).Error; err != nil {
			return err
		}
		jobID := uuid.New()
		if err := tx.Exec(`INSERT INTO knowledge_ingestion_jobs (id, version_id, job_kind, state) VALUES (?, ?, ?::varchar, 'queued')`, jobID, params.VersionID, jobKindForMIME(mimeType)).Error; err != nil {
			return fmt.Errorf("enqueue reprocess job: %w", err)
		}
		if err := recomputeDocumentStatus(tx, params.DocumentID); err != nil {
			return err
		}
		versions, err := r.loadVersionSummaries(tx, []uuid.UUID{params.VersionID})
		if err != nil {
			return err
		}
		var job struct {
			ID                     uuid.UUID
			Kind, State            string
			Attempts, MaxAttempts  int
			AvailableAt, UpdatedAt time.Time
			LeaseExpiresAt         *time.Time
			LastErrorCode          *string
			CreatedAt              time.Time
		}
		if err := tx.Raw(`SELECT id, job_kind AS kind, state, attempts, max_attempts, available_at, lease_expires_at, last_error_code, updated_at, created_at FROM knowledge_ingestion_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			return err
		}
		result = ReprocessResult{Version: versions[params.VersionID], DiscardedManualEdit: discardedManual, Job: IngestionJobSummary{ID: job.ID, Kind: job.Kind, State: JobState(job.State), Attempts: job.Attempts, MaxAttempts: job.MaxAttempts, AvailableAt: job.AvailableAt, LeaseExpiresAt: job.LeaseExpiresAt, LastErrorCode: job.LastErrorCode, UpdatedAt: job.UpdatedAt, AgeSeconds: max(0, int64(time.Since(job.CreatedAt).Seconds()))}}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.version.reprocess", ResourceType: "knowledge_version", ResourceID: params.VersionID, UnitID: scope.UnitID, ActorUserID: actorPointer(params.Actor.UserID), Request: params.Request, Metadata: map[string]any{"document_id": params.DocumentID, "previous_sha256": nullableString(previousHash), "discarded_manual_edit": discardedManual, "job_id": jobID}})
	})
	return result, err
}

func (r *PostgresIntakeRepository) ArchiveDocument(ctx context.Context, params ArchiveParams) (ArchiveResult, error) {
	var result ArchiveResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var document struct {
			ID         uuid.UUID
			UnitID     uuid.UUID
			Revision   int
			Status     string
			ArchivedAt *time.Time
		}
		if err := tx.Raw(`SELECT id, education_unit_id AS unit_id, revision, status, archived_at FROM knowledge_documents WHERE id = ? FOR UPDATE`, params.DocumentID).Scan(&document).Error; err != nil {
			return err
		}
		if document.ID == uuid.Nil {
			return documentNotFound(params.DocumentID)
		}
		if document.ArchivedAt != nil || document.Status == "archived" {
			return invalidDocumentTransition(document.ID, "archived")
		}
		if document.Revision != params.ExpectedRevision {
			return domainError("REVISION_CONFLICT", "This item changed after it was loaded. Reload and retry.", map[string]any{"resource_type": "document", "current_revision": document.Revision, "expected_revision": params.ExpectedRevision, "current_status": document.Status}, nil)
		}
		if r.afterArchiveDocumentLock != nil {
			if err := r.afterArchiveDocumentLock(tx); err != nil {
				return err
			}
		}
		var prior []struct {
			ID     uuid.UUID
			Status string
		}
		if err := tx.Raw(`SELECT id, status FROM knowledge_document_versions WHERE document_id = ? ORDER BY version_number`, params.DocumentID).Scan(&prior).Error; err != nil {
			return err
		}
		var archivedIDs []uuid.UUID
		for _, version := range prior {
			switch version.Status {
			case "processing", "pending_review", "approved", "failed", "published":
				archivedIDs = append(archivedIDs, version.ID)
			}
		}
		if len(archivedIDs) > 0 {
			if err := tx.Exec(`UPDATE knowledge_document_versions SET status = 'archived', archived_at = now(), revision = revision + 1 WHERE id IN ? AND status IN ('processing','pending_review','approved','failed','published')`, archivedIDs).Error; err != nil {
				return err
			}
		}
		var cancelledJobIDValues []string
		if err := tx.Raw(`UPDATE knowledge_ingestion_jobs SET state = 'cancelled', fencing_generation = fencing_generation + 1, lease_owner = NULL, lease_expires_at = NULL, finished_at = now() WHERE version_id IN (SELECT id FROM knowledge_document_versions WHERE document_id = ?) AND state IN ('queued','leased') RETURNING id`, params.DocumentID).Scan(&cancelledJobIDValues).Error; err != nil {
			return err
		}
		cancelledJobIDs := make([]uuid.UUID, 0, len(cancelledJobIDValues))
		for _, value := range cancelledJobIDValues {
			id, parseErr := uuid.Parse(value)
			if parseErr != nil {
				return parseErr
			}
			cancelledJobIDs = append(cancelledJobIDs, id)
		}
		if err := tx.Exec(`UPDATE knowledge_documents SET archived_at = now(), archived_by = ?, archive_reason = ?, revision = revision + 1 WHERE id = ?`, params.Actor.UserID, params.Reason, params.DocumentID).Error; err != nil {
			return err
		}
		if err := recomputeDocumentStatus(tx, params.DocumentID); err != nil {
			return err
		}
		documents, err := r.loadDocumentSummariesByID(tx, params.DocumentID)
		if err != nil {
			return err
		}
		if len(documents) == 0 {
			return documentNotFound(params.DocumentID)
		}
		result = ArchiveResult{Document: documents[0], ArchivedVersionIDs: nonNilUUIDs(archivedIDs), CancelledJobIDs: nonNilUUIDs(cancelledJobIDs), ArchiveReason: params.Reason}
		priorStates := make([]map[string]string, 0, len(prior))
		for _, version := range prior {
			priorStates = append(priorStates, map[string]string{"version_id": version.ID.String(), "status": version.Status})
		}
		return recordKnowledgeAudit(tx, knowledgeAuditParams{Action: "knowledge.document.archive", ResourceType: "knowledge_document", ResourceID: params.DocumentID, UnitID: document.UnitID, ActorUserID: actorPointer(params.Actor.UserID), Request: params.Request, Metadata: map[string]any{"reason": params.Reason, "prior_version_states": priorStates, "archived_version_ids": archivedIDs, "cancelled_job_ids": cancelledJobIDs}})
	})
	return result, err
}

func nonNilUUIDs(values []uuid.UUID) []uuid.UUID {
	if values == nil {
		return []uuid.UUID{}
	}
	return values
}
