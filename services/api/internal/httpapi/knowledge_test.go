package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

type knowledgeSearcherFunc func(context.Context, knowledge.SearchRequest) (knowledge.SearchResponse, error)

func (f knowledgeSearcherFunc) Search(ctx context.Context, request knowledge.SearchRequest) (knowledge.SearchResponse, error) {
	return f(ctx, request)
}

func TestInternalKnowledgeEndpointAuthenticationAndValidation(t *testing.T) {
	unitID, chunkID, documentID := uuid.New(), uuid.New(), uuid.New()
	searcher := knowledgeSearcherFunc(func(_ context.Context, request knowledge.SearchRequest) (knowledge.SearchResponse, error) {
		if request.RequestID != "request-1" || request.Query != "ppdb" || request.Limit != 5 {
			return knowledge.SearchResponse{}, knowledge.ErrInvalidRequest
		}
		return knowledge.SearchResponse{Results: []knowledge.Result{{
			ChunkID: chunkID, DocumentID: documentID, Title: "PPDB", Content: "Persyaratan pendaftaran.",
			Score: 0.5, EducationUnitID: unitID,
		}}}, nil
	})
	router := NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		Knowledge: searcher, KnowledgeServiceToken: "service-secret",
	})
	validBody := `{"request_id":"request-1","query":"ppdb","limit":5}`

	request := httptest.NewRequest(http.MethodPost, "/internal/v1/knowledge/search", strings.NewReader(validBody))
	request.Header.Set("Authorization", "Bearer service-secret")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("valid search status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var response knowledge.SearchResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil || len(response.Results) != 1 || response.Results[0].ChunkID != chunkID {
		t.Fatalf("unexpected response: %+v err=%v", response, err)
	}

	request = httptest.NewRequest(http.MethodPost, "/internal/v1/knowledge/search", strings.NewReader(validBody))
	request.Header.Set("Authorization", "Bearer wrong")
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), `"code":"UNAUTHORIZED"`) {
		t.Fatalf("invalid token response = %d %s", recorder.Code, recorder.Body.String())
	}

	invalidBody := `{"request_id":"request-1","query":"ppdb","limit":5,"education_unit_id":"10000000-0000-0000-0000-000000000001"}`
	request = httptest.NewRequest(http.MethodPost, "/internal/v1/knowledge/search", strings.NewReader(invalidBody))
	request.Header.Set("Authorization", "Bearer service-secret")
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_REQUEST"`) {
		t.Fatalf("invalid schema response = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestInternalKnowledgeEndpointUnknownRunError(t *testing.T) {
	router := NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		Knowledge: knowledgeSearcherFunc(func(context.Context, knowledge.SearchRequest) (knowledge.SearchResponse, error) {
			return knowledge.SearchResponse{}, knowledge.ErrRunNotFound
		}),
		KnowledgeServiceToken: "service-secret",
	})
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/knowledge/search", strings.NewReader(`{"request_id":"unknown-run","query":"ppdb","limit":5}`))
	request.Header.Set("Authorization", "Bearer service-secret")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown run status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error.Code != "RUN_NOT_FOUND" || envelope.Error.RequestID != "unknown-run" {
		t.Fatalf("unexpected error envelope: %+v", envelope)
	}
}
