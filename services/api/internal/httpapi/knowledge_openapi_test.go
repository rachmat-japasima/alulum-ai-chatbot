package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

// A49: K5 owns knowledgeHandlers in its own file and handlers.go is untouched;
// K6 adds the Dependencies/router seam and the complete OpenAPI contract.
func TestA49KnowledgeIntakeSeamIsSeparateFromLegacyHandlers(t *testing.T) {
	root := repoRoot(t)
	handlersBody, err := os.ReadFile(filepath.Join(root, "services", "api", "internal", "httpapi", "handlers.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"knowledgeHandlers", "KnowledgeIntake", "ObjectStore"} {
		if strings.Contains(string(handlersBody), forbidden) {
			t.Fatalf("handlers.go references %s; the K5/K6 seam must stay out of it", forbidden)
		}
	}

	knowledgeBody, err := os.ReadFile(filepath.Join(root, "services", "api", "internal", "httpapi", "knowledge_handlers.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"type knowledgeHandlers struct", "func newKnowledgeHandlers("} {
		if !strings.Contains(string(knowledgeBody), required) {
			t.Fatalf("knowledge_handlers.go is missing %q", required)
		}
	}

	dependencies := reflect.TypeOf(Dependencies{})
	for _, field := range []string{"KnowledgeIntake", "ObjectStore"} {
		if _, ok := dependencies.FieldByName(field); !ok {
			t.Fatalf("Dependencies is missing wiring field %s", field)
		}
	}
	if reflect.TypeOf(knowledgeHandlers{}).NumField() != 4 {
		t.Fatalf("knowledgeHandlers fields = %d, want 4", reflect.TypeOf(knowledgeHandlers{}).NumField())
	}
}

func TestKnowledgeRouteRegistrationAndAuthenticatedGroup(t *testing.T) {
	router := NewRouter(Dependencies{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test", Authenticator: staticAuthenticator{principal: testPrincipal()}})

	live := map[string]struct{}{}
	for _, route := range router.Routes() {
		if strings.HasPrefix(route.Path, "/api/v1/knowledge") {
			live[route.Method+" "+normalizeRoutePath(route.Path)] = struct{}{}
		}
	}
	for _, expected := range knowledgeRouteOperations() {
		if _, ok := live[expected]; !ok {
			t.Errorf("route %s is not registered", expected)
		}
	}
	if len(live) != len(knowledgeRouteOperations()) {
		t.Errorf("knowledge route count = %d, want %d: %v", len(live), len(knowledgeRouteOperations()), live)
	}

	for _, operation := range knowledgeRouteOperations() {
		method, path, _ := strings.Cut(operation, " ")
		request := httptest.NewRequest(method, samplePath(path), nil)
		request.Header.Set("Idempotency-Key", "route-check")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), `"code":"UNAUTHENTICATED"`) {
			t.Fatalf("%s outside auth = %d %s", operation, recorder.Code, recorder.Body.String())
		}
	}
}

func TestKnowledgePageAndLookupEnvelopes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	unitID, documentID := uuid.New(), uuid.New()
	intake := &fakeKnowledgeIntake{policy: testPolicyView()}
	intake.documentPage = knowledge.DocumentPage{
		Data: []knowledge.DocumentSummary{{ID: documentID, Title: "Policy", EducationUnitID: unitID}},
		Meta: knowledge.PageMeta{Pagination: knowledge.Pagination{Limit: 10, Offset: 5, Total: 7}},
	}
	intake.versionPage = knowledge.VersionPage{
		Data: []knowledge.VersionSummary{{ID: uuid.New(), DocumentID: documentID}},
		Meta: knowledge.PageMeta{Pagination: knowledge.Pagination{Limit: 50, Offset: 0, Total: 1}},
	}
	intake.lookup = knowledge.IntakeLookup{Found: false, Attempts: 1}
	router := NewRouter(Dependencies{
		Logger: logger, Environment: "test", Authenticator: staticAuthenticator{principal: testPrincipal()},
		KnowledgeIntake: intake, ObjectStore: &fakeObjectStore{},
	})

	type envelope struct {
		Data json.RawMessage `json:"data"`
		Meta struct {
			RequestID  string `json:"request_id"`
			TraceID    string `json:"trace_id"`
			Pagination *struct {
				Limit  int   `json:"limit"`
				Offset int   `json:"offset"`
				Total  int64 `json:"total"`
			} `json:"pagination"`
		} `json:"meta"`
	}
	assertEnvelope := func(target string, wantPagination bool) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.Header.Set("Authorization", "Bearer test")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body=%s", target, recorder.Code, recorder.Body.String())
		}
		var body envelope
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s is not an envelope: %v", target, err)
		}
		if len(body.Data) == 0 || body.Meta.RequestID == "" || body.Meta.TraceID == "" {
			t.Fatalf("%s envelope = %s", target, recorder.Body.String())
		}
		if wantPagination != (body.Meta.Pagination != nil) {
			t.Fatalf("%s pagination presence = %v, want %v", target, body.Meta.Pagination != nil, wantPagination)
		}
		if wantPagination && (body.Meta.Pagination.Limit != 10 || body.Meta.Pagination.Offset != 5 || body.Meta.Pagination.Total != 7) {
			t.Fatalf("%s pagination = %+v", target, body.Meta.Pagination)
		}
	}
	assertEnvelope("/api/v1/knowledge/documents?limit=10&offset=5", true)
	assertEnvelope("/api/v1/knowledge/intake-requests/key-1?operation=create_document", false)
	if intake.listDocumentsInput.Limit != 10 || intake.listDocumentsInput.Offset != 5 {
		t.Fatalf("list pagination was not parsed: %+v", intake.listDocumentsInput)
	}

	versions := httptest.NewRecorder()
	versionsRequest := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/documents/"+documentID.String()+"/versions", nil)
	versionsRequest.Header.Set("Authorization", "Bearer test")
	router.ServeHTTP(versions, versionsRequest)
	if versions.Code != http.StatusOK || !strings.Contains(versions.Body.String(), `"pagination"`) {
		t.Fatalf("version page = %d %s", versions.Code, versions.Body.String())
	}
}

// sendKnowledgeBody drives one authenticated request through NewRouter so the
// global 1 MiB limiter and the per-route knowledge limiter are both active.
func sendKnowledgeBody(t *testing.T, router *gin.Engine, method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, body)
	request.Header.Set("Authorization", "Bearer test")
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Idempotency-Key", "upload-key-1")
	request.Header.Set("Knowledge-Upload-Attempt", "1")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestKnowledgeBodyLimitsReplaceTheGlobalCap(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	intake := &fakeKnowledgeIntake{policy: testPolicyView()}
	router := NewRouter(Dependencies{
		Logger: logger, Environment: "test", Authenticator: staticAuthenticator{principal: testPrincipal()},
		KnowledgeIntake: intake, ObjectStore: &fakeObjectStore{},
	})

	if knowledgeMultipartBodyLimit != 27_000_000 || knowledgeExtractionBodyLimit != 12_582_912 || knowledgeBodyReadTimeout != 120*time.Second {
		t.Fatalf("knowledge limits changed: %d %d %s", knowledgeMultipartBodyLimit, knowledgeExtractionBodyLimit, knowledgeBodyReadTimeout)
	}

	oversizedFile := bytes.Repeat([]byte("a"), 1536*1024)
	documentUpload := newUpload(t, documentFields(uuid.New()), "policy.txt", "text/plain", oversizedFile)
	recorder := sendKnowledgeBody(t, router, http.MethodPost, "/api/v1/knowledge/documents", documentUpload.body, documentUpload.contentType)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("document upload over 1 MiB = %d %s", recorder.Code, recorder.Body.String())
	}

	versionUpload := newUpload(t, map[string]string{"language": "id"}, "policy.txt", "text/plain", oversizedFile)
	recorder = sendKnowledgeBody(t, router, http.MethodPost, "/api/v1/knowledge/documents/"+uuid.NewString()+"/versions", versionUpload.body, versionUpload.contentType)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("version upload over 1 MiB = %d %s", recorder.Code, recorder.Body.String())
	}

	extractionBody, err := json.Marshal(map[string]any{
		"expected_revision": 1, "text": strings.Repeat("b", 1500*1024), "reason": "reprocess",
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder = sendKnowledgeBody(t, router, http.MethodPut, "/api/v1/knowledge/documents/"+uuid.NewString()+"/versions/"+uuid.NewString()+"/extraction", bytes.NewReader(extractionBody), "application/json")
	if recorder.Code != http.StatusOK {
		t.Fatalf("extraction over 1 MiB = %d %s", recorder.Code, recorder.Body.String())
	}

	reviewBody, err := json.Marshal(map[string]any{
		"expected_revision": 1, "decision": "approved", "notes": strings.Repeat("c", 1500*1024),
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder = sendKnowledgeBody(t, router, http.MethodPost, "/api/v1/knowledge/documents/"+uuid.NewString()+"/versions/"+uuid.NewString()+"/review", bytes.NewReader(reviewBody), "application/json")
	if recorder.Code != http.StatusRequestEntityTooLarge || !strings.Contains(recorder.Body.String(), `"code":"REQUEST_TOO_LARGE"`) {
		t.Fatalf("non-streaming route escaped the 1 MiB cap: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestKnowledgeSourceDownloadResponse(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	payload := []byte("synthetic source bytes")
	intake := &fakeKnowledgeIntake{policy: testPolicyView()}
	intake.source = knowledge.SourceLookup{
		DocumentID: uuid.New(), VersionID: uuid.New(), UnitID: uuid.New(),
		ObjectKey: "knowledge/unit/document/v1/object.txt",
		Filename:  "policy.txt", MIMEType: "text/plain", SizeBytes: int64Ptr(int64(len(payload))),
	}
	router := NewRouter(Dependencies{
		Logger: logger, Environment: "test", Authenticator: staticAuthenticator{principal: testPrincipal()},
		KnowledgeIntake: intake, ObjectStore: &fakeObjectStore{data: payload},
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/documents/"+uuid.NewString()+"/versions/"+uuid.NewString()+"/source", nil)
	request.Header.Set("Authorization", "Bearer test")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !bytes.Equal(recorder.Body.Bytes(), payload) {
		t.Fatalf("source = %d %q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Content-Type") != "text/plain" ||
		!strings.HasPrefix(recorder.Header().Get("Content-Disposition"), "attachment;") ||
		recorder.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("source headers = %v", recorder.Header())
	}
}

func TestKnowledgeServerTimeoutSeam(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "services", "api", "internal", "app", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, literal := range []string{
		"ReadHeaderTimeout: 5 * time.Second",
		"ReadTimeout:       0",
		"IdleTimeout:       60 * time.Second",
		"knowledge.NewFSObjectStore(cfg.KnowledgeStorageLocalRoot)",
		"knowledge.NewIntakeService(",
	} {
		if !strings.Contains(string(body), literal) {
			t.Fatalf("app.go is missing the approved server/storage seam %q", literal)
		}
	}
	if strings.Contains(string(body), "ReadTimeout:       15 * time.Second") {
		t.Fatal("whole-request 15s read timeout still blocks the approved upload window")
	}
}

func knowledgeRouteOperations() []string {
	return []string{
		"GET /api/v1/knowledge/intake-policy",
		"GET /api/v1/knowledge/intake-requests/{idempotency_key}",
		"POST /api/v1/knowledge/documents",
		"GET /api/v1/knowledge/documents",
		"GET /api/v1/knowledge/documents/{id}",
		"GET /api/v1/knowledge/documents/{id}/versions",
		"POST /api/v1/knowledge/documents/{id}/versions",
		"GET /api/v1/knowledge/documents/{id}/versions/{version_id}",
		"GET /api/v1/knowledge/documents/{id}/versions/{version_id}/extraction",
		"PUT /api/v1/knowledge/documents/{id}/versions/{version_id}/extraction",
		"POST /api/v1/knowledge/documents/{id}/versions/{version_id}/review",
		"POST /api/v1/knowledge/documents/{id}/versions/{version_id}/publish",
		"POST /api/v1/knowledge/documents/{id}/versions/{version_id}/reprocess",
		"GET /api/v1/knowledge/documents/{id}/versions/{version_id}/source",
		"GET /api/v1/knowledge/documents/{id}/versions/{version_id}/preview",
		"POST /api/v1/knowledge/documents/{id}/archive",
	}
}

func samplePath(registered string) string {
	replacer := strings.NewReplacer(
		"{idempotency_key}", "key-1",
		"{version_id}", uuid.NewString(),
		"{id}", uuid.NewString(),
	)
	return replacer.Replace(registered)
}
