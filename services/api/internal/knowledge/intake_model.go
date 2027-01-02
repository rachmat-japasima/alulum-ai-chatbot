package knowledge

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

const (
	PermissionCreate  = "knowledge.create"
	PermissionReview  = "knowledge.review"
	PermissionPublish = "knowledge.publish"

	ExtractionDefaultLimit = 50_000
	ExtractionMaximumLimit = 1_000_000
	MaxReviewNotesRunes    = 2_000
	MaxReasonRunes         = 500
	MinReasonRunes         = 3
	MaxMetadataFieldRunes  = 16
	ReviewHistoryLimit     = 100
)

type IntakeOperation string

const (
	OperationCreateDocument IntakeOperation = "create_document"
	OperationCreateVersion  IntakeOperation = "create_version"
)

type ReviewDecision string

const (
	ReviewApproved         ReviewDecision = "approved"
	ReviewChangesRequested ReviewDecision = "changes_requested"
	ReviewRejected         ReviewDecision = "rejected"
)

type JobState string

const (
	JobQueued    JobState = "queued"
	JobLeased    JobState = "leased"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

const (
	FailureUnsupportedType   = "UNSUPPORTED_TYPE"
	FailureExtractCorrupt    = "EXTRACT_CORRUPT"
	FailureExtractEmpty      = "EXTRACT_EMPTY"
	FailureExtractTooLarge   = "EXTRACT_TOO_LARGE"
	FailureSourceUnavailable = "SOURCE_UNAVAILABLE"
	FailureInternal          = "INTERNAL"

	FailurePDFEncrypted        = "PDF_ENCRYPTED"
	FailurePDFCorrupt          = "PDF_CORRUPT"
	FailurePDFPageLimit        = "PDF_PAGE_LIMIT"
	FailurePDFToolFailed       = "PDF_TOOL_FAILED"
	FailurePDFRenderFailed     = "PDF_RENDER_FAILED"
	FailureImagePixelLimit     = "IMAGE_PIXEL_LIMIT"
	FailureImageDecodeError    = "IMAGE_DECODE_ERROR"
	FailureOCRDisabled         = "OCR_DISABLED"
	FailureOCRTimeout          = "OCR_TIMEOUT"
	FailureOCRRateLimited      = "OCR_RATE_LIMITED"
	FailureOCRUpstream         = "OCR_UPSTREAM_UNAVAILABLE"
	FailureOCRAuthFailed       = "OCR_AUTH_FAILED"
	FailureOCRContentBlocked   = "OCR_CONTENT_BLOCKED"
	FailureOCRRequestRejected  = "OCR_REQUEST_REJECTED"
	FailureOCRResponseInvalid  = "OCR_RESPONSE_INVALID"
	FailureOCRResponseTooLarge = "OCR_RESPONSE_TOO_LARGE"
	FailureOCRTextTruncated    = "OCR_TEXT_TRUNCATED"
	FailureOCRJobTimeout       = "OCR_JOB_TIMEOUT"
	FailureOCRTierMismatch     = "OCR_TIER_MISMATCH"
	FailureOCRCostLimit        = "OCR_COST_LIMIT"
)

// FailureCodes is the exact stable persisted failure vocabulary owned by the
// knowledge layer. Server code must never persist a raw error or arbitrary
// string in failure_code/last_error_code.
var FailureCodes = []string{
	FailureUnsupportedType, FailureExtractCorrupt, FailureExtractEmpty, FailureExtractTooLarge, FailureSourceUnavailable, FailureInternal,
	FailurePDFEncrypted, FailurePDFCorrupt, FailurePDFPageLimit, FailurePDFToolFailed, FailurePDFRenderFailed,
	FailureImagePixelLimit, FailureImageDecodeError,
	FailureOCRDisabled, FailureOCRTimeout, FailureOCRRateLimited, FailureOCRUpstream, FailureOCRAuthFailed,
	FailureOCRContentBlocked, FailureOCRRequestRejected, FailureOCRResponseInvalid, FailureOCRResponseTooLarge,
	FailureOCRTextTruncated, FailureOCRJobTimeout, FailureOCRTierMismatch, FailureOCRCostLimit,
}

type RequestMeta struct {
	RequestID string
	TraceID   string
}

// DomainError carries a stable API code and optional safe details.
type DomainError struct {
	Code    string
	Message string
	Details map[string]any
	Cause   error
}

func (e *DomainError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

func (e *DomainError) Unwrap() error { return e.Cause }

func domainError(code, message string, details map[string]any, cause error) error {
	return &DomainError{Code: code, Message: message, Details: details, Cause: cause}
}

func DomainErrorCode(err error) (string, bool) {
	var typed *DomainError
	if !errors.As(err, &typed) {
		return "", false
	}
	return typed.Code, true
}

func domainErrorFrom(err error) error {
	if err == nil {
		return nil
	}
	var typed *DomainError
	if errors.As(err, &typed) {
		return err
	}
	if code, ok := ErrorCodeOf(err); ok {
		return domainError(string(code), safeKnowledgeErrorMessage(string(code)), nil, err)
	}
	return domainError("INTERNAL_ERROR", "An internal error occurred.", nil, err)
}

func safeKnowledgeErrorMessage(code string) string {
	switch code {
	case "FILE_TOO_LARGE":
		return "The source file is too large."
	case "REQUEST_TOO_LARGE":
		return "The upload form is too large."
	case "UNSUPPORTED_FILE_TYPE":
		return "Upload a supported source format."
	case "IMAGE_PIXEL_LIMIT":
		return "The image dimensions exceed the allowed limit."
	case "IMAGE_DECODE_ERROR":
		return "The image could not be decoded."
	case "PREVIEW_NOT_SUPPORTED":
		return "This source format does not have an image preview."
	case "INVALID_FILE_ENCODING":
		return "The file encoding is invalid."
	case "EXTRACTION_TOO_LARGE":
		return "The extraction is too large."
	case "EXTRACTION_EMPTY":
		return "The extraction is empty."
	case "EXTRACTION_CHUNK_LIMIT":
		return "The extraction exceeds the publish chunk limit."
	case "SOURCE_OBJECT_NOT_FOUND":
		return "The source file is missing."
	case "STORAGE_UNAVAILABLE":
		return "Knowledge storage is unavailable."
	case "STORAGE_INTEGRITY_ERROR":
		return "The source requires administrator attention."
	default:
		return "The request is invalid."
	}
}

type IngestionJobSummary struct {
	ID             uuid.UUID  `json:"id"`
	Kind           string     `json:"kind"`
	State          JobState   `json:"state"`
	Attempts       int        `json:"attempts"`
	MaxAttempts    int        `json:"max_attempts"`
	AvailableAt    time.Time  `json:"available_at"`
	LeaseExpiresAt *time.Time `json:"lease_expires_at"`
	LastErrorCode  *string    `json:"last_error_code"`
	UpdatedAt      time.Time  `json:"updated_at"`
	AgeSeconds     int64      `json:"age_seconds"`
	Attention      bool       `json:"attention"`
}

type VersionSummary struct {
	ID                     uuid.UUID            `json:"id"`
	DocumentID             uuid.UUID            `json:"document_id"`
	VersionNumber          int                  `json:"version_number"`
	Status                 string               `json:"status"`
	OriginalFilename       string               `json:"original_filename"`
	MIMEType               string               `json:"mime_type"`
	SizeBytes              *int64               `json:"size_bytes"`
	ExtractionCharCount    *int                 `json:"extraction_char_count"`
	ExtractionByteCount    *int64               `json:"extraction_byte_count"`
	Language               string               `json:"language"`
	Revision               int                  `json:"revision"`
	CreatedBy              uuid.UUID            `json:"created_by"`
	CreatedAt              time.Time            `json:"created_at"`
	UpdatedAt              time.Time            `json:"updated_at"`
	CreatedByDisplayName   string               `json:"created_by_display_name"`
	AcademicYear           *string              `json:"academic_year"`
	ValidFrom              *time.Time           `json:"valid_from"`
	ValidUntil             *time.Time           `json:"valid_until"`
	FailureCode            *string              `json:"failure_code"`
	ExtractedAt            *time.Time           `json:"extracted_at"`
	ApprovedAt             *time.Time           `json:"approved_at"`
	PublishedAt            *time.Time           `json:"published_at"`
	SupersededAt           *time.Time           `json:"superseded_at"`
	ArchivedAt             *time.Time           `json:"archived_at"`
	ReviewedBy             *uuid.UUID           `json:"reviewed_by"`
	ReviewedByDisplayName  *string              `json:"reviewed_by_display_name"`
	PublishedBy            *uuid.UUID           `json:"published_by"`
	PublishedByDisplayName *string              `json:"published_by_display_name"`
	LatestJob              *IngestionJobSummary `json:"latest_job"`
	ContentSHA256          *string              `json:"content_sha256"`
	VersionNotes           *string              `json:"version_notes"`
}

type VersionDetail struct {
	VersionSummary
	ExtractionMetadata       ExtractionMetadata `json:"extraction_metadata"`
	LastReview               *ReviewSummary     `json:"last_review"`
	Reviews                  []ReviewSummary    `json:"reviews"`
	ReviewCount              int                `json:"review_count"`
	PreviousExtractionSHA256 *string            `json:"previous_extraction_sha256"`
}

type DocumentSummary struct {
	ID                   uuid.UUID       `json:"id"`
	Title                string          `json:"title"`
	Category             string          `json:"category"`
	EducationUnitID      uuid.UUID       `json:"education_unit_id"`
	Status               string          `json:"status"`
	Revision             int             `json:"revision"`
	CreatedBy            uuid.UUID       `json:"created_by"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
	ArchivedAt           *time.Time      `json:"archived_at"`
	LatestVersion        VersionSummary  `json:"latest_version"`
	PublishedVersion     *VersionSummary `json:"published_version"`
	LatestVersionStatus  string          `json:"latest_version_status"`
	HasPublishedVersion  bool            `json:"has_published_version"`
	VersionCount         int             `json:"version_count"`
	ArchiveReason        *string         `json:"archive_reason"`
	LatestReviewDecision *ReviewDecision `json:"latest_review_decision"`
}

type ArchiveDetail struct {
	ArchivedBy *uuid.UUID `json:"archived_by"`
}

type DocumentDetail struct {
	DocumentSummary
	LatestReview             *ReviewSummary     `json:"latest_review"`
	LatestExtractionMetadata ExtractionMetadata `json:"latest_extraction_metadata"`
	Archive                  *ArchiveDetail     `json:"archive"`
}

type ReviewSummary struct {
	Decision            ReviewDecision `json:"decision"`
	Notes               string         `json:"notes"`
	ReviewerID          uuid.UUID      `json:"reviewer_id"`
	ReviewerDisplayName string         `json:"reviewer_display_name"`
	CreatedAt           time.Time      `json:"created_at"`
}

type ExtractionWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ExtractionMedia struct {
	Kind              string `json:"kind"`
	Format            string `json:"format"`
	PageCount         int    `json:"page_count"`
	Width             *int   `json:"width"`
	Height            *int   `json:"height"`
	EmbeddedTextPages int    `json:"embedded_text_pages"`
	OCRPages          int    `json:"ocr_pages"`
	OCREmptyPages     int    `json:"ocr_empty_pages"`
}

type ExtractionOCR struct {
	Provider          string   `json:"provider"`
	Purpose           string   `json:"purpose"`
	Attempts          int      `json:"attempts"`
	SucceededPages    int      `json:"succeeded_pages"`
	InputTokens       int64    `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	Model             string   `json:"model,omitempty"`
	ServiceTier       string   `json:"service_tier,omitempty"`
	CachedInputTokens *int64   `json:"cached_input_tokens,omitempty"`
	EnergyJoules      *float64 `json:"energy_joules,omitempty"`
	EstimatedCostUSD  *float64 `json:"estimated_cost_usd,omitempty"`
}

type ExtractionMetadata struct {
	Extractor                        string              `json:"extractor"`
	ExtractorVersion                 string              `json:"extractor_version"`
	ContentSHA256                    string              `json:"content_sha256"`
	ExtractionCharCount              int                 `json:"extraction_char_count"`
	ExtractionByteCount              int64               `json:"extraction_byte_count"`
	Warnings                         []ExtractionWarning `json:"warnings"`
	ManualEditedBy                   *uuid.UUID          `json:"manual_edited_by"`
	ManualEditedAt                   *time.Time          `json:"manual_edited_at"`
	LatestExtractionTransitionReason *string             `json:"latest_extraction_transition_reason"`
	DiscardedManualEdit              bool                `json:"discarded_manual_edit"`
	Media                            *ExtractionMedia    `json:"media,omitempty"`
	OCR                              *ExtractionOCR      `json:"ocr,omitempty"`
}

type ExtractionPreview struct {
	VersionID     uuid.UUID `json:"version_id"`
	Revision      int       `json:"revision"`
	ContentSHA256 string    `json:"content_sha256"`
	Offset        int       `json:"offset"`
	Limit         int       `json:"limit"`
	TotalChars    int       `json:"total_chars"`
	Text          string    `json:"text"`
	HasMore       bool      `json:"has_more"`
	NextOffset    *int      `json:"next_offset"`
}

type Pagination struct {
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
	Total  int64 `json:"total"`
}

type PageMeta struct {
	RequestID  string     `json:"request_id"`
	TraceID    string     `json:"trace_id"`
	Pagination Pagination `json:"pagination"`
}

type DocumentPage struct {
	Data []DocumentSummary `json:"data"`
	Meta PageMeta          `json:"meta"`
}

type VersionPage struct {
	Data []VersionSummary `json:"data"`
	Meta PageMeta         `json:"meta"`
}

type CreateIntakeResult struct {
	Document DocumentSummary `json:"document"`
	Version  VersionSummary  `json:"version"`
	Replayed bool            `json:"-"`
}

type ExtractionUpdateResult struct {
	Version        VersionSummary `json:"version"`
	PreviousSHA256 *string        `json:"previous_sha256"`
	ContentSHA256  string         `json:"content_sha256"`
	Reason         string         `json:"reason"`
}

type ReviewResult struct {
	Version VersionSummary `json:"version"`
	Review  ReviewSummary  `json:"review"`
}

type VersionResult struct {
	Version          VersionSummary  `json:"version"`
	PublishedVersion *VersionSummary `json:"published_version"`
}

type ReprocessResult struct {
	Version             VersionSummary      `json:"version"`
	DiscardedManualEdit bool                `json:"discarded_manual_edit"`
	Job                 IngestionJobSummary `json:"job"`
}

type ArchiveResult struct {
	Document           DocumentSummary `json:"document"`
	ArchivedVersionIDs []uuid.UUID     `json:"archived_version_ids"`
	CancelledJobIDs    []uuid.UUID     `json:"cancelled_job_ids"`
	ArchiveReason      string          `json:"archive_reason"`
}

type IntakeLookup struct {
	Found    bool                `json:"found"`
	State    *string             `json:"state"`
	Attempts int                 `json:"attempts"`
	Result   *CreateIntakeResult `json:"result"`
}

type IntakePolicyView struct {
	SupportedFormats         []string `json:"supported_formats"`
	MaxFileBytes             int64    `json:"max_file_bytes"`
	MaxMultipartRequestBytes int64    `json:"max_multipart_request_bytes"`
	MaxExtractionBytes       int64    `json:"max_extraction_bytes"`
	MaxExtractionRunes       int      `json:"max_extraction_runes"`
	MaxExtractionJSONBytes   int64    `json:"max_extraction_json_bytes"`
	ExtractionDefaultLimit   int      `json:"extraction_default_limit"`
	ExtractionMaxLimit       int      `json:"extraction_max_limit"`
	BodyReadTimeoutMS        int64    `json:"body_read_timeout_ms"`
	MaxUploadAttempts        int      `json:"max_upload_attempts"`
	OCREnabled               bool     `json:"ocr_enabled"`
	MaxImagePixels           int64    `json:"max_image_pixels"`
	MaxImageSidePX           int      `json:"max_image_side_px"`
	MaxPDFPages              int      `json:"max_pdf_pages"`
	MaxOCRPagesPerVersion    int      `json:"max_ocr_pages_per_version"`
	OCRPageTimeoutMS         int64    `json:"ocr_page_timeout_ms"`
	OCRJobTimeoutMS          int64    `json:"ocr_job_timeout_ms"`
	MaxOCRResponseBytes      int64    `json:"max_ocr_response_bytes"`
}

type SourceLookup struct {
	DocumentID uuid.UUID
	VersionID  uuid.UUID
	UnitID     uuid.UUID
	ObjectKey  string
	Filename   string
	MIMEType   string
	SizeBytes  *int64
}

type DocumentScope struct {
	DocumentID            uuid.UUID
	UnitID                uuid.UUID
	Revision              int
	Status                string
	LatestVersionID       uuid.UUID
	LatestVersionStatus   string
	LatestVersionRevision int
}

type VersionScope struct {
	DocumentScope
	VersionID          uuid.UUID
	VersionNumber      int
	VersionStatus      string
	VersionRevision    int
	Extraction         *string
	ExtractionMetadata []byte
	ContentSHA256      string
	ValidFrom          *time.Time
	ValidUntil         *time.Time
}

type DateRange struct {
	ValidFrom  *time.Time
	ValidUntil *time.Time
}

type CreateDocumentInput struct {
	Actor               access.Principal
	Request             RequestMeta
	IdempotencyKey      string
	UploadAttempt       int
	Title               string
	EducationUnitID     uuid.UUID
	Category            string
	Language            string
	AcademicYear        *string
	ValidFrom           *time.Time
	ValidUntil          *time.Time
	VersionNotes        *string
	Filename            string
	DeclaredContentType string
	Size                int64
	Source              io.ReaderAt
}

type CreateVersionInput struct {
	Actor               access.Principal
	Request             RequestMeta
	DocumentID          uuid.UUID
	IdempotencyKey      string
	UploadAttempt       int
	Language            string
	AcademicYear        *string
	ValidFrom           *time.Time
	ValidUntil          *time.Time
	VersionNotes        *string
	Filename            string
	DeclaredContentType string
	Size                int64
	Source              io.ReaderAt
}

type ListDocumentsInput struct {
	Actor                access.Principal
	Request              RequestMeta
	Statuses             []string
	LatestStatuses       []string
	LatestReviewDecision string
	Query                string
	Category             string
	HasPublishedVersion  *bool
	EducationUnitID      *uuid.UUID
	JobAttention         bool
	Limit                int
	Offset               int
}

type ListVersionsInput struct {
	Actor      access.Principal
	Request    RequestMeta
	DocumentID uuid.UUID
	Statuses   []string
	Limit      int
	Offset     int
}

type ExtractionPreviewInput struct {
	Actor      access.Principal
	DocumentID uuid.UUID
	VersionID  uuid.UUID
	Offset     int
	Limit      int
}

type UpdateExtractionInput struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
	Text             string
	Reason           string
}

type ReviewInput struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
	Decision         ReviewDecision
	Notes            string
}

type PublishInput struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
	ValidFrom        *time.Time
	ValidUntil       *time.Time
}

type ReprocessInput struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
}

type ArchiveInput struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	ExpectedRevision int
	Reason           string
}

type LookupIntakeInput struct {
	Actor          access.Principal
	Operation      IntakeOperation
	DocumentID     *uuid.UUID
	IdempotencyKey string
}

type ExtractSuccessInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	Text              string
	Metadata          ExtractionMetadata
	Extractor         string
	ExtractorVersion  string
	Warnings          []ExtractionWarning
	Request           RequestMeta
}

type ExtractFailureInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	FailureCode       string
	Retryable         bool
	Request           RequestMeta
}

type ExtractReleaseInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	Request           RequestMeta
}

type ClaimJobsInput struct {
	LeaseOwner string
	Kind       string
	Limit      int
	LeaseFor   time.Duration
	Now        time.Time
}

type RenewLeaseInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	LeaseFor          time.Duration
	Request           RequestMeta
}

type JobLease struct {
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

type IntakeRepository interface {
	LoadDocumentScope(context.Context, uuid.UUID) (DocumentScope, error)
	LoadVersionScope(context.Context, uuid.UUID, uuid.UUID) (VersionScope, error)
	LoadSource(context.Context, uuid.UUID, uuid.UUID) (SourceLookup, error)
	ListDocuments(context.Context, ListDocumentsInput, bool, []uuid.UUID) ([]DocumentSummary, int64, error)
	GetDocumentDetail(context.Context, uuid.UUID) (DocumentDetail, error)
	ListVersions(context.Context, uuid.UUID, []string, int, int) ([]VersionSummary, int64, error)
	GetVersionDetail(context.Context, uuid.UUID, uuid.UUID) (VersionDetail, error)
	ReserveIntake(context.Context, IntakeReservationRequest) (IntakeReservation, error)
	FinalizeIntake(context.Context, FinalizeIntakeParams) (CreateIntakeResult, error)
	MarkIntakeUnmatched(context.Context, uuid.UUID, string) error
	LookupIntake(context.Context, access.Principal, IntakeOperation, *uuid.UUID, string, IntakePolicy) (IntakeLookup, error)
	UpdateExtraction(context.Context, UpdateExtractionParams) (ExtractionUpdateResult, error)
	ReviewVersion(context.Context, ReviewParams) (ReviewResult, error)
	PublishVersion(context.Context, PublishParams) (VersionResult, error)
	ReprocessVersion(context.Context, ReprocessParams) (ReprocessResult, error)
	ArchiveDocument(context.Context, ArchiveParams) (ArchiveResult, error)
	CompleteExtraction(context.Context, CompleteExtractionParams) (VersionSummary, error)
	FailExtraction(context.Context, FailExtractionParams) error
	ReleaseExtraction(context.Context, ReleaseExtractionParams) error
	RenewLease(context.Context, RenewLeaseInput) (time.Time, error)
	ClaimJobs(context.Context, ClaimJobsInput) ([]JobLease, error)
}

type IntakeReservationRequest struct {
	Actor              access.Principal
	Operation          IntakeOperation
	EducationUnitID    uuid.UUID
	DocumentID         *uuid.UUID
	ScopeKey           string
	IdempotencyKey     string
	UploadAttempt      int
	RequestFingerprint string
	FileSHA256         string
	Filename           string
}

type IntakeReservation struct {
	ID                   uuid.UUID
	Operation            IntakeOperation
	PlannedDocumentID    uuid.UUID
	PlannedVersionID     uuid.UUID
	PlannedVersionNumber int
	PlannedObjectKey     string
	Fingerprint          string
	Replay               *CreateIntakeResult
}

type FinalizeIntakeParams struct {
	Actor           access.Principal
	Request         RequestMeta
	Reservation     IntakeReservation
	Title           string
	EducationUnitID uuid.UUID
	Category        string
	Language        string
	AcademicYear    *string
	ValidFrom       *time.Time
	ValidUntil      *time.Time
	VersionNotes    *string
	Filename        string
	MIMEType        string
	JobKind         string
	SizeBytes       int64
}

type UpdateExtractionParams struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
	Text             string
	Reason           string
	ContentSHA256    string
}

type ReviewParams struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
	Decision         ReviewDecision
	Notes            string
}

type PublishParams struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
	ContentSHA256    string
	Chunks           []TextChunk
	ValidFrom        *time.Time
	ValidUntil       *time.Time
}

type ReprocessParams struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	VersionID        uuid.UUID
	ExpectedRevision int
}

type ArchiveParams struct {
	Actor            access.Principal
	Request          RequestMeta
	DocumentID       uuid.UUID
	ExpectedRevision int
	Reason           string
}

type CompleteExtractionParams struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	Text              string
	ContentSHA256     string
	Extractor         string
	ExtractorVersion  string
	Warnings          []ExtractionWarning
	Media             *ExtractionMedia
	OCR               *ExtractionOCR
	Request           RequestMeta
}

type FailExtractionParams struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	FailureCode       string
	Retryable         bool
	Request           RequestMeta
}

type ReleaseExtractionParams struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	Request           RequestMeta
}

func validateReason(reason string) error {
	count := len([]rune(reason))
	if count < MinReasonRunes || count > MaxReasonRunes {
		return domainError("INVALID_REASON", "Enter a reason between 3 and 500 characters.", map[string]any{"field": "reason", "min": MinReasonRunes, "max": MaxReasonRunes}, nil)
	}
	return nil
}

func validateValidity(validFrom, validUntil *time.Time) error {
	if validFrom != nil && validUntil != nil && validUntil.Before(*validFrom) {
		return domainError("INVALID_VALIDITY_WINDOW", "valid_until must be on or after valid_from.", map[string]any{"valid_from": validFrom, "valid_until": validUntil}, nil)
	}
	return nil
}

func copyTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
