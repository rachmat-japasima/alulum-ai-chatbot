package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

const (
	knowledgeIdempotencyHeader     = "Idempotency-Key"
	knowledgeUploadAttemptHeader   = "Knowledge-Upload-Attempt"
	knowledgeReplayHeader          = "X-Idempotency-Replay"
	knowledgeMaxTitleRunes         = 300
	knowledgeMaxCategoryRunes      = 100
	knowledgeMaxQueryRunes         = 200
	knowledgeMaxVersionNotesRunes  = knowledge.MaxReviewNotesRunes
	knowledgeMaxMetadataFieldRunes = knowledge.MaxMetadataFieldRunes
	knowledgeExtractionWindowError = "INVALID_EXTRACTION_WINDOW"
)

var knowledgeIdempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// knowledgeIntake is the slice of *knowledge.IntakeService that the HTTP layer
// uses. Keeping it explicit lets handler tests fake every call without a
// database while K6 passes the real service from Dependencies.
type knowledgeIntake interface {
	Policy() knowledge.IntakePolicyView
	CreateDocument(context.Context, knowledge.CreateDocumentInput) (knowledge.CreateIntakeResult, error)
	CreateVersion(context.Context, knowledge.CreateVersionInput) (knowledge.CreateIntakeResult, error)
	ListDocuments(context.Context, knowledge.ListDocumentsInput) (knowledge.DocumentPage, error)
	GetDocument(context.Context, access.Principal, uuid.UUID) (knowledge.DocumentDetail, error)
	ListVersions(context.Context, knowledge.ListVersionsInput) (knowledge.VersionPage, error)
	GetVersion(context.Context, access.Principal, uuid.UUID, uuid.UUID) (knowledge.VersionDetail, error)
	Source(context.Context, access.Principal, uuid.UUID, uuid.UUID) (knowledge.SourceLookup, error)
	ExtractionPreview(context.Context, knowledge.ExtractionPreviewInput) (knowledge.ExtractionPreview, error)
	UpdateExtraction(context.Context, knowledge.UpdateExtractionInput) (knowledge.ExtractionUpdateResult, error)
	Review(context.Context, knowledge.ReviewInput) (knowledge.ReviewResult, error)
	Publish(context.Context, knowledge.PublishInput) (knowledge.VersionResult, error)
	Reprocess(context.Context, knowledge.ReprocessInput) (knowledge.ReprocessResult, error)
	Archive(context.Context, knowledge.ArchiveInput) (knowledge.ArchiveResult, error)
	LookupIntake(context.Context, knowledge.LookupIntakeInput) (knowledge.IntakeLookup, error)
}

// knowledgeHandlers owns every knowledge intake operation. It is deliberately
// separate from handlers in handlers.go: K5 builds and tests it alone and K6
// wires it into Dependencies/router without touching the legacy handler struct.
type knowledgeHandlers struct {
	intake  knowledgeIntake
	objects knowledge.ObjectStore
	logger  *slog.Logger
	tempDir string
}

func newKnowledgeHandlers(intake knowledgeIntake, objects knowledge.ObjectStore, logger *slog.Logger, tempDir string) *knowledgeHandlers {
	if logger == nil {
		logger = slog.Default()
	}
	if tempDir == "" {
		tempDir = defaultKnowledgeTempDir()
	}
	return &knowledgeHandlers{intake: intake, objects: objects, logger: logger, tempDir: tempDir}
}

// intakePolicy serves GET /api/v1/knowledge/intake-policy.
func (h *knowledgeHandlers) intakePolicy(c *gin.Context) {
	if !h.available(c) {
		return
	}
	writeData(c, http.StatusOK, h.intake.Policy(), nil)
}

// intakeLookup serves GET /api/v1/knowledge/intake-requests/{idempotency_key}.
// It is the retry controller's authoritative lookup and never treats a missing
// row as 404.
func (h *knowledgeHandlers) intakeLookup(c *gin.Context) {
	if !h.available(c) {
		return
	}
	key := c.Param("idempotency_key")
	if !knowledgeIdempotencyKeyPattern.MatchString(key) {
		writeError(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Supply a valid upload retry key.", gin.H{
			"pattern": knowledgeIdempotencyKeyPattern.String(), "maximum": 128,
		})
		return
	}
	operation := knowledge.IntakeOperation(strings.TrimSpace(c.Query("operation")))
	if operation != knowledge.OperationCreateDocument && operation != knowledge.OperationCreateVersion {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{
			"field": "operation", "allowed": []string{string(knowledge.OperationCreateDocument), string(knowledge.OperationCreateVersion)},
		})
		return
	}
	var documentID *uuid.UUID
	rawDocumentID := strings.TrimSpace(c.Query("document_id"))
	switch operation {
	case knowledge.OperationCreateVersion:
		parsed, err := uuid.Parse(rawDocumentID)
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_ID", "The resource ID is invalid.", gin.H{"parameter": "document_id"})
			return
		}
		documentID = &parsed
	default:
		if rawDocumentID != "" {
			writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "document_id"})
			return
		}
	}
	lookup, err := h.intake.LookupIntake(c.Request.Context(), knowledge.LookupIntakeInput{
		Actor: currentPrincipal(c), Operation: operation, DocumentID: documentID, IdempotencyKey: key,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, lookup, nil)
}

// createDocument serves POST /api/v1/knowledge/documents.
func (h *knowledgeHandlers) createDocument(c *gin.Context) {
	if !h.available(c) {
		return
	}
	key, attempt, ok := h.uploadHeaders(c)
	if !ok {
		return
	}
	policy := h.prepareKnowledgeBody(c, 0)
	upload, httpErr := readKnowledgeUpload(c, documentUploadFields(), knowledgeMultipartLimits{
		MaxFileBytes: policy.MaxFileBytes, MaxRequestBytes: policy.MaxMultipartRequestBytes, TempDir: h.tempDir,
	})
	if httpErr != nil {
		h.writeKnowledgeFailure(c, httpErr.Code, httpErr.Message, httpErr.Details)
		return
	}
	defer upload.Close()

	title := strings.TrimSpace(upload.Fields["title"])
	category := strings.TrimSpace(upload.Fields["category"])
	if title == "" || utf8.RuneCountInString(title) > knowledgeMaxTitleRunes {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "title"})
		return
	}
	if category == "" || utf8.RuneCountInString(category) > knowledgeMaxCategoryRunes {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "category"})
		return
	}
	versionNotes, notesOK := optionalVersionNotes(upload.Fields["version_notes"])
	if !notesOK {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "version_notes", "maximum": knowledgeMaxVersionNotesRunes})
		return
	}
	language, academicYear, invalidField := knowledgeMetadataFields(upload.Fields)
	if invalidField != "" {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": invalidField, "maximum": knowledgeMaxMetadataFieldRunes})
		return
	}
	unitRaw := strings.TrimSpace(upload.Fields["education_unit_id"])
	unitID, err := uuid.Parse(unitRaw)
	if err != nil {
		h.writeKnowledgeFailure(c, "INVALID_EDUCATION_UNIT", "Choose a valid education unit.", gin.H{"education_unit_id": unitRaw})
		return
	}
	validFrom, validUntil, validErr := parseKnowledgeValidity(upload.Fields["valid_from"], upload.Fields["valid_until"])
	if validErr != nil {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": validErr.Error()})
		return
	}
	result, err := h.intake.CreateDocument(c.Request.Context(), knowledge.CreateDocumentInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), IdempotencyKey: key, UploadAttempt: attempt,
		Title: title, EducationUnitID: unitID, Category: category,
		Language: language, AcademicYear: academicYear,
		ValidFrom: validFrom, ValidUntil: validUntil, VersionNotes: versionNotes,
		Filename: upload.Filename, DeclaredContentType: upload.DeclaredContentType, Size: upload.Size, Source: upload.File,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.writeCreated(c, result)
}

// listDocuments serves GET /api/v1/knowledge/documents.
func (h *knowledgeHandlers) listDocuments(c *gin.Context) {
	if !h.available(c) {
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", "Choose a valid page.", gin.H{"limit": c.Query("limit"), "offset": c.Query("offset")})
		return
	}
	query := strings.TrimSpace(c.Query("q"))
	if utf8.RuneCountInString(query) > knowledgeMaxQueryRunes {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "q"})
		return
	}
	attention, boolErr := optionalKnowledgeBool(c.Query("job_attention"))
	if boolErr != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "job_attention"})
		return
	}
	category := strings.TrimSpace(c.Query("category"))
	if utf8.RuneCountInString(category) > knowledgeMaxCategoryRunes {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "category", "maximum": knowledgeMaxCategoryRunes})
		return
	}
	hasPublishedVersion, hasPublishedErr := optionalKnowledgeBoolPointer(c.Query("has_published_version"))
	if hasPublishedErr != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "has_published_version"})
		return
	}
	var unitFilter *uuid.UUID
	if raw := strings.TrimSpace(c.Query("education_unit_id")); raw != "" {
		parsed, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			writeError(c, http.StatusBadRequest, "INVALID_EDUCATION_UNIT", "Choose a valid education unit.", gin.H{"education_unit_id": raw})
			return
		}
		unitFilter = &parsed
	}
	page, err := h.intake.ListDocuments(c.Request.Context(), knowledge.ListDocumentsInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c),
		Statuses: singleFilter(c.Query("status")), LatestStatuses: singleFilter(c.Query("latest_version_status")),
		LatestReviewDecision: strings.TrimSpace(c.Query("latest_review_decision")),
		Query:                query, Category: category, HasPublishedVersion: hasPublishedVersion, EducationUnitID: unitFilter,
		JobAttention: attention, Limit: limit, Offset: offset,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	items := page.Data
	if items == nil {
		items = []knowledge.DocumentSummary{}
	}
	writeData(c, http.StatusOK, items, &pagination{
		Limit: page.Meta.Pagination.Limit, Offset: page.Meta.Pagination.Offset, Total: page.Meta.Pagination.Total,
	})
}

// documentDetail serves GET /api/v1/knowledge/documents/{id}.
func (h *knowledgeHandlers) documentDetail(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	detail, err := h.intake.GetDocument(c.Request.Context(), currentPrincipal(c), documentID)
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, detail, nil)
}

// listVersions serves GET /api/v1/knowledge/documents/{id}/versions.
func (h *knowledgeHandlers) listVersions(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	limit, offset, err := parsePagination(c)
	if err != nil {
		writeError(c, http.StatusBadRequest, "INVALID_PAGINATION", "Choose a valid page.", gin.H{"limit": c.Query("limit"), "offset": c.Query("offset")})
		return
	}
	page, err := h.intake.ListVersions(c.Request.Context(), knowledge.ListVersionsInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID,
		Statuses: singleFilter(c.Query("status")), Limit: limit, Offset: offset,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	items := page.Data
	if items == nil {
		items = []knowledge.VersionSummary{}
	}
	writeData(c, http.StatusOK, items, &pagination{
		Limit: page.Meta.Pagination.Limit, Offset: page.Meta.Pagination.Offset, Total: page.Meta.Pagination.Total,
	})
}

// createVersion serves POST /api/v1/knowledge/documents/{id}/versions.
func (h *knowledgeHandlers) createVersion(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	key, attempt, ok := h.uploadHeaders(c)
	if !ok {
		return
	}
	policy := h.prepareKnowledgeBody(c, 0)
	upload, httpErr := readKnowledgeUpload(c, versionUploadFields(), knowledgeMultipartLimits{
		MaxFileBytes: policy.MaxFileBytes, MaxRequestBytes: policy.MaxMultipartRequestBytes, TempDir: h.tempDir,
	})
	if httpErr != nil {
		h.writeKnowledgeFailure(c, httpErr.Code, httpErr.Message, httpErr.Details)
		return
	}
	defer upload.Close()

	validFrom, validUntil, validErr := parseKnowledgeValidity(upload.Fields["valid_from"], upload.Fields["valid_until"])
	if validErr != nil {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": validErr.Error()})
		return
	}
	versionNotes, notesOK := optionalVersionNotes(upload.Fields["version_notes"])
	if !notesOK {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "version_notes", "maximum": knowledgeMaxVersionNotesRunes})
		return
	}
	language, academicYear, invalidField := knowledgeMetadataFields(upload.Fields)
	if invalidField != "" {
		h.writeKnowledgeFailure(c, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": invalidField, "maximum": knowledgeMaxMetadataFieldRunes})
		return
	}
	result, err := h.intake.CreateVersion(c.Request.Context(), knowledge.CreateVersionInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID,
		IdempotencyKey: key, UploadAttempt: attempt,
		Language: language, AcademicYear: academicYear,
		ValidFrom: validFrom, ValidUntil: validUntil, VersionNotes: versionNotes,
		Filename: upload.Filename, DeclaredContentType: upload.DeclaredContentType, Size: upload.Size, Source: upload.File,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.writeCreated(c, result)
}

// versionDetail serves GET /api/v1/knowledge/documents/{id}/versions/{version_id}.
func (h *knowledgeHandlers) versionDetail(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	detail, err := h.intake.GetVersion(c.Request.Context(), currentPrincipal(c), documentID, versionID)
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, detail, nil)
}

// extractionPreview serves GET .../versions/{version_id}/extraction.
func (h *knowledgeHandlers) extractionPreview(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	offset, limit, httpErr := parseExtractionWindow(c)
	if httpErr != nil {
		h.writeKnowledgeFailure(c, httpErr.Code, httpErr.Message, httpErr.Details)
		return
	}
	preview, err := h.intake.ExtractionPreview(c.Request.Context(), knowledge.ExtractionPreviewInput{
		Actor: currentPrincipal(c), DocumentID: documentID, VersionID: versionID, Offset: offset, Limit: limit,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, preview, nil)
}

// updateExtraction serves PUT .../versions/{version_id}/extraction.
func (h *knowledgeHandlers) updateExtraction(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	if !requireKnowledgeJSON(c) {
		return
	}
	h.prepareKnowledgeBody(c, h.intake.Policy().MaxExtractionJSONBytes)
	var request struct {
		ExpectedRevision int    `json:"expected_revision"`
		Text             string `json:"text"`
		Reason           string `json:"reason"`
	}
	if !h.decodeMutation(c, &request) {
		return
	}
	if request.ExpectedRevision < 1 {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "expected_revision"})
		return
	}
	result, err := h.intake.UpdateExtraction(c.Request.Context(), knowledge.UpdateExtractionInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID, VersionID: versionID,
		ExpectedRevision: request.ExpectedRevision, Text: request.Text, Reason: request.Reason,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, result, nil)
}

// reviewVersion serves POST .../versions/{version_id}/review.
func (h *knowledgeHandlers) reviewVersion(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	if !requireKnowledgeJSON(c) {
		return
	}
	h.setKnowledgeBodyDeadline(c)
	var request struct {
		ExpectedRevision int    `json:"expected_revision"`
		Decision         string `json:"decision"`
		Notes            string `json:"notes"`
	}
	if !h.decodeMutation(c, &request) {
		return
	}
	if request.ExpectedRevision < 1 {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "expected_revision"})
		return
	}
	result, err := h.intake.Review(c.Request.Context(), knowledge.ReviewInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID, VersionID: versionID,
		ExpectedRevision: request.ExpectedRevision, Decision: knowledge.ReviewDecision(request.Decision), Notes: request.Notes,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, result, nil)
}

// publishVersion serves POST .../versions/{version_id}/publish.
func (h *knowledgeHandlers) publishVersion(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	if !requireKnowledgeJSON(c) {
		return
	}
	h.setKnowledgeBodyDeadline(c)
	var request struct {
		ExpectedRevision int     `json:"expected_revision"`
		ValidFrom        *string `json:"valid_from"`
		ValidUntil       *string `json:"valid_until"`
	}
	if !h.decodeMutation(c, &request) {
		return
	}
	if request.ExpectedRevision < 1 {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "expected_revision"})
		return
	}
	validFrom, field, validErr := parseKnowledgeTime(request.ValidFrom, "valid_from")
	if validErr != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": field})
		return
	}
	validUntil, field, validErr := parseKnowledgeTime(request.ValidUntil, "valid_until")
	if validErr != nil {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": field})
		return
	}
	result, err := h.intake.Publish(c.Request.Context(), knowledge.PublishInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID, VersionID: versionID,
		ExpectedRevision: request.ExpectedRevision, ValidFrom: validFrom, ValidUntil: validUntil,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, result, nil)
}

// reprocessVersion serves POST .../versions/{version_id}/reprocess.
func (h *knowledgeHandlers) reprocessVersion(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	if !requireKnowledgeJSON(c) {
		return
	}
	h.setKnowledgeBodyDeadline(c)
	var request struct {
		ExpectedRevision int `json:"expected_revision"`
	}
	if !h.decodeMutation(c, &request) {
		return
	}
	if request.ExpectedRevision < 1 {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "expected_revision"})
		return
	}
	result, err := h.intake.Reprocess(c.Request.Context(), knowledge.ReprocessInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID, VersionID: versionID,
		ExpectedRevision: request.ExpectedRevision,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusAccepted, result, nil)
}

// previewSource serves GET .../versions/{version_id}/preview as inline image
// bytes. It shares Source's auth, unit scope, and archived/unpublished rules.
func (h *knowledgeHandlers) previewSource(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	if h.objects == nil {
		writeError(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Knowledge storage is unavailable.", nil)
		return
	}
	source, err := h.intake.Source(c.Request.Context(), currentPrincipal(c), documentID, versionID)
	if err != nil {
		h.failSource(c, err, versionID)
		return
	}
	if !knowledge.IsPreviewableMIME(source.MIMEType) {
		h.writeKnowledgeFailure(c, "PREVIEW_NOT_SUPPORTED", "This source format does not have an image preview.", gin.H{
			"supported_mime_types": knowledge.PreviewMIMETypes,
		})
		return
	}
	reader, size, err := h.objects.Open(c.Request.Context(), source.ObjectKey)
	if err != nil {
		h.failSource(c, err, versionID)
		return
	}
	defer func() { _ = reader.Close() }()
	if source.SizeBytes != nil && size != *source.SizeBytes {
		h.logger.ErrorContext(c.Request.Context(), "knowledge_preview_size_mismatch",
			"request_id", c.GetString(requestIDKey), "version_id", versionID,
			"metadata_bytes", *source.SizeBytes, "object_bytes", size)
		h.writeKnowledgeFailure(c, "STORAGE_INTEGRITY_ERROR", "The source needs administrator attention.", gin.H{"version_id": versionID})
		return
	}
	c.Header("Content-Type", source.MIMEType)
	c.Header("Content-Disposition", knowledgeInlineContentDisposition(source.Filename))
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cross-Origin-Resource-Policy", "same-origin")
	c.Status(http.StatusOK)
	if _, err := io.CopyBuffer(c.Writer, reader, make([]byte, knowledgeUploadBufferSize)); err != nil {
		_ = c.Error(err)
	}
}

// sourceDownload serves GET .../versions/{version_id}/source as bytes.
func (h *knowledgeHandlers) sourceDownload(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	versionID, ok := parsePathUUID(c, "version_id")
	if !ok {
		return
	}
	if h.objects == nil {
		writeError(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Knowledge storage is unavailable.", nil)
		return
	}
	source, err := h.intake.Source(c.Request.Context(), currentPrincipal(c), documentID, versionID)
	if err != nil {
		h.failSource(c, err, versionID)
		return
	}
	reader, size, err := h.objects.Open(c.Request.Context(), source.ObjectKey)
	if err != nil {
		h.failSource(c, err, versionID)
		return
	}
	defer func() { _ = reader.Close() }()
	if source.SizeBytes != nil && size != *source.SizeBytes {
		h.logger.ErrorContext(c.Request.Context(), "knowledge_source_size_mismatch",
			"request_id", c.GetString(requestIDKey), "version_id", versionID,
			"metadata_bytes", *source.SizeBytes, "object_bytes", size)
		h.writeKnowledgeFailure(c, "STORAGE_INTEGRITY_ERROR", "The source needs administrator attention.", gin.H{"version_id": versionID})
		return
	}
	c.Header("Content-Type", source.MIMEType)
	c.Header("Content-Disposition", knowledgeContentDisposition(source.Filename))
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Status(http.StatusOK)
	if _, err := io.CopyBuffer(c.Writer, reader, make([]byte, knowledgeUploadBufferSize)); err != nil {
		_ = c.Error(err)
	}
}

// archiveDocument serves POST /api/v1/knowledge/documents/{id}/archive.
func (h *knowledgeHandlers) archiveDocument(c *gin.Context) {
	if !h.available(c) {
		return
	}
	documentID, ok := parsePathUUID(c, "id")
	if !ok {
		return
	}
	if !requireKnowledgeJSON(c) {
		return
	}
	h.setKnowledgeBodyDeadline(c)
	var request struct {
		ExpectedRevision int    `json:"expected_revision"`
		Reason           string `json:"reason"`
	}
	if !h.decodeMutation(c, &request) {
		return
	}
	if request.ExpectedRevision < 1 {
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", gin.H{"field": "expected_revision"})
		return
	}
	result, err := h.intake.Archive(c.Request.Context(), knowledge.ArchiveInput{
		Actor: currentPrincipal(c), Request: h.requestMeta(c), DocumentID: documentID,
		ExpectedRevision: request.ExpectedRevision, Reason: request.Reason,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	writeData(c, http.StatusOK, result, nil)
}

func (h *knowledgeHandlers) available(c *gin.Context) bool {
	if h == nil || h.intake == nil {
		writeError(c, http.StatusServiceUnavailable, "KNOWLEDGE_UNAVAILABLE", "Knowledge management is temporarily unavailable.", nil)
		return false
	}
	return true
}

func (h *knowledgeHandlers) requestMeta(c *gin.Context) knowledge.RequestMeta {
	return knowledge.RequestMeta{RequestID: c.GetString(requestIDKey), TraceID: c.GetString(traceIDKey)}
}

// prepareKnowledgeBody installs the contract body cap before any read. Upload
// handlers pass 0 and keep the 27,000,000-byte multipart cap inside
// readKnowledgeUpload; the extraction edit passes the 12 MiB JSON cap.
func (h *knowledgeHandlers) prepareKnowledgeBody(c *gin.Context, maxBytes int64) knowledge.IntakePolicyView {
	policy := h.intake.Policy()
	h.setKnowledgeBodyDeadline(c)
	if maxBytes > 0 {
		applyKnowledgeBodyLimit(c, maxBytes)
	}
	return policy
}

func (h *knowledgeHandlers) setKnowledgeBodyDeadline(c *gin.Context) {
	setKnowledgeBodyDeadline(c, time.Duration(h.intake.Policy().BodyReadTimeoutMS)*time.Millisecond)
}

func (h *knowledgeHandlers) uploadHeaders(c *gin.Context) (string, int, bool) {
	key := strings.TrimSpace(c.GetHeader(knowledgeIdempotencyHeader))
	if !knowledgeIdempotencyKeyPattern.MatchString(key) {
		writeError(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Supply a valid upload retry key.", gin.H{
			"pattern": knowledgeIdempotencyKeyPattern.String(), "maximum": 128,
		})
		return "", 0, false
	}
	maximum := h.intake.Policy().MaxUploadAttempts
	raw := strings.TrimSpace(c.GetHeader(knowledgeUploadAttemptHeader))
	attempt, err := strconv.Atoi(raw)
	if err != nil || attempt < 1 || attempt > maximum {
		if err != nil {
			attempt = 0
		}
		writeError(c, http.StatusBadRequest, "INVALID_UPLOAD_ATTEMPT", "Upload attempts must be numbered 1 through 3.", gin.H{
			"attempt": attempt, "max_attempts": maximum,
		})
		return "", 0, false
	}
	return key, attempt, true
}

// decodeMutation strictly decodes a JSON mutation body. A body over maxBytes
// (when set) maps to 413 REQUEST_TOO_LARGE; everything else is INVALID_REQUEST.
func (h *knowledgeHandlers) decodeMutation(c *gin.Context, target any) bool {
	if err := decodeKnowledgeJSON(c, target); err != nil {
		if limit, tooLarge := knowledgeMaxBytesLimit(err); tooLarge {
			writeError(c, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The upload form is too large.", gin.H{"limit_bytes": limit})
			return false
		}
		writeError(c, http.StatusBadRequest, "INVALID_REQUEST", "The request is invalid.", nil)
		return false
	}
	return true
}

func (h *knowledgeHandlers) writeCreated(c *gin.Context, result knowledge.CreateIntakeResult) {
	if result.Replayed {
		c.Header(knowledgeReplayHeader, "true")
	}
	writeData(c, http.StatusCreated, result, nil)
}

func (h *knowledgeHandlers) fail(c *gin.Context, err error) {
	code, message, details := knowledgeErrorParts(err)
	if knowledgeErrorStatus(code) >= 500 {
		h.logger.ErrorContext(c.Request.Context(), "knowledge_handler_error",
			"request_id", c.GetString(requestIDKey), "code", code, "error", err)
	}
	h.writeKnowledgeFailure(c, code, message, details)
}

func (h *knowledgeHandlers) failSource(c *gin.Context, err error, versionID uuid.UUID) {
	code, message, details := knowledgeErrorParts(err)
	if details == nil && (code == "SOURCE_OBJECT_NOT_FOUND" || code == "STORAGE_INTEGRITY_ERROR") {
		details = gin.H{"version_id": versionID}
	}
	if knowledgeErrorStatus(code) >= 500 {
		h.logger.ErrorContext(c.Request.Context(), "knowledge_source_error",
			"request_id", c.GetString(requestIDKey), "version_id", versionID, "code", code, "error", err)
	}
	h.writeKnowledgeFailure(c, code, message, details)
}

func (h *knowledgeHandlers) writeKnowledgeFailure(c *gin.Context, code, message string, details any) {
	status := knowledgeErrorStatus(code)
	if status == 0 {
		status = http.StatusInternalServerError
	}
	if code == "" {
		code = "INTERNAL_ERROR"
	}
	if message == "" {
		message = knowledgeSafeMessage(code)
	}
	if code == "IDEMPOTENCY_IN_PROGRESS" {
		c.Header("Retry-After", "1")
	}
	writeError(c, status, code, message, details)
}

func knowledgeErrorStatus(code string) int {
	switch code {
	case "INVALID_REQUEST", "INVALID_MULTIPART", "MISSING_FILE", "INVALID_PAGINATION", "INVALID_ID",
		"INVALID_EDUCATION_UNIT", "INVALID_IDEMPOTENCY_KEY", "INVALID_UPLOAD_ATTEMPT", "INVALID_STATUS",
		"INVALID_DECISION", "INVALID_REASON", "INVALID_EXTRACTION_WINDOW":
		return http.StatusBadRequest
	case "UNAUTHENTICATED":
		return http.StatusUnauthorized
	case "FORBIDDEN", "SCOPE_FORBIDDEN":
		return http.StatusForbidden
	case "KNOWLEDGE_DOCUMENT_NOT_FOUND", "KNOWLEDGE_VERSION_NOT_FOUND", "SOURCE_OBJECT_NOT_FOUND":
		return http.StatusNotFound
	case "REQUEST_TIMEOUT":
		return http.StatusRequestTimeout
	case "INVALID_STATE_TRANSITION", "REVISION_CONFLICT", "IDEMPOTENCY_KEY_REUSED", "IDEMPOTENCY_IN_PROGRESS", "UPLOAD_ATTEMPTS_EXHAUSTED":
		return http.StatusConflict
	case "REQUEST_TOO_LARGE", "FILE_TOO_LARGE", "EXTRACTION_TOO_LARGE":
		return http.StatusRequestEntityTooLarge
	case "UNSUPPORTED_MEDIA_TYPE", "UNSUPPORTED_FILE_TYPE":
		return http.StatusUnsupportedMediaType
	case "INVALID_FILE_ENCODING", "EXTRACTION_EMPTY", "EXTRACTION_CHUNK_LIMIT", "INVALID_VALIDITY_WINDOW", "EDUCATION_UNIT_UNAVAILABLE", "IMAGE_PIXEL_LIMIT", "IMAGE_DECODE_ERROR":
		return http.StatusUnprocessableEntity
	case "PREVIEW_NOT_SUPPORTED":
		return http.StatusUnsupportedMediaType
	case "KNOWLEDGE_UNAVAILABLE", "STORAGE_UNAVAILABLE", "STORAGE_INTEGRITY_ERROR":
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func knowledgeErrorParts(err error) (string, string, any) {
	var domain *knowledge.DomainError
	if errors.As(err, &domain) {
		var details any
		if len(domain.Details) > 0 {
			details = domain.Details
		}
		return domain.Code, domain.Message, details
	}
	if code, ok := knowledge.ErrorCodeOf(err); ok {
		return string(code), knowledgeSafeMessage(string(code)), nil
	}
	return "", "", nil
}

// knowledgeSafeMessage duplicates the stable user-facing text owned by the
// knowledge package. Handler-side errors carry no cause so parser, storage, and
// database details never reach the browser.
func knowledgeSafeMessage(code string) string {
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
		return "The source needs administrator attention."
	default:
		return "The request is invalid."
	}
}

func documentUploadFields() map[string]struct{} {
	return map[string]struct{}{
		"title": {}, "education_unit_id": {}, "category": {}, "language": {},
		"academic_year": {}, "valid_from": {}, "valid_until": {},
		"version_notes": {},
	}
}

func versionUploadFields() map[string]struct{} {
	return map[string]struct{}{
		"language": {}, "academic_year": {}, "valid_from": {}, "valid_until": {},
		"version_notes": {},
	}
}

func optionalVersionNotes(value string) (*string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, true
	}
	if utf8.RuneCountInString(trimmed) > knowledgeMaxVersionNotesRunes {
		return nil, false
	}
	return &trimmed, true
}

func optionalString(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func knowledgeMetadataFields(fields map[string]string) (string, *string, string) {
	language := strings.TrimSpace(fields["language"])
	if utf8.RuneCountInString(language) > knowledgeMaxMetadataFieldRunes {
		return "", nil, "language"
	}
	var academicYear *string
	if value := strings.TrimSpace(fields["academic_year"]); value != "" {
		if utf8.RuneCountInString(value) > knowledgeMaxMetadataFieldRunes {
			return "", nil, "academic_year"
		}
		academicYear = &value
	}
	return language, academicYear, ""
}

func parseKnowledgeValidity(rawFrom, rawUntil string) (*time.Time, *time.Time, error) {
	validFrom, _, err := parseKnowledgeTime(optionalString(rawFrom), "valid_from")
	if err != nil {
		return nil, nil, errors.New("valid_from")
	}
	validUntil, _, err := parseKnowledgeTime(optionalString(rawUntil), "valid_until")
	if err != nil {
		return nil, nil, errors.New("valid_until")
	}
	return validFrom, validUntil, nil
}

func parseKnowledgeTime(raw *string, field string) (*time.Time, string, error) {
	if raw == nil {
		return nil, "", nil
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		return nil, field, err
	}
	parsed = parsed.UTC()
	return &parsed, "", nil
}

func singleFilter(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	return []string{trimmed}
}

func optionalKnowledgeBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return false, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("invalid boolean")
	}
}

// optionalKnowledgeBoolPointer keeps the absent/true/false distinction so the
// has_published_version filter is only applied when the caller sent it.
func optionalKnowledgeBoolPointer(raw string) (*bool, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return nil, nil
	}
	value, err := optionalKnowledgeBool(trimmed)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func parseExtractionWindow(c *gin.Context) (int, int, *knowledgeHTTPError) {
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			return 0, 0, newKnowledgeHTTPError(http.StatusBadRequest, knowledgeExtractionWindowError, "Choose a valid extraction range.", gin.H{"offset": c.Query("offset")})
		}
		offset = parsed
	}
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > knowledge.ExtractionMaximumLimit {
			return 0, 0, newKnowledgeHTTPError(http.StatusBadRequest, knowledgeExtractionWindowError, "Choose a valid extraction range.", gin.H{"limit": c.Query("limit"), "maximum": knowledge.ExtractionMaximumLimit})
		}
		limit = parsed
	}
	return offset, limit, nil
}

func requireKnowledgeJSON(c *gin.Context) bool {
	raw := strings.TrimSpace(c.GetHeader("Content-Type"))
	if raw == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil || strings.ToLower(mediaType) != "application/json" {
		writeError(c, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "The endpoint requires JSON or multipart form data.", gin.H{
			"allowed_types": []string{"application/json"},
		})
		return false
	}
	return true
}

func decodeKnowledgeJSON(c *gin.Context, target any) error {
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("Request body must contain exactly one JSON object.")
	}
	return nil
}

func knowledgeMaxBytesLimit(err error) (int64, bool) {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		return maxBytes.Limit, true
	}
	return 0, false
}
