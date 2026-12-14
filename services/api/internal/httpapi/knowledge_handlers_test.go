package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

// ---- fake intake service -------------------------------------------------

type fakeKnowledgeIntake struct {
	policy knowledge.IntakePolicyView

	createDocumentInput knowledge.CreateDocumentInput
	createVersionInput  knowledge.CreateVersionInput
	listDocumentsInput  knowledge.ListDocumentsInput
	listVersionsInput   knowledge.ListVersionsInput
	previewInput        knowledge.ExtractionPreviewInput
	updateInput         knowledge.UpdateExtractionInput
	reviewInput         knowledge.ReviewInput
	publishInput        knowledge.PublishInput
	reprocessInput      knowledge.ReprocessInput
	archiveInput        knowledge.ArchiveInput
	lookupInput         knowledge.LookupIntakeInput
	getDocumentID       uuid.UUID
	getVersionDocument  uuid.UUID
	getVersionID        uuid.UUID
	sourceDocument      uuid.UUID
	sourceVersion       uuid.UUID

	createResult    knowledge.CreateIntakeResult
	createErr       error
	documentPage    knowledge.DocumentPage
	documentPageErr error
	document        knowledge.DocumentDetail
	documentErr     error
	versionPage     knowledge.VersionPage
	versionPageErr  error
	version         knowledge.VersionDetail
	versionErr      error
	source          knowledge.SourceLookup
	sourceErr       error
	preview         knowledge.ExtractionPreview
	previewErr      error
	updateResult    knowledge.ExtractionUpdateResult
	updateErr       error
	reviewResult    knowledge.ReviewResult
	reviewErr       error
	publishResult   knowledge.VersionResult
	publishErr      error
	reprocessResult knowledge.ReprocessResult
	reprocessErr    error
	archiveResult   knowledge.ArchiveResult
	archiveErr      error
	lookup          knowledge.IntakeLookup
	lookupErr       error
}

func (f *fakeKnowledgeIntake) Policy() knowledge.IntakePolicyView { return f.policy }

func (f *fakeKnowledgeIntake) CreateDocument(_ context.Context, input knowledge.CreateDocumentInput) (knowledge.CreateIntakeResult, error) {
	f.createDocumentInput = input
	return f.createResult, f.createErr
}

func (f *fakeKnowledgeIntake) CreateVersion(_ context.Context, input knowledge.CreateVersionInput) (knowledge.CreateIntakeResult, error) {
	f.createVersionInput = input
	return f.createResult, f.createErr
}

func (f *fakeKnowledgeIntake) ListDocuments(_ context.Context, input knowledge.ListDocumentsInput) (knowledge.DocumentPage, error) {
	f.listDocumentsInput = input
	return f.documentPage, f.documentPageErr
}

func (f *fakeKnowledgeIntake) GetDocument(_ context.Context, _ access.Principal, documentID uuid.UUID) (knowledge.DocumentDetail, error) {
	f.getDocumentID = documentID
	return f.document, f.documentErr
}

func (f *fakeKnowledgeIntake) ListVersions(_ context.Context, input knowledge.ListVersionsInput) (knowledge.VersionPage, error) {
	f.listVersionsInput = input
	return f.versionPage, f.versionPageErr
}

func (f *fakeKnowledgeIntake) GetVersion(_ context.Context, _ access.Principal, documentID, versionID uuid.UUID) (knowledge.VersionDetail, error) {
	f.getVersionDocument, f.getVersionID = documentID, versionID
	return f.version, f.versionErr
}

func (f *fakeKnowledgeIntake) Source(_ context.Context, _ access.Principal, documentID, versionID uuid.UUID) (knowledge.SourceLookup, error) {
	f.sourceDocument, f.sourceVersion = documentID, versionID
	return f.source, f.sourceErr
}

func (f *fakeKnowledgeIntake) ExtractionPreview(_ context.Context, input knowledge.ExtractionPreviewInput) (knowledge.ExtractionPreview, error) {
	f.previewInput = input
	return f.preview, f.previewErr
}

func (f *fakeKnowledgeIntake) UpdateExtraction(_ context.Context, input knowledge.UpdateExtractionInput) (knowledge.ExtractionUpdateResult, error) {
	f.updateInput = input
	return f.updateResult, f.updateErr
}

func (f *fakeKnowledgeIntake) Review(_ context.Context, input knowledge.ReviewInput) (knowledge.ReviewResult, error) {
	f.reviewInput = input
	return f.reviewResult, f.reviewErr
}

func (f *fakeKnowledgeIntake) Publish(_ context.Context, input knowledge.PublishInput) (knowledge.VersionResult, error) {
	f.publishInput = input
	return f.publishResult, f.publishErr
}

func (f *fakeKnowledgeIntake) Reprocess(_ context.Context, input knowledge.ReprocessInput) (knowledge.ReprocessResult, error) {
	f.reprocessInput = input
	return f.reprocessResult, f.reprocessErr
}

func (f *fakeKnowledgeIntake) Archive(_ context.Context, input knowledge.ArchiveInput) (knowledge.ArchiveResult, error) {
	f.archiveInput = input
	return f.archiveResult, f.archiveErr
}

func (f *fakeKnowledgeIntake) LookupIntake(_ context.Context, input knowledge.LookupIntakeInput) (knowledge.IntakeLookup, error) {
	f.lookupInput = input
	return f.lookup, f.lookupErr
}

type fakeObjectStore struct {
	data     []byte
	openErr  error
	statErr  error
	statSize int64
}

func (f *fakeObjectStore) Put(context.Context, string, io.Reader, int64, string) error { return nil }

func (f *fakeObjectStore) Open(context.Context, string) (io.ReadCloser, int64, error) {
	if f.openErr != nil {
		return nil, 0, f.openErr
	}
	return io.NopCloser(bytes.NewReader(f.data)), int64(len(f.data)), nil
}

func (f *fakeObjectStore) Stat(context.Context, string) (knowledge.ObjectStat, error) {
	if f.statErr != nil {
		return knowledge.ObjectStat{}, f.statErr
	}
	size := f.statSize
	if size == 0 {
		size = int64(len(f.data))
	}
	return knowledge.ObjectStat{Key: "knowledge/unit/document/v1/object.txt", Size: size}, nil
}

// ---- fixtures ------------------------------------------------------------

func testPrincipal() access.Principal {
	return access.Principal{
		UserID:         uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"),
		OrganizationID: uuid.MustParse("cccccccc-cccc-4ccc-8ccc-cccccccccccc"),
		Email:          "reviewer@example.test",
		DisplayName:    "Reviewer",
		Assignments: []access.Assignment{{
			ID: uuid.New(), RoleKey: "knowledge_admin",
			Scope:       access.Scope{Type: access.ScopeAllUnits},
			Permissions: []string{knowledge.PermissionCreate, knowledge.PermissionReview, knowledge.PermissionPublish, knowledge.PermissionRead},
		}},
	}
}

func testPolicyView() knowledge.IntakePolicyView {
	policy := knowledge.DefaultIntakePolicy()
	return knowledge.IntakePolicyView{
		SupportedFormats:         []string{"txt", "md", "csv", "docx"},
		MaxFileBytes:             policy.MaxFileBytes,
		MaxMultipartRequestBytes: policy.MaxMultipartRequestBytes,
		MaxExtractionBytes:       policy.MaxExtractionBytes,
		MaxExtractionRunes:       policy.MaxExtractionRunes,
		MaxExtractionJSONBytes:   policy.MaxExtractionJSONBytes,
		ExtractionDefaultLimit:   knowledge.ExtractionDefaultLimit,
		ExtractionMaxLimit:       knowledge.ExtractionMaximumLimit,
		BodyReadTimeoutMS:        policy.BodyReadTimeout.Milliseconds(),
		MaxUploadAttempts:        policy.MaxUploadAttempts,
	}
}

func newTestHandlers(t *testing.T, intake knowledgeIntake, objects knowledge.ObjectStore) (*knowledgeHandlers, string) {
	t.Helper()
	tempDir := t.TempDir()
	return newKnowledgeHandlers(intake, objects, slog.New(slog.NewTextHandler(io.Discard, nil)), tempDir), tempDir
}

func newTestContext(t *testing.T, method, target string, body io.Reader) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, target, body)
	c.Set(requestIDKey, "req-test-1")
	c.Set(traceIDKey, strings.Repeat("a", 32))
	c.Set(principalKey, testPrincipal())
	return c, recorder
}

func setParams(c *gin.Context, pairs ...string) {
	for index := 0; index+1 < len(pairs); index += 2 {
		c.Params = append(c.Params, gin.Param{Key: pairs[index], Value: pairs[index+1]})
	}
}

func decodeBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, recorder.Body.String())
	}
	return body
}

func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	body := decodeBody(t, recorder)
	envelope, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %s", recorder.Body.String())
	}
	return fmt.Sprint(envelope["code"])
}

func int64Ptr(value int64) *int64 { return &value }

type uploadFixture struct {
	body        *bytes.Buffer
	contentType string
}

func newUpload(t *testing.T, fields map[string]string, filename, declaredType string, data []byte) uploadFixture {
	t.Helper()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatalf("write field: %v", err)
		}
	}
	if filename != "" {
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
		if declaredType != "" {
			header.Set("Content-Type", declaredType)
		}
		part, err := writer.CreatePart(header)
		if err != nil {
			t.Fatalf("create file part: %v", err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatalf("write file part: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return uploadFixture{body: &buffer, contentType: writer.FormDataContentType()}
}

func documentFields(unitID uuid.UUID) map[string]string {
	return map[string]string{
		"title": "Policy Handbook", "category": "policy",
		"education_unit_id": unitID.String(), "language": "id",
		"academic_year": "2026/2027", "valid_from": "2026-01-01T00:00:00Z",
		"valid_until": "2026-12-31T00:00:00Z", "version_notes": "  intake audit note  ",
	}
}

// ---- standalone construction --------------------------------------------

func TestKnowledgeHandlersConstructWithoutRouter(t *testing.T) {
	handlers := newKnowledgeHandlers(nil, nil, nil, t.TempDir())
	if handlers == nil || handlers.intake != nil || handlers.objects != nil {
		t.Fatalf("unexpected handlers: %#v", handlers)
	}
	// No route is registered anywhere by constructing the type.
	engine := gin.New()
	if got := len(engine.Routes()); got != 0 {
		t.Fatalf("construction added %d routes", got)
	}
}

// ---- 1. intake policy ----------------------------------------------------

func TestKnowledgeIntakePolicy(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView()}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := newTestContext(t, http.MethodGet, "/api/v1/knowledge/intake-policy", nil)
	handlers.intakePolicy(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	data := decodeBody(t, recorder)["data"].(map[string]any)
	if data["max_file_bytes"].(float64) != 25_000_000 || data["max_multipart_request_bytes"].(float64) != 27_000_000 {
		t.Fatalf("unexpected policy: %#v", data)
	}
	if data["max_upload_attempts"].(float64) != 3 || data["body_read_timeout_ms"].(float64) != 120_000 {
		t.Fatalf("unexpected limits: %#v", data)
	}
}

func TestKnowledgeUnavailable(t *testing.T) {
	handlers := newKnowledgeHandlers(nil, nil, nil, t.TempDir())
	c, recorder := newTestContext(t, http.MethodGet, "/api/v1/knowledge/intake-policy", nil)
	handlers.intakePolicy(c)
	if recorder.Code != http.StatusServiceUnavailable || errorCode(t, recorder) != "KNOWLEDGE_UNAVAILABLE" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 3/7. create document and version ------------------------------------

func TestKnowledgeCreateDocumentStreamsMultipart(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView()}
	documentID, versionID := uuid.New(), uuid.New()
	fake.createResult = knowledge.CreateIntakeResult{
		Document: knowledge.DocumentSummary{ID: documentID, Title: "Policy Handbook"},
		Version:  knowledge.VersionSummary{ID: versionID, DocumentID: documentID, VersionNumber: 1},
	}
	handlers, tempDir := newTestHandlers(t, fake, nil)
	unitID := uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	upload := newUpload(t, documentFields(unitID), `..\..\evil\policy.txt`, "text/plain", []byte("hello knowledge"))
	c, recorder := newTestContext(t, http.MethodPost, "/api/v1/knowledge/documents", upload.body)
	c.Request.Header.Set("Content-Type", upload.contentType)
	c.Request.Header.Set("Idempotency-Key", "key-1")
	c.Request.Header.Set("Knowledge-Upload-Attempt", "2")

	handlers.createDocument(c)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	input := fake.createDocumentInput
	if input.Title != "Policy Handbook" || input.Category != "policy" || input.EducationUnitID != unitID {
		t.Fatalf("unexpected input: %#v", input)
	}
	if input.Filename != "policy.txt" {
		t.Fatalf("filename traversal not reduced: %q", input.Filename)
	}
	if input.DeclaredContentType != "text/plain" || input.Size != int64(len("hello knowledge")) {
		t.Fatalf("unexpected source metadata: %#v", input)
	}
	if input.IdempotencyKey != "key-1" || input.UploadAttempt != 2 {
		t.Fatalf("idempotency not passed: %#v", input)
	}
	if input.VersionNotes == nil || *input.VersionNotes != "intake audit note" {
		t.Fatalf("version notes not trimmed: %#v", input.VersionNotes)
	}
	if input.Request.RequestID != "req-test-1" || input.Request.TraceID != strings.Repeat("a", 32) {
		t.Fatalf("request meta not passed: %#v", input.Request)
	}
	data := decodeBody(t, recorder)["data"].(map[string]any)
	if data["document"] == nil || data["version"] == nil {
		t.Fatalf("missing create data: %#v", data)
	}
	assertTempDirEmpty(t, tempDir)
}

func TestKnowledgeCreateDocumentReplayHeader(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), createResult: knowledge.CreateIntakeResult{Replayed: true}}
	handlers, _ := newTestHandlers(t, fake, nil)
	upload := newUpload(t, documentFields(uuid.New()), "policy.txt", "text/plain", []byte("x"))
	c, recorder := newTestContext(t, http.MethodPost, "/api/v1/knowledge/documents", upload.body)
	c.Request.Header.Set("Content-Type", upload.contentType)
	c.Request.Header.Set("Idempotency-Key", "key-1")
	c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
	handlers.createDocument(c)
	if recorder.Code != http.StatusCreated || recorder.Header().Get(knowledgeReplayHeader) != "true" {
		t.Fatalf("status=%d replay=%q", recorder.Code, recorder.Header().Get(knowledgeReplayHeader))
	}
}

func TestKnowledgeCreateVersion(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView()}
	handlers, _ := newTestHandlers(t, fake, nil)
	documentID := uuid.New()
	upload := newUpload(t, map[string]string{"language": "en", "version_notes": "  second revision  "}, "update.md", "text/markdown", []byte("# update"))
	c, recorder := newTestContext(t, http.MethodPost, "/api/v1/knowledge/documents/"+documentID.String()+"/versions", upload.body)
	setParams(c, "id", documentID.String())
	c.Request.Header.Set("Content-Type", upload.contentType)
	c.Request.Header.Set("Idempotency-Key", "key-2")
	c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
	handlers.createVersion(c)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.createVersionInput.DocumentID != documentID || fake.createVersionInput.Language != "en" {
		t.Fatalf("unexpected input: %#v", fake.createVersionInput)
	}
	if fake.createVersionInput.VersionNotes == nil || *fake.createVersionInput.VersionNotes != "second revision" {
		t.Fatalf("version notes not trimmed: %#v", fake.createVersionInput.VersionNotes)
	}
}

func TestKnowledgeCreateValidation(t *testing.T) {
	unitID := uuid.New()
	validHeaders := func(c *gin.Context, upload uploadFixture) {
		c.Request.Header.Set("Content-Type", upload.contentType)
		c.Request.Header.Set("Idempotency-Key", "key-1")
		c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
	}
	cases := []struct {
		name       string
		build      func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder)
		wantStatus int
		wantCode   string
	}{
		{
			name: "wrong content type",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				upload := newUpload(t, documentFields(unitID), "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				c.Request.Header.Set("Content-Type", "application/json")
				c.Request.Header.Set("Idempotency-Key", "key-1")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
				return c, recorder
			},
			wantStatus: http.StatusUnsupportedMediaType,
			wantCode:   "UNSUPPORTED_MEDIA_TYPE",
		},
		{
			name: "missing boundary",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				upload := newUpload(t, documentFields(unitID), "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				c.Request.Header.Set("Content-Type", "multipart/form-data")
				c.Request.Header.Set("Idempotency-Key", "key-1")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_MULTIPART",
		},
		{
			name: "missing file",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				upload := newUpload(t, documentFields(unitID), "", "", nil)
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				validHeaders(c, upload)
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "MISSING_FILE",
		},
		{
			name: "unknown field",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				fields := documentFields(unitID)
				fields["evil"] = "1"
				upload := newUpload(t, fields, "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				validHeaders(c, upload)
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_MULTIPART",
		},
		{
			name: "duplicate file part",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				var buffer bytes.Buffer
				writer := multipart.NewWriter(&buffer)
				for key, value := range documentFields(unitID) {
					_ = writer.WriteField(key, value)
				}
				for index := 0; index < 2; index++ {
					header := make(textproto.MIMEHeader)
					header.Set("Content-Disposition", `form-data; name="file"; filename="a.txt"`)
					header.Set("Content-Type", "text/plain")
					part, _ := writer.CreatePart(header)
					_, _ = part.Write([]byte("x"))
				}
				_ = writer.Close()
				c, recorder := newTestContext(t, http.MethodPost, "/", &buffer)
				c.Request.Header.Set("Content-Type", writer.FormDataContentType())
				c.Request.Header.Set("Idempotency-Key", "key-1")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_MULTIPART",
		},
		{
			name: "invalid idempotency key",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				upload := newUpload(t, documentFields(unitID), "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				c.Request.Header.Set("Content-Type", upload.contentType)
				c.Request.Header.Set("Idempotency-Key", "bad key!")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_IDEMPOTENCY_KEY",
		},
		{
			name: "invalid idempotency key header is rejected before read",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				c, recorder := newTestContext(t, http.MethodPost, "/", strings.NewReader("not a body"))
				c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
				c.Request.Header.Set("Idempotency-Key", "")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_IDEMPOTENCY_KEY",
		},
		{
			name: "attempt zero",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				upload := newUpload(t, documentFields(unitID), "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				c.Request.Header.Set("Content-Type", upload.contentType)
				c.Request.Header.Set("Idempotency-Key", "key-1")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "0")
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_UPLOAD_ATTEMPT",
		},
		{
			name: "attempt above maximum",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				upload := newUpload(t, documentFields(unitID), "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				c.Request.Header.Set("Content-Type", upload.contentType)
				c.Request.Header.Set("Idempotency-Key", "key-1")
				c.Request.Header.Set("Knowledge-Upload-Attempt", "4")
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_UPLOAD_ATTEMPT",
		},
		{
			name: "invalid unit",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				fields := documentFields(unitID)
				fields["education_unit_id"] = "not-a-uuid"
				upload := newUpload(t, fields, "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				validHeaders(c, upload)
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_EDUCATION_UNIT",
		},
		{
			name: "invalid validity timestamp",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				fields := documentFields(unitID)
				fields["valid_from"] = "yesterday"
				upload := newUpload(t, fields, "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				validHeaders(c, upload)
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name: "overlong version notes",
			build: func(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
				fields := documentFields(unitID)
				fields["version_notes"] = strings.Repeat("😀", knowledgeMaxVersionNotesRunes+1)
				upload := newUpload(t, fields, "a.txt", "text/plain", []byte("x"))
				c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
				validHeaders(c, upload)
				return c, recorder
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &fakeKnowledgeIntake{policy: testPolicyView()}
			handlers, tempDir := newTestHandlers(t, fake, nil)
			c, recorder := testCase.build(t)
			handlers.createDocument(c)
			if recorder.Code != testCase.wantStatus || errorCode(t, recorder) != testCase.wantCode {
				t.Fatalf("status=%d code=%s body=%s", recorder.Code, errorCode(t, recorder), recorder.Body.String())
			}
			assertTempDirEmpty(t, tempDir)
		})
	}
}

func TestKnowledgeMetadataFieldBounds(t *testing.T) {
	unitID := uuid.New()
	documentID := uuid.New()
	for _, testCase := range []struct {
		name             string
		field            string
		value            string
		wantStatus       int
		wantField        string
		wantStored       string
		wantAcademicYear string
	}{
		{name: "language 16 runes accepted", field: "language", value: strings.Repeat("😀", knowledgeMaxMetadataFieldRunes), wantStatus: http.StatusCreated, wantStored: strings.Repeat("😀", knowledgeMaxMetadataFieldRunes)},
		{name: "language 17 runes rejected", field: "language", value: strings.Repeat("😀", knowledgeMaxMetadataFieldRunes+1), wantStatus: http.StatusBadRequest, wantField: "language"},
		{name: "academic year 16 runes accepted", field: "academic_year", value: "  " + strings.Repeat("😀", knowledgeMaxMetadataFieldRunes) + "  ", wantStatus: http.StatusCreated, wantAcademicYear: strings.Repeat("😀", knowledgeMaxMetadataFieldRunes)},
		{name: "academic year 17 runes rejected", field: "academic_year", value: strings.Repeat("😀", knowledgeMaxMetadataFieldRunes+1), wantStatus: http.StatusBadRequest, wantField: "academic_year"},
	} {
		t.Run("document/"+testCase.name, func(t *testing.T) {
			fake := &fakeKnowledgeIntake{policy: testPolicyView()}
			handlers, _ := newTestHandlers(t, fake, nil)
			fields := documentFields(unitID)
			fields[testCase.field] = testCase.value
			upload := newUpload(t, fields, "policy.txt", "text/plain", []byte("x"))
			c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
			c.Request.Header.Set("Content-Type", upload.contentType)
			c.Request.Header.Set("Idempotency-Key", "key-1")
			c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
			handlers.createDocument(c)
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if testCase.wantStatus == http.StatusBadRequest {
				if errorCode(t, recorder) != "INVALID_REQUEST" || fake.createDocumentInput.Title != "" {
					t.Fatalf("code=%s input=%#v", errorCode(t, recorder), fake.createDocumentInput)
				}
				details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
				if details["field"] != testCase.wantField || details["maximum"].(float64) != knowledgeMaxMetadataFieldRunes {
					t.Fatalf("details=%#v", details)
				}
				return
			}
			if testCase.field == "language" && fake.createDocumentInput.Language != testCase.wantStored {
				t.Fatalf("language=%q", fake.createDocumentInput.Language)
			}
			if testCase.field == "academic_year" && (fake.createDocumentInput.AcademicYear == nil || *fake.createDocumentInput.AcademicYear != testCase.wantAcademicYear) {
				t.Fatalf("academic_year=%v", fake.createDocumentInput.AcademicYear)
			}
		})
		t.Run("version/"+testCase.name, func(t *testing.T) {
			fake := &fakeKnowledgeIntake{policy: testPolicyView()}
			handlers, _ := newTestHandlers(t, fake, nil)
			fields := map[string]string{"language": "id", testCase.field: testCase.value}
			upload := newUpload(t, fields, "update.txt", "text/plain", []byte("x"))
			c, recorder := newTestContext(t, http.MethodPost, "/", upload.body)
			setParams(c, "id", documentID.String())
			c.Request.Header.Set("Content-Type", upload.contentType)
			c.Request.Header.Set("Idempotency-Key", "key-2")
			c.Request.Header.Set("Knowledge-Upload-Attempt", "1")
			handlers.createVersion(c)
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if testCase.wantStatus == http.StatusBadRequest {
				if errorCode(t, recorder) != "INVALID_REQUEST" || fake.createVersionInput.DocumentID != uuid.Nil {
					t.Fatalf("code=%s input=%#v", errorCode(t, recorder), fake.createVersionInput)
				}
				details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
				if details["field"] != testCase.wantField || details["maximum"].(float64) != knowledgeMaxMetadataFieldRunes {
					t.Fatalf("details=%#v", details)
				}
				return
			}
			if testCase.field == "language" && fake.createVersionInput.Language != testCase.wantStored {
				t.Fatalf("language=%q", fake.createVersionInput.Language)
			}
			if testCase.field == "academic_year" && (fake.createVersionInput.AcademicYear == nil || *fake.createVersionInput.AcademicYear != testCase.wantAcademicYear) {
				t.Fatalf("academic_year=%v", fake.createVersionInput.AcademicYear)
			}
		})
	}
}

func assertTempDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read temp dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("temp dir not cleaned: %v", entries)
	}
}

// ---- 4/5/6. list and detail ----------------------------------------------

func TestKnowledgeListDocuments(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), documentPage: knowledge.DocumentPage{
		Data: []knowledge.DocumentSummary{{ID: uuid.New(), Title: "A"}},
		Meta: knowledge.PageMeta{Pagination: knowledge.Pagination{Limit: 10, Offset: 5, Total: 7}},
	}}
	handlers, _ := newTestHandlers(t, fake, nil)
	unitID := uuid.New()
	target := "/api/v1/knowledge/documents?limit=10&offset=5&status=published&latest_version_status=pending_review&latest_review_decision=changes_requested&q=policy&job_attention=true&category=policy&has_published_version=false&education_unit_id=" + unitID.String()
	c, recorder := newTestContext(t, http.MethodGet, target, nil)
	handlers.listDocuments(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	input := fake.listDocumentsInput
	if input.Limit != 10 || input.Offset != 5 || len(input.Statuses) != 1 || input.Statuses[0] != "published" || !input.JobAttention || input.Query != "policy" {
		t.Fatalf("unexpected filters: %#v", input)
	}
	if input.Category != "policy" || input.HasPublishedVersion == nil || *input.HasPublishedVersion || input.EducationUnitID == nil || *input.EducationUnitID != unitID || input.LatestReviewDecision != "changes_requested" {
		t.Fatalf("flow filters not passed: %#v", input)
	}

	c, recorder = newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents", nil)
	handlers.listDocuments(c)
	if fake.listDocumentsInput.HasPublishedVersion != nil || fake.listDocumentsInput.EducationUnitID != nil || fake.listDocumentsInput.Category != "" || fake.listDocumentsInput.LatestReviewDecision != "" {
		t.Fatalf("absent filters were applied: %#v", fake.listDocumentsInput)
	}
	body := decodeBody(t, recorder)
	if _, ok := body["data"].([]any); !ok {
		t.Fatalf("data is not an array: %#v", body["data"])
	}
	meta := body["meta"].(map[string]any)
	pagination := meta["pagination"].(map[string]any)
	if pagination["total"].(float64) != 7 || pagination["limit"].(float64) != 10 {
		t.Fatalf("unexpected pagination: %#v", pagination)
	}
}

func TestKnowledgeListDocumentsInvalidQueries(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView()}
	handlers, _ := newTestHandlers(t, fake, nil)
	cases := []struct {
		query      string
		wantStatus int
		wantCode   string
	}{
		{"?limit=0", http.StatusBadRequest, "INVALID_PAGINATION"},
		{"?offset=-1", http.StatusBadRequest, "INVALID_PAGINATION"},
		{"?limit=101", http.StatusBadRequest, "INVALID_PAGINATION"},
		{"?job_attention=maybe", http.StatusBadRequest, "INVALID_REQUEST"},
		{"?has_published_version=maybe", http.StatusBadRequest, "INVALID_REQUEST"},
		{"?category=" + strings.Repeat("x", 101), http.StatusBadRequest, "INVALID_REQUEST"},
		{"?education_unit_id=not-a-uuid", http.StatusBadRequest, "INVALID_EDUCATION_UNIT"},
		{"?q=" + strings.Repeat("x", 201), http.StatusBadRequest, "INVALID_REQUEST"},
	}
	for _, testCase := range cases {
		c, recorder := newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents"+testCase.query, nil)
		handlers.listDocuments(c)
		if recorder.Code != testCase.wantStatus || errorCode(t, recorder) != testCase.wantCode {
			t.Fatalf("query=%s status=%d code=%s", testCase.query, recorder.Code, errorCode(t, recorder))
		}
	}
}

func TestKnowledgeListDocumentsReviewDecisionValidationAndAuth(t *testing.T) {
	service := knowledge.NewIntakeService(&knowledgeListStub{}, nil, knowledge.DefaultIntakePolicy())
	handlers := newKnowledgeHandlers(service, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), t.TempDir())
	c, recorder := newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents?latest_review_decision=maybe", nil)
	handlers.listDocuments(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_DECISION" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
	if details["parameter"] != "latest_review_decision" {
		t.Fatalf("details parameter = %#v", details["parameter"])
	}
	allowed, ok := details["allowed"].([]any)
	if !ok || len(allowed) != 3 || allowed[0] != "approved" || allowed[1] != "changes_requested" || allowed[2] != "rejected" {
		t.Fatalf("details allowed = %#v", details["allowed"])
	}

	for _, decision := range []string{"approved", "changes_requested", "rejected"} {
		c, recorder = newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents?latest_review_decision="+decision, nil)
		handlers.listDocuments(c)
		if recorder.Code != http.StatusOK || service == nil {
			t.Fatalf("decision=%s status=%d body=%s", decision, recorder.Code, recorder.Body.String())
		}
	}

	router := NewRouter(Dependencies{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test", Authenticator: staticAuthenticator{principal: testPrincipal()}})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/documents?latest_review_decision=changes_requested", nil)
	authRecorder := httptest.NewRecorder()
	router.ServeHTTP(authRecorder, request)
	if authRecorder.Code != http.StatusUnauthorized || !strings.Contains(authRecorder.Body.String(), `"code":"UNAUTHENTICATED"`) {
		t.Fatalf("unauthenticated status=%d body=%s", authRecorder.Code, authRecorder.Body.String())
	}
}

type knowledgeListStub struct {
	knowledge.IntakeRepository
}

func (s *knowledgeListStub) ListDocuments(context.Context, knowledge.ListDocumentsInput, bool, []uuid.UUID) ([]knowledge.DocumentSummary, int64, error) {
	return []knowledge.DocumentSummary{}, 0, nil
}

func TestKnowledgeDocumentDetail(t *testing.T) {
	detail := knowledge.DocumentDetail{DocumentSummary: knowledge.DocumentSummary{ID: uuid.New(), Title: "Detail"}}
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), document: detail}
	handlers, _ := newTestHandlers(t, fake, nil)
	documentID := uuid.New()
	c, recorder := newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents/"+documentID.String(), nil)
	setParams(c, "id", documentID.String())
	handlers.documentDetail(c)
	if recorder.Code != http.StatusOK || fake.getDocumentID != documentID {
		t.Fatalf("status=%d id=%s", recorder.Code, fake.getDocumentID)
	}

	c, recorder = newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents/not-a-uuid", nil)
	setParams(c, "id", "not-a-uuid")
	handlers.documentDetail(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_ID" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.documentErr = &knowledge.DomainError{Code: "KNOWLEDGE_DOCUMENT_NOT_FOUND", Message: "The document is not available.", Details: map[string]any{"id": documentID}}
	c, recorder = newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String())
	handlers.documentDetail(c)
	if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != "KNOWLEDGE_DOCUMENT_NOT_FOUND" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestKnowledgeListVersionsAndDetail(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{
		policy:      testPolicyView(),
		versionPage: knowledge.VersionPage{Data: []knowledge.VersionSummary{{ID: versionID}}, Meta: knowledge.PageMeta{Pagination: knowledge.Pagination{Limit: 50, Total: 1}}},
		version:     knowledge.VersionDetail{VersionSummary: knowledge.VersionSummary{ID: versionID, DocumentID: documentID}},
	}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := newTestContext(t, http.MethodGet, "/api/v1/knowledge/documents/"+documentID.String()+"/versions", nil)
	setParams(c, "id", documentID.String())
	handlers.listVersions(c)
	if recorder.Code != http.StatusOK || fake.listVersionsInput.DocumentID != documentID {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	c, recorder = newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.versionDetail(c)
	if recorder.Code != http.StatusOK || fake.getVersionDocument != documentID || fake.getVersionID != versionID {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	c, recorder = newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String(), "version_id", "bad")
	handlers.versionDetail(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_ID" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 9. extraction preview -----------------------------------------------

func TestKnowledgeExtractionPreview(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), preview: knowledge.ExtractionPreview{
		VersionID: versionID, Revision: 3, Offset: 0, Limit: 10, TotalChars: 10, Text: "hello",
	}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := newTestContext(t, http.MethodGet, "/?offset=0&limit=10", nil)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.extractionPreview(c)
	if recorder.Code != http.StatusOK || fake.previewInput.Limit != 10 || fake.previewInput.DocumentID != documentID {
		t.Fatalf("status=%d input=%#v", recorder.Code, fake.previewInput)
	}

	for _, query := range []string{"?offset=-1", "?limit=0", "?limit=1000001", "?offset=abc"} {
		c, recorder = newTestContext(t, http.MethodGet, "/"+query, nil)
		setParams(c, "id", documentID.String(), "version_id", versionID.String())
		handlers.extractionPreview(c)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_EXTRACTION_WINDOW" {
			t.Fatalf("query=%s status=%d body=%s", query, recorder.Code, recorder.Body.String())
		}
	}
}

// ---- 10. extraction update ----------------------------------------------

func postJSON(t *testing.T, method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, recorder := newTestContext(t, method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, recorder
}

func TestKnowledgeUpdateExtraction(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), updateResult: knowledge.ExtractionUpdateResult{ContentSHA256: "abc", Reason: "fix typo"}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := postJSON(t, http.MethodPut, "/", `{"expected_revision":4,"text":"corrected","reason":"fix typo"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.updateExtraction(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.updateInput.ExpectedRevision != 4 || fake.updateInput.Text != "corrected" || fake.updateInput.Reason != "fix typo" {
		t.Fatalf("unexpected input: %#v", fake.updateInput)
	}

	c, recorder = postJSON(t, http.MethodPut, "/", `{"expected_revision":4,"text":"x","reason":"ok","extra":true}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.updateExtraction(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_REQUEST" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	c, recorder = postJSON(t, http.MethodPut, "/", `{"expected_revision":0,"text":"x","reason":"ok"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.updateExtraction(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_REQUEST" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.updateErr = &knowledge.DomainError{Code: "EXTRACTION_EMPTY", Message: "The extraction is empty.", Details: map[string]any{"version_id": versionID}}
	c, recorder = postJSON(t, http.MethodPut, "/", `{"expected_revision":4,"text":" ","reason":"ok"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.updateExtraction(c)
	if recorder.Code != http.StatusUnprocessableEntity || errorCode(t, recorder) != "EXTRACTION_EMPTY" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.updateErr = &knowledge.DomainError{Code: "EXTRACTION_TOO_LARGE", Message: "The extraction is too large."}
	c, recorder = postJSON(t, http.MethodPut, "/", `{"expected_revision":4,"text":"ok","reason":"ok"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.updateExtraction(c)
	if recorder.Code != http.StatusRequestEntityTooLarge || errorCode(t, recorder) != "EXTRACTION_TOO_LARGE" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestKnowledgeUpdateExtractionBodyCap(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	policy := testPolicyView()
	policy.MaxExtractionJSONBytes = 64
	fake := &fakeKnowledgeIntake{policy: policy}
	handlers, _ := newTestHandlers(t, fake, nil)
	body := `{"expected_revision":4,"text":"` + strings.Repeat("a", 128) + `","reason":"ok"}`
	c, recorder := postJSON(t, http.MethodPut, "/", body)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.updateExtraction(c)
	if recorder.Code != http.StatusRequestEntityTooLarge || errorCode(t, recorder) != "REQUEST_TOO_LARGE" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 11. review ----------------------------------------------------------

func TestKnowledgeReview(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), reviewResult: knowledge.ReviewResult{Version: knowledge.VersionSummary{ID: versionID, Revision: 5}}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := postJSON(t, http.MethodPost, "/", `{"expected_revision":4,"decision":"approved","notes":"looks good"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.reviewVersion(c)
	if recorder.Code != http.StatusOK || fake.reviewInput.Decision != knowledge.ReviewApproved {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.reviewErr = &knowledge.DomainError{Code: "REVISION_CONFLICT", Message: "This item changed after it was loaded. Reload and retry.", Details: map[string]any{
		"resource_type": "version", "current_revision": 5, "expected_revision": 4, "current_status": "pending_review", "latest_version_status": "pending_review",
	}}
	c, recorder = postJSON(t, http.MethodPost, "/", `{"expected_revision":4,"decision":"approved"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.reviewVersion(c)
	if recorder.Code != http.StatusConflict || errorCode(t, recorder) != "REVISION_CONFLICT" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
	if details["current_revision"].(float64) != 5 || details["expected_revision"].(float64) != 4 {
		t.Fatalf("unexpected conflict details: %#v", details)
	}

	fake.reviewErr = &knowledge.DomainError{Code: "INVALID_DECISION", Message: "Choose approve, request changes, or reject."}
	c, recorder = postJSON(t, http.MethodPost, "/", `{"expected_revision":4,"decision":"maybe"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.reviewVersion(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_DECISION" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 12. publish ---------------------------------------------------------

func TestKnowledgePublish(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), publishResult: knowledge.VersionResult{Version: knowledge.VersionSummary{ID: versionID, Status: "published"}}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := postJSON(t, http.MethodPost, "/", `{"expected_revision":4,"valid_from":"2026-01-01T00:00:00Z","valid_until":"2026-12-31T00:00:00Z"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.publishVersion(c)
	if recorder.Code != http.StatusOK || fake.publishInput.ValidUntil == nil {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	c, recorder = postJSON(t, http.MethodPost, "/", `{"expected_revision":4,"valid_from":"nope"}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.publishVersion(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_REQUEST" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.publishErr = &knowledge.DomainError{Code: "INVALID_STATE_TRANSITION", Message: "Refresh. This action is no longer available.", Details: map[string]any{"current_status": "pending_review"}}
	c, recorder = postJSON(t, http.MethodPost, "/", `{"expected_revision":4}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.publishVersion(c)
	if recorder.Code != http.StatusConflict || errorCode(t, recorder) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.publishErr = &knowledge.DomainError{Code: "INVALID_VALIDITY_WINDOW", Message: "valid_until must be on or after valid_from."}
	c, recorder = postJSON(t, http.MethodPost, "/", `{"expected_revision":4}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.publishVersion(c)
	if recorder.Code != http.StatusUnprocessableEntity || errorCode(t, recorder) != "INVALID_VALIDITY_WINDOW" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 13. reprocess -------------------------------------------------------

func TestKnowledgeReprocess(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), reprocessResult: knowledge.ReprocessResult{DiscardedManualEdit: true}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := postJSON(t, http.MethodPost, "/", `{"expected_revision":4}`)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.reprocessVersion(c)
	if recorder.Code != http.StatusAccepted || !fake.reprocessResult.DiscardedManualEdit {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 14. source ----------------------------------------------------------

func TestKnowledgeSourceDownload(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	filename := "Kebijakan PPDB 2026.txt"
	payload := []byte("source bytes")
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
		DocumentID: documentID, VersionID: versionID, ObjectKey: "knowledge/x/y/v1/z.txt",
		Filename: filename, MIMEType: "text/plain", SizeBytes: int64Ptr(int64(len(payload))),
	}}
	handlers, _ := newTestHandlers(t, fake, &fakeObjectStore{data: payload})
	c, recorder := newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.sourceDownload(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Body.String() != string(payload) {
		t.Fatalf("unexpected body: %q", recorder.Body.String())
	}
	headers := recorder.Header()
	if headers.Get("Content-Type") != "text/plain" || headers.Get("Content-Length") != fmt.Sprint(len(payload)) {
		t.Fatalf("unexpected headers: %#v", headers)
	}
	if headers.Get("X-Content-Type-Options") != "nosniff" || headers.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("missing security headers: %#v", headers)
	}
	disposition := headers.Get("Content-Disposition")
	if !strings.HasPrefix(disposition, `attachment; filename="Kebijakan_PPDB_2026.txt"; filename*=UTF-8''`) {
		t.Fatalf("unexpected disposition: %q", disposition)
	}
	if !strings.Contains(disposition, "Kebijakan%20PPDB%202026.txt") {
		t.Fatalf("missing RFC 5987 filename: %q", disposition)
	}
}

func TestKnowledgeSourceErrorsStayJSON(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), sourceErr: &knowledge.DomainError{Code: "SOURCE_OBJECT_NOT_FOUND", Message: "The source file is missing."}}
	handlers, _ := newTestHandlers(t, fake, &fakeObjectStore{})
	c, recorder := newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.sourceDownload(c)
	if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != "SOURCE_OBJECT_NOT_FOUND" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
	if details["version_id"] != versionID.String() {
		t.Fatalf("missing version_id detail: %#v", details)
	}

	fake.sourceErr = nil
	fake.source = knowledge.SourceLookup{DocumentID: documentID, VersionID: versionID, Filename: "a.txt", MIMEType: "text/plain", SizeBytes: int64Ptr(99)}
	handlers, _ = newTestHandlers(t, fake, &fakeObjectStore{data: []byte("short")})
	c, recorder = newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.sourceDownload(c)
	if recorder.Code != http.StatusServiceUnavailable || errorCode(t, recorder) != "STORAGE_INTEGRITY_ERROR" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.source.SizeBytes = nil
	handlers, _ = newTestHandlers(t, fake, &fakeObjectStore{data: []byte("short")})
	c, recorder = newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", documentID.String(), "version_id", versionID.String())
	handlers.sourceDownload(c)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "short" || recorder.Header().Get("Content-Length") != "5" {
		t.Fatalf("nil size status=%d body=%q headers=%v", recorder.Code, recorder.Body.String(), recorder.Header())
	}
}

// ---- 15. archive ---------------------------------------------------------

func TestKnowledgeArchive(t *testing.T) {
	documentID := uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), archiveResult: knowledge.ArchiveResult{ArchiveReason: "superseded"}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := postJSON(t, http.MethodPost, "/", `{"expected_revision":2,"reason":"superseded"}`)
	setParams(c, "id", documentID.String())
	handlers.archiveDocument(c)
	if recorder.Code != http.StatusOK || fake.archiveInput.Reason != "superseded" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	fake.archiveErr = &knowledge.DomainError{Code: "INVALID_REASON", Message: "Enter a reason between 3 and 500 characters."}
	c, recorder = postJSON(t, http.MethodPost, "/", `{"expected_revision":2,"reason":"x"}`)
	setParams(c, "id", documentID.String())
	handlers.archiveDocument(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_REASON" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

// ---- 2. intake lookup ----------------------------------------------------

func TestKnowledgeIntakeLookup(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), lookup: knowledge.IntakeLookup{Found: false}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := newTestContext(t, http.MethodGet, "/?operation=create_document", nil)
	c.Params = gin.Params{{Key: "idempotency_key", Value: "key-1"}}
	handlers.intakeLookup(c)
	if recorder.Code != http.StatusOK || fake.lookupInput.Operation != knowledge.OperationCreateDocument {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	data := decodeBody(t, recorder)["data"].(map[string]any)
	if data["found"] != false {
		t.Fatalf("unexpected lookup: %#v", data)
	}

	documentID := uuid.New()
	fake.lookup = knowledge.IntakeLookup{Found: true, State: strPtr("in_progress"), Attempts: 2}
	c, recorder = newTestContext(t, http.MethodGet, "/?operation=create_version&document_id="+documentID.String(), nil)
	c.Params = gin.Params{{Key: "idempotency_key", Value: "key-1"}}
	handlers.intakeLookup(c)
	if recorder.Code != http.StatusOK || fake.lookupInput.DocumentID == nil || *fake.lookupInput.DocumentID != documentID {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	for _, target := range []string{
		"/?operation=delete_document",
		"/?operation=create_version",
		"/?operation=create_document&document_id=" + documentID.String(),
	} {
		c, recorder = newTestContext(t, http.MethodGet, target, nil)
		c.Params = gin.Params{{Key: "idempotency_key", Value: "key-1"}}
		handlers.intakeLookup(c)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("target=%s status=%d body=%s", target, recorder.Code, recorder.Body.String())
		}
	}

	c, recorder = newTestContext(t, http.MethodGet, "/?operation=create_document", nil)
	c.Params = gin.Params{{Key: "idempotency_key", Value: "bad key!"}}
	handlers.intakeLookup(c)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_IDEMPOTENCY_KEY" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func strPtr(value string) *string { return &value }

// ---- error mapping -------------------------------------------------------

func TestKnowledgeErrorStatusMapping(t *testing.T) {
	cases := map[string]int{
		"INVALID_REQUEST": 400, "INVALID_MULTIPART": 400, "MISSING_FILE": 400, "INVALID_PAGINATION": 400,
		"INVALID_ID": 400, "INVALID_EDUCATION_UNIT": 400, "INVALID_IDEMPOTENCY_KEY": 400, "INVALID_UPLOAD_ATTEMPT": 400,
		"INVALID_STATUS": 400, "INVALID_DECISION": 400, "INVALID_REASON": 400, "INVALID_EXTRACTION_WINDOW": 400,
		"UNAUTHENTICATED": 401, "FORBIDDEN": 403, "SCOPE_FORBIDDEN": 403,
		"KNOWLEDGE_DOCUMENT_NOT_FOUND": 404, "KNOWLEDGE_VERSION_NOT_FOUND": 404, "SOURCE_OBJECT_NOT_FOUND": 404,
		"REQUEST_TIMEOUT":          408,
		"INVALID_STATE_TRANSITION": 409, "REVISION_CONFLICT": 409, "IDEMPOTENCY_KEY_REUSED": 409,
		"IDEMPOTENCY_IN_PROGRESS": 409, "UPLOAD_ATTEMPTS_EXHAUSTED": 409,
		"REQUEST_TOO_LARGE": 413, "FILE_TOO_LARGE": 413, "EXTRACTION_TOO_LARGE": 413,
		"UNSUPPORTED_MEDIA_TYPE": 415, "UNSUPPORTED_FILE_TYPE": 415,
		"INVALID_FILE_ENCODING": 422, "EXTRACTION_EMPTY": 422, "EXTRACTION_CHUNK_LIMIT": 422,
		"INVALID_VALIDITY_WINDOW": 422, "EDUCATION_UNIT_UNAVAILABLE": 422,
		"INTERNAL_ERROR":        500,
		"KNOWLEDGE_UNAVAILABLE": 503, "STORAGE_UNAVAILABLE": 503, "STORAGE_INTEGRITY_ERROR": 503,
	}
	for code, want := range cases {
		if got := knowledgeErrorStatus(code); got != want {
			t.Fatalf("code=%s got=%d want=%d", code, got, want)
		}
	}
}

func TestKnowledgeConflictHeaders(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), documentErr: &knowledge.DomainError{
		Code: "IDEMPOTENCY_IN_PROGRESS", Message: "The previous upload is still finishing. Retry shortly.",
		Details: map[string]any{"retry_after_seconds": 1},
	}}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", uuid.New().String())
	handlers.documentDetail(c)
	if recorder.Code != http.StatusConflict || recorder.Header().Get("Retry-After") != "1" {
		t.Fatalf("status=%d retry-after=%q", recorder.Code, recorder.Header().Get("Retry-After"))
	}
}

func TestKnowledgePermissionErrors(t *testing.T) {
	documentID := uuid.New()
	unitID := uuid.New()
	cases := []struct {
		err      error
		code     string
		contains string
	}{
		{&knowledge.DomainError{Code: "FORBIDDEN", Message: "You do not have the required permission.", Details: map[string]any{"required_permission": knowledge.PermissionRead}}, "FORBIDDEN", "required_permission"},
		{&knowledge.DomainError{Code: "SCOPE_FORBIDDEN", Message: "This item is outside your authorized unit scope.", Details: map[string]any{"resource_type": "document", "resource_id": documentID, "education_unit_id": unitID}}, "SCOPE_FORBIDDEN", "education_unit_id"},
	}
	for _, testCase := range cases {
		fake := &fakeKnowledgeIntake{policy: testPolicyView(), documentErr: testCase.err}
		handlers, _ := newTestHandlers(t, fake, nil)
		c, recorder := newTestContext(t, http.MethodGet, "/", nil)
		setParams(c, "id", documentID.String())
		handlers.documentDetail(c)
		if recorder.Code != http.StatusForbidden || errorCode(t, recorder) != testCase.code {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
		if _, ok := details[testCase.contains]; !ok {
			t.Fatalf("missing %s in %#v", testCase.contains, details)
		}
	}
}

func TestKnowledgeInternalErrorHidesCause(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), documentErr: fmt.Errorf("sql: table secret_pg_catalog does not exist")}
	handlers, _ := newTestHandlers(t, fake, nil)
	c, recorder := newTestContext(t, http.MethodGet, "/", nil)
	setParams(c, "id", uuid.New().String())
	handlers.documentDetail(c)
	if recorder.Code != http.StatusInternalServerError || errorCode(t, recorder) != "INTERNAL_ERROR" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "secret_pg_catalog") {
		t.Fatalf("internal detail leaked: %s", recorder.Body.String())
	}
}
