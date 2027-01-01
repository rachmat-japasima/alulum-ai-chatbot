package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

type IntakeService struct {
	store   IntakeRepository
	objects ObjectStore
	policy  IntakePolicy
}

func NewIntakeService(store IntakeRepository, objects ObjectStore, policy IntakePolicy) *IntakeService {
	if policy.MaxFileBytes == 0 {
		policy = DefaultIntakePolicy()
	}
	return &IntakeService{store: store, objects: objects, policy: policy}
}

func normalizeVersionNotes(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > MaxReviewNotesRunes {
		return nil, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "version_notes", "maximum": MaxReviewNotesRunes}, nil)
	}
	return &trimmed, nil
}

func normalizeIntakeMetadataFields(language string, academicYear *string) (string, *string, error) {
	language = strings.TrimSpace(language)
	if language == "" {
		language = "id"
	}
	if utf8.RuneCountInString(language) > MaxMetadataFieldRunes {
		return "", nil, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "language", "maximum": MaxMetadataFieldRunes}, nil)
	}
	if academicYear != nil {
		trimmed := strings.TrimSpace(*academicYear)
		if trimmed == "" {
			academicYear = nil
		} else {
			if utf8.RuneCountInString(trimmed) > MaxMetadataFieldRunes {
				return "", nil, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "academic_year", "maximum": MaxMetadataFieldRunes}, nil)
			}
			academicYear = &trimmed
		}
	}
	return language, academicYear, nil
}

func (s *IntakeService) Policy() IntakePolicyView {
	formats := []string{"txt", "md", "csv", "docx"}
	if s.policy.OCREnabled {
		formats = append(formats, "png", "jpg", "jpeg", "webp", "pdf")
	}
	policy := s.policy
	if policy.MaxImagePixels <= 0 {
		policy.MaxImagePixels = DefaultMaxImagePixels
	}
	if policy.MaxImageSidePX <= 0 {
		policy.MaxImageSidePX = DefaultMaxImageSidePX
	}
	if policy.MaxPDFPages <= 0 {
		policy.MaxPDFPages = DefaultMaxPDFPages
	}
	if policy.MaxOCRPagesPerVersion <= 0 {
		policy.MaxOCRPagesPerVersion = DefaultMaxOCRPagesPerVersion
	}
	if policy.OCRPageTimeout <= 0 {
		policy.OCRPageTimeout = DefaultOCRPageTimeout
	}
	if policy.OCRJobTimeout <= 0 {
		policy.OCRJobTimeout = DefaultOCRJobTimeout
	}
	if policy.MaxOCRResponseBytes <= 0 {
		policy.MaxOCRResponseBytes = DefaultMaxOCRResponseBytes
	}
	return IntakePolicyView{
		SupportedFormats: formats,
		MaxFileBytes:     policy.MaxFileBytes, MaxMultipartRequestBytes: policy.MaxMultipartRequestBytes,
		MaxExtractionBytes: policy.MaxExtractionBytes, MaxExtractionRunes: policy.MaxExtractionRunes,
		MaxExtractionJSONBytes: policy.MaxExtractionJSONBytes,
		ExtractionDefaultLimit: ExtractionDefaultLimit, ExtractionMaxLimit: ExtractionMaximumLimit,
		BodyReadTimeoutMS: policy.BodyReadTimeout.Milliseconds(), MaxUploadAttempts: policy.MaxUploadAttempts,
		OCREnabled: policy.OCREnabled, MaxImagePixels: policy.MaxImagePixels, MaxImageSidePX: policy.MaxImageSidePX,
		MaxPDFPages: policy.MaxPDFPages, MaxOCRPagesPerVersion: policy.MaxOCRPagesPerVersion,
		OCRPageTimeoutMS: policy.OCRPageTimeout.Milliseconds(), OCRJobTimeoutMS: policy.OCRJobTimeout.Milliseconds(),
		MaxOCRResponseBytes: policy.MaxOCRResponseBytes,
	}
}

func (s *IntakeService) CreateDocument(ctx context.Context, input CreateDocumentInput) (CreateIntakeResult, error) {
	if err := validateActor(input.Actor); err != nil {
		return CreateIntakeResult{}, err
	}
	input.Title = strings.TrimSpace(input.Title)
	input.Category = strings.TrimSpace(input.Category)
	if input.EducationUnitID == uuid.Nil {
		return CreateIntakeResult{}, domainError("INVALID_EDUCATION_UNIT", "Choose a valid education unit.", map[string]any{"education_unit_id": input.EducationUnitID}, nil)
	}
	if !input.Actor.AllowsUnit(PermissionCreate, input.EducationUnitID) {
		return CreateIntakeResult{}, domainError("SCOPE_FORBIDDEN", "This item is outside your authorized unit scope.", map[string]any{"education_unit_id": input.EducationUnitID}, nil)
	}
	if input.Title == "" || utf8.RuneCountInString(input.Title) > 300 || input.Category == "" || utf8.RuneCountInString(input.Category) > 100 {
		return CreateIntakeResult{}, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "title/category"}, nil)
	}
	versionNotes, err := normalizeVersionNotes(input.VersionNotes)
	if err != nil {
		return CreateIntakeResult{}, err
	}
	input.VersionNotes = versionNotes
	if input.Language, input.AcademicYear, err = normalizeIntakeMetadataFields(input.Language, input.AcademicYear); err != nil {
		return CreateIntakeResult{}, err
	}
	if err := s.validateSourceAndIdempotency(input.IdempotencyKey, input.UploadAttempt, input.ValidFrom, input.ValidUntil); err != nil {
		return CreateIntakeResult{}, err
	}
	info, digest, err := s.inspectSource(ctx, input.Filename, input.DeclaredContentType, input.Size, input.Source)
	if err != nil {
		return CreateIntakeResult{}, err
	}
	metadata, err := canonicalIntakeMetadata(struct {
		Title            string     `json:"title"`
		EducationUnitID  uuid.UUID  `json:"education_unit_id"`
		Category         string     `json:"category"`
		Language         string     `json:"language"`
		AcademicYear     *string    `json:"academic_year"`
		ValidFrom        *time.Time `json:"valid_from"`
		ValidUntil       *time.Time `json:"valid_until"`
		VersionNotes     *string    `json:"version_notes"`
		OriginalFilename string     `json:"original_filename"`
		MIME             string     `json:"mime_type"`
	}{input.Title, input.EducationUnitID, input.Category, input.Language, input.AcademicYear, input.ValidFrom, input.ValidUntil, input.VersionNotes, input.Filename, info.MIME})
	if err != nil {
		return CreateIntakeResult{}, err
	}
	fingerprint := intakeFingerprint(OperationCreateDocument, "/api/v1/knowledge/documents", metadata, digest)
	reservation, err := s.store.ReserveIntake(ctx, IntakeReservationRequest{
		Actor: input.Actor, Operation: OperationCreateDocument, EducationUnitID: input.EducationUnitID, ScopeKey: "global",
		IdempotencyKey: input.IdempotencyKey, UploadAttempt: input.UploadAttempt,
		RequestFingerprint: fingerprint, FileSHA256: digest, Filename: input.Filename,
	})
	if err != nil {
		return CreateIntakeResult{}, err
	}
	if reservation.Replay != nil {
		replay := *reservation.Replay
		replay.Replayed = true
		return replay, nil
	}
	if err := s.publishObject(ctx, reservation, input.Source, input.Size, info.MIME, digest); err != nil {
		s.markUnmatched(reservation.ID, fingerprint)
		return CreateIntakeResult{}, err
	}
	return s.store.FinalizeIntake(ctx, FinalizeIntakeParams{
		Actor: input.Actor, Request: input.Request, Reservation: reservation,
		Title: input.Title, EducationUnitID: input.EducationUnitID, Category: input.Category,
		Language: input.Language, AcademicYear: input.AcademicYear,
		ValidFrom: input.ValidFrom, ValidUntil: input.ValidUntil, VersionNotes: input.VersionNotes,
		Filename: input.Filename, MIMEType: info.MIME, JobKind: jobKindForFormat(info.Format), SizeBytes: input.Size,
	})
}

func (s *IntakeService) CreateVersion(ctx context.Context, input CreateVersionInput) (CreateIntakeResult, error) {
	if err := validateActor(input.Actor); err != nil {
		return CreateIntakeResult{}, err
	}
	scope, err := s.store.LoadDocumentScope(ctx, input.DocumentID)
	if err != nil {
		return CreateIntakeResult{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionCreate, scope.UnitID); err != nil {
		return CreateIntakeResult{}, err
	}
	versionNotes, err := normalizeVersionNotes(input.VersionNotes)
	if err != nil {
		return CreateIntakeResult{}, err
	}
	input.VersionNotes = versionNotes
	if input.Language, input.AcademicYear, err = normalizeIntakeMetadataFields(input.Language, input.AcademicYear); err != nil {
		return CreateIntakeResult{}, err
	}
	if err := s.validateSourceAndIdempotency(input.IdempotencyKey, input.UploadAttempt, input.ValidFrom, input.ValidUntil); err != nil {
		return CreateIntakeResult{}, err
	}
	info, digest, err := s.inspectSource(ctx, input.Filename, input.DeclaredContentType, input.Size, input.Source)
	if err != nil {
		return CreateIntakeResult{}, err
	}
	metadata, err := canonicalIntakeMetadata(struct {
		DocumentID       uuid.UUID  `json:"document_id"`
		Language         string     `json:"language"`
		AcademicYear     *string    `json:"academic_year"`
		ValidFrom        *time.Time `json:"valid_from"`
		ValidUntil       *time.Time `json:"valid_until"`
		VersionNotes     *string    `json:"version_notes"`
		OriginalFilename string     `json:"original_filename"`
		MIME             string     `json:"mime_type"`
	}{input.DocumentID, input.Language, input.AcademicYear, input.ValidFrom, input.ValidUntil, input.VersionNotes, input.Filename, info.MIME})
	if err != nil {
		return CreateIntakeResult{}, err
	}
	fingerprint := intakeFingerprint(OperationCreateVersion, "/api/v1/knowledge/documents/"+input.DocumentID.String()+"/versions", metadata, digest)
	scopeKey := "document:" + input.DocumentID.String()
	reservation, err := s.store.ReserveIntake(ctx, IntakeReservationRequest{
		Actor: input.Actor, Operation: OperationCreateVersion, EducationUnitID: scope.UnitID, DocumentID: &input.DocumentID,
		ScopeKey: scopeKey, IdempotencyKey: input.IdempotencyKey, UploadAttempt: input.UploadAttempt,
		RequestFingerprint: fingerprint, FileSHA256: digest, Filename: input.Filename,
	})
	if err != nil {
		return CreateIntakeResult{}, err
	}
	if reservation.Replay != nil {
		replay := *reservation.Replay
		replay.Replayed = true
		return replay, nil
	}
	if err := s.publishObject(ctx, reservation, input.Source, input.Size, info.MIME, digest); err != nil {
		s.markUnmatched(reservation.ID, fingerprint)
		return CreateIntakeResult{}, err
	}
	return s.store.FinalizeIntake(ctx, FinalizeIntakeParams{
		Actor: input.Actor, Request: input.Request, Reservation: reservation,
		EducationUnitID: scope.UnitID, Language: input.Language,
		AcademicYear: input.AcademicYear, ValidFrom: input.ValidFrom, ValidUntil: input.ValidUntil,
		VersionNotes: input.VersionNotes,
		Filename:     input.Filename, MIMEType: info.MIME, JobKind: jobKindForFormat(info.Format), SizeBytes: input.Size,
	})
}

func (s *IntakeService) ListDocuments(ctx context.Context, input ListDocumentsInput) (DocumentPage, error) {
	if err := validateActor(input.Actor); err != nil {
		return DocumentPage{}, err
	}
	if err := validatePage(&input.Limit, &input.Offset); err != nil {
		return DocumentPage{}, err
	}
	for _, status := range input.Statuses {
		if !validDocumentStatus[status] {
			return DocumentPage{}, domainError("INVALID_STATUS", "Choose a valid status filter.", map[string]any{"status": status}, nil)
		}
	}
	for _, status := range input.LatestStatuses {
		if !validVersionStatus[status] {
			return DocumentPage{}, domainError("INVALID_STATUS", "Choose a valid status filter.", map[string]any{"status": status}, nil)
		}
	}
	input.LatestReviewDecision = strings.TrimSpace(input.LatestReviewDecision)
	if input.LatestReviewDecision != "" && !validReviewDecision[input.LatestReviewDecision] {
		return DocumentPage{}, domainError("INVALID_DECISION", "Choose approve, request changes, or reject.", map[string]any{
			"parameter": "latest_review_decision",
			"allowed":   []string{string(ReviewApproved), string(ReviewChangesRequested), string(ReviewRejected)},
		}, nil)
	}
	if len([]rune(input.Category)) > 100 {
		return DocumentPage{}, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "category", "maximum": 100}, nil)
	}
	all, units := input.Actor.AuthorizedUnits(PermissionRead)
	if input.EducationUnitID != nil {
		if !input.Actor.AllowsUnit(PermissionRead, *input.EducationUnitID) {
			return DocumentPage{}, domainError("SCOPE_FORBIDDEN", "This item is outside your authorized unit scope.", map[string]any{"resource_type": "education_unit", "resource_id": *input.EducationUnitID, "education_unit_id": *input.EducationUnitID}, nil)
		}
		all = false
		units = []uuid.UUID{*input.EducationUnitID}
	}
	if !all && len(units) == 0 {
		return DocumentPage{}, domainError("FORBIDDEN", "You do not have the required permission.", map[string]any{"required_permission": PermissionRead}, nil)
	}
	items, total, err := s.store.ListDocuments(ctx, input, all, units)
	if err != nil {
		return DocumentPage{}, err
	}
	return DocumentPage{Data: items, Meta: PageMeta{RequestID: input.Request.RequestID, TraceID: input.Request.TraceID, Pagination: Pagination{Limit: input.Limit, Offset: input.Offset, Total: total}}}, nil
}

func (s *IntakeService) GetDocument(ctx context.Context, actor access.Principal, documentID uuid.UUID) (DocumentDetail, error) {
	detail, err := s.store.GetDocumentDetail(ctx, documentID)
	if err != nil {
		return DocumentDetail{}, err
	}
	if err := authorizeUnit(actor, PermissionRead, detail.EducationUnitID); err != nil {
		return DocumentDetail{}, err
	}
	return detail, nil
}

func (s *IntakeService) ListVersions(ctx context.Context, input ListVersionsInput) (VersionPage, error) {
	scope, err := s.store.LoadDocumentScope(ctx, input.DocumentID)
	if err != nil {
		return VersionPage{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionRead, scope.UnitID); err != nil {
		return VersionPage{}, err
	}
	if err := validatePage(&input.Limit, &input.Offset); err != nil {
		return VersionPage{}, err
	}
	for _, status := range input.Statuses {
		if !validVersionStatus[status] {
			return VersionPage{}, domainError("INVALID_STATUS", "Choose a valid status filter.", map[string]any{"status": status}, nil)
		}
	}
	items, total, err := s.store.ListVersions(ctx, input.DocumentID, input.Statuses, input.Limit, input.Offset)
	if err != nil {
		return VersionPage{}, err
	}
	return VersionPage{Data: items, Meta: PageMeta{RequestID: input.Request.RequestID, TraceID: input.Request.TraceID, Pagination: Pagination{Limit: input.Limit, Offset: input.Offset, Total: total}}}, nil
}

func (s *IntakeService) GetVersion(ctx context.Context, actor access.Principal, documentID, versionID uuid.UUID) (VersionDetail, error) {
	scope, err := s.store.LoadVersionScope(ctx, documentID, versionID)
	if err != nil {
		return VersionDetail{}, err
	}
	if err := authorizeUnit(actor, PermissionRead, scope.UnitID); err != nil {
		return VersionDetail{}, err
	}
	return s.store.GetVersionDetail(ctx, documentID, versionID)
}

func (s *IntakeService) Source(ctx context.Context, actor access.Principal, documentID, versionID uuid.UUID) (SourceLookup, error) {
	scope, err := s.store.LoadVersionScope(ctx, documentID, versionID)
	if err != nil {
		return SourceLookup{}, err
	}
	if err := authorizeUnit(actor, PermissionRead, scope.UnitID); err != nil {
		return SourceLookup{}, err
	}
	source, err := s.store.LoadSource(ctx, documentID, versionID)
	if err != nil {
		return SourceLookup{}, err
	}
	if s.objects == nil {
		return SourceLookup{}, domainError("STORAGE_UNAVAILABLE", "Knowledge storage is unavailable.", nil, nil)
	}
	stat, err := s.objects.Stat(ctx, source.ObjectKey)
	if err != nil {
		return SourceLookup{}, domainErrorFrom(err)
	}
	if source.SizeBytes != nil {
		if *source.SizeBytes != stat.Size {
			return SourceLookup{}, domainError("STORAGE_INTEGRITY_ERROR", "The source requires administrator attention.", map[string]any{"version_id": versionID}, nil)
		}
	} else {
		size := stat.Size
		source.SizeBytes = &size
	}
	return source, nil
}

func (s *IntakeService) ExtractionPreview(ctx context.Context, input ExtractionPreviewInput) (ExtractionPreview, error) {
	if input.Limit == 0 {
		input.Limit = ExtractionDefaultLimit
	}
	if input.Offset < 0 || input.Limit < 1 || input.Limit > ExtractionMaximumLimit {
		return ExtractionPreview{}, domainError("INVALID_EXTRACTION_WINDOW", "Choose a valid extraction range.", map[string]any{"offset": input.Offset, "limit": input.Limit}, nil)
	}
	scope, err := s.store.LoadVersionScope(ctx, input.DocumentID, input.VersionID)
	if err != nil {
		return ExtractionPreview{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionRead, scope.UnitID); err != nil {
		return ExtractionPreview{}, err
	}
	text := ""
	if scope.Extraction != nil {
		text = *scope.Extraction
	}
	runes := []rune(text)
	if input.Offset > len(runes) {
		return ExtractionPreview{}, domainError("INVALID_EXTRACTION_WINDOW", "Choose a valid extraction range.", map[string]any{"offset": input.Offset, "total_chars": len(runes)}, nil)
	}
	end := input.Offset + input.Limit
	if end > len(runes) {
		end = len(runes)
	}
	window := string(runes[input.Offset:end])
	hasMore := end < len(runes)
	var next *int
	if hasMore {
		nextValue := end
		next = &nextValue
	}
	return ExtractionPreview{VersionID: input.VersionID, Revision: scope.VersionRevision, ContentSHA256: scope.ContentSHA256, Offset: input.Offset, Limit: input.Limit, TotalChars: len(runes), Text: window, HasMore: hasMore, NextOffset: next}, nil
}

func (s *IntakeService) UpdateExtraction(ctx context.Context, input UpdateExtractionInput) (ExtractionUpdateResult, error) {
	scope, err := s.store.LoadVersionScope(ctx, input.DocumentID, input.VersionID)
	if err != nil {
		return ExtractionUpdateResult{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionReview, scope.UnitID); err != nil {
		return ExtractionUpdateResult{}, err
	}
	if err := validateReason(input.Reason); err != nil {
		return ExtractionUpdateResult{}, err
	}
	if err := s.policy.ValidateExtractionText(input.Text); err != nil {
		return ExtractionUpdateResult{}, domainErrorFrom(err)
	}
	return s.store.UpdateExtraction(ctx, UpdateExtractionParams{
		Actor: input.Actor, Request: input.Request, DocumentID: input.DocumentID, VersionID: input.VersionID,
		ExpectedRevision: input.ExpectedRevision, Text: input.Text, Reason: input.Reason, ContentSHA256: sha256Hex([]byte(input.Text)),
	})
}

func (s *IntakeService) Review(ctx context.Context, input ReviewInput) (ReviewResult, error) {
	scope, err := s.store.LoadVersionScope(ctx, input.DocumentID, input.VersionID)
	if err != nil {
		return ReviewResult{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionReview, scope.UnitID); err != nil {
		return ReviewResult{}, err
	}
	if input.Decision != ReviewApproved && input.Decision != ReviewRejected && input.Decision != ReviewChangesRequested {
		return ReviewResult{}, domainError("INVALID_DECISION", "Choose approve, request changes, or reject.", nil, nil)
	}
	if utf8.RuneCountInString(input.Notes) > MaxReviewNotesRunes {
		return ReviewResult{}, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "notes"}, nil)
	}
	return s.store.ReviewVersion(ctx, ReviewParams{
		Actor: input.Actor, Request: input.Request, DocumentID: input.DocumentID, VersionID: input.VersionID,
		ExpectedRevision: input.ExpectedRevision, Decision: input.Decision, Notes: input.Notes,
	})
}

func (s *IntakeService) Publish(ctx context.Context, input PublishInput) (VersionResult, error) {
	scope, err := s.store.LoadVersionScope(ctx, input.DocumentID, input.VersionID)
	if err != nil {
		return VersionResult{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionPublish, scope.UnitID); err != nil {
		return VersionResult{}, err
	}
	if scope.VersionStatus != "approved" {
		return VersionResult{}, invalidTransition(scope)
	}
	if input.ValidFrom == nil {
		input.ValidFrom = scope.ValidFrom
	}
	if input.ValidUntil == nil {
		input.ValidUntil = scope.ValidUntil
	}
	if err := validateValidity(input.ValidFrom, input.ValidUntil); err != nil {
		return VersionResult{}, err
	}
	if scope.Extraction == nil {
		return VersionResult{}, domainError("EXTRACTION_EMPTY", "The extraction is empty.", map[string]any{"version_id": input.VersionID}, nil)
	}
	if err := s.policy.ValidateExtractionText(*scope.Extraction); err != nil {
		return VersionResult{}, domainErrorFrom(err)
	}
	chunks, err := ChunkTextWithLimits(*scope.Extraction, s.policy.MaxChunkRunes, s.policy.MaxChunks)
	if err != nil {
		return VersionResult{}, domainErrorFrom(err)
	}
	return s.store.PublishVersion(ctx, PublishParams{
		Actor: input.Actor, Request: input.Request, DocumentID: input.DocumentID, VersionID: input.VersionID,
		ExpectedRevision: input.ExpectedRevision, ContentSHA256: sha256Hex([]byte(*scope.Extraction)),
		Chunks: chunks, ValidFrom: input.ValidFrom, ValidUntil: input.ValidUntil,
	})
}

func (s *IntakeService) Reprocess(ctx context.Context, input ReprocessInput) (ReprocessResult, error) {
	scope, err := s.store.LoadVersionScope(ctx, input.DocumentID, input.VersionID)
	if err != nil {
		return ReprocessResult{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionCreate, scope.UnitID); err != nil {
		return ReprocessResult{}, err
	}
	return s.store.ReprocessVersion(ctx, ReprocessParams{Actor: input.Actor, Request: input.Request, DocumentID: input.DocumentID, VersionID: input.VersionID, ExpectedRevision: input.ExpectedRevision})
}

func (s *IntakeService) Archive(ctx context.Context, input ArchiveInput) (ArchiveResult, error) {
	if err := validateReason(input.Reason); err != nil {
		return ArchiveResult{}, err
	}
	scope, err := s.store.LoadDocumentScope(ctx, input.DocumentID)
	if err != nil {
		return ArchiveResult{}, err
	}
	if err := authorizeUnit(input.Actor, PermissionPublish, scope.UnitID); err != nil {
		return ArchiveResult{}, err
	}
	return s.store.ArchiveDocument(ctx, ArchiveParams{Actor: input.Actor, Request: input.Request, DocumentID: input.DocumentID, ExpectedRevision: input.ExpectedRevision, Reason: input.Reason})
}

func (s *IntakeService) LookupIntake(ctx context.Context, input LookupIntakeInput) (IntakeLookup, error) {
	if input.Operation != OperationCreateDocument && input.Operation != OperationCreateVersion {
		return IntakeLookup{}, domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
	}
	if !idempotencyKeyPattern.MatchString(input.IdempotencyKey) {
		return IntakeLookup{}, domainError("INVALID_IDEMPOTENCY_KEY", "Supply a valid upload retry key.", nil, nil)
	}
	if input.Operation == OperationCreateVersion && (input.DocumentID == nil || *input.DocumentID == uuid.Nil) {
		return IntakeLookup{}, domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
	}
	return s.store.LookupIntake(ctx, input.Actor, input.Operation, input.DocumentID, input.IdempotencyKey, s.policy)
}

func (s *IntakeService) CompleteExtraction(ctx context.Context, input ExtractSuccessInput) (VersionSummary, error) {
	if err := s.policy.ValidateExtractionText(input.Text); err != nil {
		return VersionSummary{}, domainErrorFrom(err)
	}
	if !validExtractor(input.Extractor) {
		return VersionSummary{}, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "extractor"}, nil)
	}
	metadata := input.Metadata
	metadata.Extractor = input.Extractor
	metadata.ExtractorVersion = input.ExtractorVersion
	metadata.ContentSHA256 = sha256Hex([]byte(input.Text))
	metadata.ExtractionCharCount = utf8.RuneCountInString(input.Text)
	metadata.ExtractionByteCount = int64(len(input.Text))
	if input.Warnings != nil {
		metadata.Warnings = input.Warnings
	}
	if metadata.Warnings == nil {
		metadata.Warnings = []ExtractionWarning{}
	}
	return s.store.CompleteExtraction(ctx, CompleteExtractionParams{
		JobID: input.JobID, LeaseOwner: input.LeaseOwner, FencingGeneration: input.FencingGeneration,
		Text: input.Text, ContentSHA256: metadata.ContentSHA256, Extractor: input.Extractor,
		ExtractorVersion: input.ExtractorVersion, Warnings: metadata.Warnings,
		Media: metadata.Media, OCR: metadata.OCR, Request: input.Request,
	})
}

func (s *IntakeService) FailExtraction(ctx context.Context, input ExtractFailureInput) error {
	if !validFailureCode(input.FailureCode) {
		return domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "failure_code"}, nil)
	}
	return s.store.FailExtraction(ctx, FailExtractionParams{JobID: input.JobID, LeaseOwner: input.LeaseOwner, FencingGeneration: input.FencingGeneration, FailureCode: input.FailureCode, Retryable: input.Retryable, Request: input.Request})
}

func (s *IntakeService) ReleaseExtraction(ctx context.Context, input ExtractReleaseInput) error {
	return s.store.ReleaseExtraction(ctx, ReleaseExtractionParams{JobID: input.JobID, LeaseOwner: input.LeaseOwner, FencingGeneration: input.FencingGeneration, Request: input.Request})
}

func (s *IntakeService) SampleOCRQueue(ctx context.Context, now time.Time) (OCRQueueState, error) {
	sampler, ok := s.store.(OCRQueueSampler)
	if !ok {
		return OCRQueueState{}, nil
	}
	return sampler.SampleOCRQueue(ctx, now)
}

func (s *IntakeService) ClaimJobs(ctx context.Context, input ClaimJobsInput) ([]JobLease, error) {
	if input.LeaseOwner == "" || input.Limit < 1 || input.Limit > 100 || input.LeaseFor <= 0 {
		return nil, domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
	}
	if input.Kind == "" {
		input.Kind = JobKindExtract
	}
	if input.Kind != JobKindExtract && input.Kind != JobKindOCR {
		return nil, domainError("INVALID_REQUEST", "The request is invalid.", map[string]any{"field": "kind"}, nil)
	}
	return s.store.ClaimJobs(ctx, input)
}

func (s *IntakeService) RenewLease(ctx context.Context, input RenewLeaseInput) (time.Time, error) {
	if input.JobID == uuid.Nil || input.LeaseOwner == "" || input.FencingGeneration <= 0 || input.LeaseFor <= 0 {
		return time.Time{}, domainError("INVALID_REQUEST", "The request is invalid.", nil, nil)
	}
	return s.store.RenewLease(ctx, input)
}

func (s *IntakeService) validateSourceAndIdempotency(key string, attempt int, from, until *time.Time) error {
	if !idempotencyKeyPattern.MatchString(key) {
		return domainError("INVALID_IDEMPOTENCY_KEY", "Supply a valid upload retry key.", map[string]any{"maximum": 128}, nil)
	}
	if attempt < 1 || attempt > s.policy.MaxUploadAttempts {
		return domainError("INVALID_UPLOAD_ATTEMPT", "Upload attempts must be numbered 1 through 3.", map[string]any{"attempt": attempt, "max_attempts": s.policy.MaxUploadAttempts}, nil)
	}
	return validateValidity(from, until)
}

func (s *IntakeService) inspectSource(ctx context.Context, filename, mimeType string, size int64, source io.ReaderAt) (SourceInfo, string, error) {
	info, err := ValidateSourceWithPolicy(ctx, SourceInput{Filename: filename, DeclaredContentType: mimeType, Size: size, Reader: source}, s.policy)
	if err != nil {
		if code, ok := ErrorCodeOf(err); ok {
			if details := ErrorDetails(err); details != nil {
				return SourceInfo{}, "", domainError(string(code), safeKnowledgeErrorMessage(string(code)), details, err)
			}
		}
		return SourceInfo{}, "", domainErrorFrom(err)
	}
	digest, err := hashReaderAt(source, size)
	if err != nil {
		return SourceInfo{}, "", domainError("STORAGE_INTEGRITY_ERROR", "The source requires administrator attention.", nil, err)
	}
	return info, digest, nil
}

func (s *IntakeService) publishObject(ctx context.Context, reservation IntakeReservation, source io.ReaderAt, size int64, mimeType, expectedHash string) error {
	if s.objects == nil {
		return domainError("STORAGE_UNAVAILABLE", "Knowledge storage is unavailable.", nil, nil)
	}
	if stat, err := s.objects.Stat(ctx, reservation.PlannedObjectKey); err == nil {
		if stat.Size != size {
			return domainError("STORAGE_INTEGRITY_ERROR", "The existing source does not match the retried upload.", nil, nil)
		}
		reader, openedSize, err := s.objects.Open(ctx, reservation.PlannedObjectKey)
		if err != nil {
			return domainErrorFrom(err)
		}
		hash := sha256.New()
		written, copyErr := io.Copy(hash, reader)
		closeErr := reader.Close()
		if copyErr != nil || closeErr != nil || written != size || hex.EncodeToString(hash.Sum(nil)) != expectedHash || openedSize != size {
			return domainError("STORAGE_INTEGRITY_ERROR", "The existing source does not match the retried upload.", nil, copyErr)
		}
		return nil
	} else if code, ok := ErrorCodeOf(err); !ok || code != CodeSourceObjectNotFound {
		return domainErrorFrom(err)
	}
	if err := s.objects.Put(ctx, reservation.PlannedObjectKey, io.NewSectionReader(source, 0, size), size, mimeType); err != nil {
		return domainErrorFrom(err)
	}
	return nil
}

func (s *IntakeService) markUnmatched(id uuid.UUID, fingerprint string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.store.MarkIntakeUnmatched(ctx, id, fingerprint)
}

func validateActor(actor access.Principal) error {
	if actor.UserID == uuid.Nil {
		return domainError("UNAUTHENTICATED", "Sign in again.", nil, nil)
	}
	return nil
}

func authorizeUnit(actor access.Principal, permission string, unitID uuid.UUID) error {
	if err := validateActor(actor); err != nil {
		return err
	}
	if unitID == uuid.Nil {
		return domainError("KNOWLEDGE_DOCUMENT_NOT_FOUND", "The document is not available.", nil, nil)
	}
	if !actor.AllowsUnit(permission, unitID) {
		return domainError("SCOPE_FORBIDDEN", "This item is outside your authorized unit scope.", map[string]any{"education_unit_id": unitID}, nil)
	}
	return nil
}

func validatePage(limit *int, offset *int) error {
	if *limit == 0 {
		*limit = 50
	}
	if *limit < 1 || *limit > 100 || *offset < 0 {
		return domainError("INVALID_PAGINATION", "Choose a valid page.", map[string]any{"limit": *limit, "offset": *offset}, nil)
	}
	return nil
}

func defaultLanguage(language string) string {
	if strings.TrimSpace(language) == "" {
		return "id"
	}
	return strings.TrimSpace(language)
}

func canonicalIntakeMetadata(value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, domainError("INVALID_REQUEST", "The request is invalid.", nil, err)
	}
	return encoded, nil
}

func intakeFingerprint(operation IntakeOperation, canonicalPath string, metadata []byte, fileHash string) string {
	hash := sha256.New()
	hash.Write([]byte(operation))
	hash.Write([]byte{'\n'})
	hash.Write([]byte(canonicalPath))
	hash.Write([]byte{'\n'})
	hash.Write(metadata)
	hash.Write([]byte{'\n'})
	hash.Write([]byte(fileHash))
	return hex.EncodeToString(hash.Sum(nil))
}

func hashReaderAt(source io.ReaderAt, size int64) (string, error) {
	hash := sha256.New()
	written, err := io.Copy(hash, io.NewSectionReader(source, 0, size))
	if err != nil || written != size {
		return "", fmt.Errorf("source size did not match metadata")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func invalidTransition(scope VersionScope) error {
	return domainError("INVALID_STATE_TRANSITION", "Refresh. This action is no longer available.", map[string]any{
		"current_revision": scope.VersionRevision, "current_status": scope.VersionStatus,
		"latest_version_status": scope.LatestVersionStatus,
	}, nil)
}

func validExtractor(value string) bool {
	switch value {
	case "txt-v1", "md-v1", "csv-v1", "docx-v1", "manual-v1", "legacy", "png-v1", "jpg-v1", "webp-v1", "pdf-v1":
		return true
	default:
		return false
	}
}

func validFailureCode(value string) bool {
	switch value {
	case FailureUnsupportedType, FailureExtractCorrupt, FailureExtractEmpty, FailureExtractTooLarge, FailureSourceUnavailable, FailureInternal,
		FailurePDFEncrypted, FailurePDFCorrupt, FailurePDFPageLimit, FailurePDFToolFailed, FailurePDFRenderFailed,
		FailureImagePixelLimit, FailureImageDecodeError,
		FailureOCRDisabled, FailureOCRTimeout, FailureOCRRateLimited, FailureOCRUpstream, FailureOCRAuthFailed,
		FailureOCRContentBlocked, FailureOCRRequestRejected, FailureOCRResponseInvalid, FailureOCRResponseTooLarge,
		FailureOCRTextTruncated, FailureOCRJobTimeout, FailureOCRTierMismatch, FailureOCRCostLimit:
		return true
	default:
		return false
	}
}

const (
	JobKindExtract = "extract"
	JobKindOCR     = "ocr"
)

func jobKindForFormat(format SourceFormat) string {
	switch format {
	case FormatPNG, FormatJPG, FormatWEBP, FormatPDF:
		return JobKindOCR
	default:
		return JobKindExtract
	}
}

func jobKindForMIME(mimeType string) string {
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp", "application/pdf":
		return JobKindOCR
	default:
		return JobKindExtract
	}
}

var validDocumentStatus = map[string]bool{"draft": true, "processing": true, "pending_review": true, "approved": true, "published": true, "rejected": true, "failed": true, "archived": true}
var validVersionStatus = map[string]bool{"processing": true, "pending_review": true, "approved": true, "published": true, "rejected": true, "superseded": true, "archived": true, "failed": true}
var validReviewDecision = map[string]bool{string(ReviewApproved): true, string(ReviewChangesRequested): true, string(ReviewRejected): true}
