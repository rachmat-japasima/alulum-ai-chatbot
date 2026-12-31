package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

func previewRouter(t *testing.T, fake *fakeKnowledgeIntake, objects knowledge.ObjectStore) *httpTestRouter {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var loggerBuffer bytes.Buffer
	if testing.Verbose() {
		logger = slog.New(slog.NewJSONHandler(&loggerBuffer, nil))
	}
	router := NewRouter(Dependencies{
		Logger: logger, Environment: "test",
		Authenticator:   staticAuthenticator{principal: testPrincipal()},
		KnowledgeIntake: fake, ObjectStore: objects,
	})
	return &httpTestRouter{router: router, logs: &loggerBuffer}
}

type httpTestRouter struct {
	router http.Handler
	logs   *bytes.Buffer
}

func (r *httpTestRouter) get(target string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Authorization", "Bearer test")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	r.router.ServeHTTP(recorder, request)
	return recorder
}

func TestKnowledgePreviewReturnsExactImageBytesAndSecurityHeaders(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	payload := []byte("\x89PNG\r\n\x1a\nsynthetic-preview-bytes")
	filename := "Kebijakan PPDB 2026.png"
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
		DocumentID: documentID, VersionID: versionID, UnitID: uuid.New(),
		ObjectKey: "knowledge/x/y/v1/z.png", Filename: filename, MIMEType: "image/png",
		SizeBytes: int64Ptr(int64(len(payload))),
	}}
	server := previewRouter(t, fake, &fakeObjectStore{data: payload})
	target := "/api/v1/knowledge/documents/" + documentID.String() + "/versions/" + versionID.String() + "/preview"
	recorder := server.get(target, map[string]string{
		"Range":            "bytes=0-3",
		"X-Internal-Debug": "must-not-echo",
	})
	if recorder.Code != http.StatusOK || !bytes.Equal(recorder.Body.Bytes(), payload) {
		t.Fatalf("preview status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if fake.sourceDocument != documentID || fake.sourceVersion != versionID {
		t.Fatalf("source lookup = %s/%s", fake.sourceDocument, fake.sourceVersion)
	}
	headers := recorder.Header()
	expected := map[string]string{
		"Content-Type":                 "image/png",
		"Content-Length":               strconv.Itoa(len(payload)),
		"Cache-Control":                "private, no-store",
		"X-Content-Type-Options":       "nosniff",
		"Content-Security-Policy":      "default-src 'none'; sandbox",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for name, want := range expected {
		if got := headers.Get(name); got != want {
			t.Fatalf("%s = %q, want %q (headers=%v)", name, got, want, headers)
		}
	}
	disposition := headers.Get("Content-Disposition")
	if !strings.HasPrefix(disposition, `inline; filename="Kebijakan_PPDB_2026.png"; filename*=UTF-8''`) ||
		!strings.Contains(disposition, "Kebijakan%20PPDB%202026.png") {
		t.Fatalf("disposition = %q", disposition)
	}
	if headers.Get("Accept-Ranges") != "" || headers.Get("X-Internal-Debug") != "" {
		t.Fatalf("unexpected forwarded/range headers: %v", headers)
	}
	if headers.Get("X-Request-ID") == "" || headers.Get("X-Trace-ID") == "" {
		t.Fatalf("missing correlation headers: %v", headers)
	}
	if strings.Contains(recorder.Body.String(), "api.deepseek.com") || strings.Contains(recorder.Body.String(), "test-key") {
		t.Fatal("preview leaked provider details")
	}
}

func TestKnowledgePreviewRejectsUnsupportedFormatsWith415(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	payload := []byte("not an image payload")
	for _, mime := range []string{"text/plain", "text/markdown", "text/csv", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "application/pdf", "image/gif", "image/svg+xml"} {
		t.Run(mime, func(t *testing.T) {
			fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
				DocumentID: documentID, VersionID: versionID, UnitID: uuid.New(),
				ObjectKey: "knowledge/x/y/v1/z.bin", Filename: "source.bin", MIMEType: mime,
				SizeBytes: int64Ptr(int64(len(payload))),
			}}
			server := previewRouter(t, fake, &fakeObjectStore{data: payload})
			target := "/api/v1/knowledge/documents/" + documentID.String() + "/versions/" + versionID.String() + "/preview"
			recorder := server.get(target, nil)
			if recorder.Code != http.StatusUnsupportedMediaType || errorCode(t, recorder) != "PREVIEW_NOT_SUPPORTED" {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if strings.Contains(recorder.Body.String(), string(payload)) {
				t.Fatal("unsupported preview returned source bytes")
			}
			if ct := recorder.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("content-type = %q", ct)
			}
			details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
			supported, ok := details["supported_mime_types"].([]any)
			if !ok || len(supported) != 3 || supported[0] != "image/png" || supported[1] != "image/jpeg" || supported[2] != "image/webp" {
				t.Fatalf("supported_mime_types = %#v", details)
			}
			for _, header := range []string{"Content-Security-Policy", "Cross-Origin-Resource-Policy"} {
				if recorder.Header().Get(header) != "" {
					t.Fatalf("415 error unexpectedly set %s", header)
				}
			}
		})
	}
}

func TestKnowledgePreviewAuthScopeErrorsAndArchivedConsistency(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	target := "/api/v1/knowledge/documents/" + documentID.String() + "/versions/" + versionID.String() + "/preview"
	payload := []byte("synthetic image bytes")

	t.Run("unauthenticated", func(t *testing.T) {
		router := NewRouter(Dependencies{
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
			Authenticator: staticAuthenticator{principal: testPrincipal()},
		})
		request := httptest.NewRequest(http.MethodGet, target, nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), `"code":"UNAUTHENTICATED"`) {
			t.Fatalf("unauth status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	errorsByCode := []struct {
		code       string
		message    string
		details    map[string]any
		wantStatus int
	}{
		{"SCOPE_FORBIDDEN", "outside scope", map[string]any{"education_unit_id": uuid.New().String()}, http.StatusForbidden},
		{"KNOWLEDGE_VERSION_NOT_FOUND", "not found", nil, http.StatusNotFound},
		{"SOURCE_OBJECT_NOT_FOUND", "missing", nil, http.StatusNotFound},
		{"STORAGE_INTEGRITY_ERROR", "integrity", nil, http.StatusServiceUnavailable},
		{"STORAGE_UNAVAILABLE", "unavailable", nil, http.StatusServiceUnavailable},
		{"KNOWLEDGE_DOCUMENT_NOT_FOUND", "missing", nil, http.StatusNotFound},
	}
	for _, test := range errorsByCode {
		t.Run(test.code, func(t *testing.T) {
			fake := &fakeKnowledgeIntake{policy: testPolicyView(), sourceErr: &knowledge.DomainError{Code: test.code, Message: test.message, Details: test.details}}
			server := previewRouter(t, fake, &fakeObjectStore{data: payload})
			recorder := server.get(target, nil)
			if recorder.Code != test.wantStatus || errorCode(t, recorder) != test.code {
				t.Fatalf("status=%d body=%s, want %d/%s", recorder.Code, recorder.Body.String(), test.wantStatus, test.code)
			}
			if strings.Contains(recorder.Body.String(), string(payload)) {
				t.Fatal("error response leaked bytes")
			}
		})
	}

	t.Run("missing object", func(t *testing.T) {
		fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
			DocumentID: documentID, VersionID: versionID, UnitID: uuid.New(),
			ObjectKey: "knowledge/x/y/v1/z.png", Filename: "source.png", MIMEType: "image/png", SizeBytes: int64Ptr(int64(len(payload))),
		}}
		server := previewRouter(t, fake, &fakeObjectStore{openErr: &knowledge.DomainError{Code: "SOURCE_OBJECT_NOT_FOUND", Message: "missing"}})
		recorder := server.get(target, nil)
		if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != "SOURCE_OBJECT_NOT_FOUND" {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("size mismatch", func(t *testing.T) {
		fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
			DocumentID: documentID, VersionID: versionID, UnitID: uuid.New(),
			ObjectKey: "knowledge/x/y/v1/z.png", Filename: "source.png", MIMEType: "image/png", SizeBytes: int64Ptr(99),
		}}
		server := previewRouter(t, fake, &fakeObjectStore{data: payload})
		recorder := server.get(target, nil)
		if recorder.Code != http.StatusServiceUnavailable || errorCode(t, recorder) != "STORAGE_INTEGRITY_ERROR" {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("invalid ids", func(t *testing.T) {
		fake := &fakeKnowledgeIntake{policy: testPolicyView()}
		server := previewRouter(t, fake, &fakeObjectStore{})
		recorder := server.get("/api/v1/knowledge/documents/not-a-uuid/versions/x/preview", nil)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "INVALID_ID" {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})

	t.Run("archived or unpublished source stays previewable like source", func(t *testing.T) {
		fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
			DocumentID: documentID, VersionID: versionID, UnitID: uuid.New(),
			ObjectKey: "knowledge/x/y/v1/z.webp", Filename: "arsip.webp", MIMEType: "image/webp", SizeBytes: int64Ptr(int64(len(payload))),
		}}
		server := previewRouter(t, fake, &fakeObjectStore{data: payload})
		recorder := server.get(target, nil)
		if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "image/webp" {
			t.Fatalf("status=%d headers=%v body=%s", recorder.Code, recorder.Header(), recorder.Body.String())
		}
	})

	t.Run("method not allowed", func(t *testing.T) {
		fake := &fakeKnowledgeIntake{policy: testPolicyView()}
		server := previewRouter(t, fake, &fakeObjectStore{data: payload})
		request := httptest.NewRequest(http.MethodPost, target, nil)
		request.Header.Set("Authorization", "Bearer test")
		recorder := httptest.NewRecorder()
		server.router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST preview status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	})
}

func TestKnowledgeUploadImagePixelLimitReturns422WithDetails(t *testing.T) {
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), createErr: &knowledge.DomainError{
		Code: "IMAGE_PIXEL_LIMIT", Message: "The image dimensions exceed the allowed limit.",
		Details: map[string]any{"max_pixels": int64(40_000_000), "max_side_px": 8192},
	}}
	router := NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		Authenticator:   staticAuthenticator{principal: testPrincipal()},
		KnowledgeIntake: fake, ObjectStore: &fakeObjectStore{},
	})
	upload := newUpload(t, documentFields(uuid.New()), "scan.png", "image/png", []byte("\x89PNG\r\n\x1a\nsynthetic"))
	recorder := sendKnowledgeBody(t, router, http.MethodPost, "/api/v1/knowledge/documents", upload.body, upload.contentType)
	if recorder.Code != http.StatusUnprocessableEntity || errorCode(t, recorder) != "IMAGE_PIXEL_LIMIT" {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	details := decodeBody(t, recorder)["error"].(map[string]any)["details"].(map[string]any)
	if details["max_pixels"] != float64(40_000_000) || details["max_side_px"] != float64(8192) {
		t.Fatalf("details = %#v", details)
	}
	fake.createErr = &knowledge.DomainError{Code: "IMAGE_DECODE_ERROR", Message: "The image could not be decoded."}
	upload = newUpload(t, documentFields(uuid.New()), "scan.png", "image/png", []byte("\x89PNG\r\n\x1a\nsynthetic"))
	recorder = sendKnowledgeBody(t, router, http.MethodPost, "/api/v1/knowledge/documents", upload.body, upload.contentType)
	if recorder.Code != http.StatusUnprocessableEntity || errorCode(t, recorder) != "IMAGE_DECODE_ERROR" {
		t.Fatalf("decode status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestPreviewResponseJSONSchemaKeys(t *testing.T) {
	documentID, versionID := uuid.New(), uuid.New()
	fake := &fakeKnowledgeIntake{policy: testPolicyView(), source: knowledge.SourceLookup{
		DocumentID: documentID, VersionID: versionID, ObjectKey: "knowledge/x/y/v1/z.pdf", Filename: "source.pdf", MIMEType: "application/pdf",
	}}
	server := previewRouter(t, fake, &fakeObjectStore{})
	target := "/api/v1/knowledge/documents/" + documentID.String() + "/versions/" + versionID.String() + "/preview"
	recorder := server.get(target, nil)
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	envelope := body["error"].(map[string]any)
	for _, key := range []string{"code", "message", "details", "request_id"} {
		if _, ok := envelope[key]; !ok {
			t.Fatalf("415 envelope missing %s: %s", key, recorder.Body.String())
		}
	}
}
