package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	conversationapp "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
)

type staticAuthenticator struct {
	principal access.Principal
}

func (a staticAuthenticator) Authenticate(context.Context, string) (access.Principal, error) {
	return a.principal, nil
}

type streamStore struct {
	conversation conversationapp.Conversation
	pending      conversationapp.PendingExecution
	completed    *conversationapp.CompleteExecutionParams
	submission   conversationapp.Submission
	startErr     error
}

func (s *streamStore) CreateConversation(context.Context, uuid.UUID, uuid.UUID, string) (conversationapp.Conversation, error) {
	return s.conversation, nil
}

func (s *streamStore) GetConversation(_ context.Context, conversationID, ownerUserID uuid.UUID) (conversationapp.Conversation, error) {
	if conversationID != s.conversation.ID || ownerUserID != s.conversation.OwnerUserID {
		return conversationapp.Conversation{}, conversationapp.ErrNotFound
	}
	return s.conversation, nil
}

func (s *streamStore) ListConversations(context.Context, uuid.UUID, bool, []uuid.UUID, *uuid.UUID, int, int) ([]conversationapp.Conversation, int64, error) {
	return []conversationapp.Conversation{s.conversation}, 1, nil
}

func (s *streamStore) ListMessages(context.Context, uuid.UUID, int, int) ([]conversationapp.Message, int64, error) {
	return []conversationapp.Message{}, 0, nil
}

func (s *streamStore) StartExecution(_ context.Context, params conversationapp.StartExecutionParams) (conversationapp.Submission, error) {
	if s.startErr != nil {
		return conversationapp.Submission{}, s.startErr
	}
	if s.submission.Pending != nil || s.submission.Existing != nil {
		return s.submission, nil
	}
	s.pending = conversationapp.PendingExecution{
		RunID: uuid.New(), RequestID: uuid.NewString(), IdempotencyKey: params.IdempotencyKey, TraceID: params.TraceID,
		ConversationID: params.ConversationID, EducationUnitID: s.conversation.EducationUnitID,
		InputMessageID: uuid.New(), UserMessage: params.Content,
	}
	return conversationapp.Submission{Pending: &s.pending}, nil
}

func (s *streamStore) ClaimRunning(_ context.Context, params conversationapp.ClaimRunningParams) (conversationapp.RunLease, error) {
	return conversationapp.RunLease{
		RunID: params.RunID, OwnerID: params.OwnerID, Generation: 2,
		ExpiresAt: params.LeaseExpiresAt, Deadline: params.Deadline,
	}, nil
}

func (s *streamStore) RenewLease(context.Context, uuid.UUID, int64, string, time.Time) error {
	return nil
}

func (s *streamStore) ReleaseExecutionLease(context.Context, uuid.UUID, int64, string) error {
	return nil
}

func (s *streamStore) RecordRuntimeReference(context.Context, uuid.UUID, int64, string, string, string) error {
	return nil
}

func (s *streamStore) AppendRunEvent(context.Context, conversationapp.AppendRunEventParams) error {
	return nil
}

func (s *streamStore) CompleteExecution(_ context.Context, params conversationapp.CompleteExecutionParams) (conversationapp.Message, error) {
	s.completed = &params
	return conversationapp.Message{ID: uuid.New(), ConversationID: params.ConversationID, Direction: "outbound", SenderType: "agent", Content: params.Content, Status: "completed"}, nil
}

func (s *streamStore) FailExecution(context.Context, conversationapp.FailExecutionParams) error {
	return nil
}

func (s *streamStore) GetExecution(context.Context, uuid.UUID, uuid.UUID) (conversationapp.Execution, error) {
	return conversationapp.Execution{}, conversationapp.ErrNotFound
}

type completedRuntime struct{}

func (completedRuntime) Stream(ctx context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
	now := time.Now().UTC()
	events := []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "adk-run-1", SessionID: "session-1", EventType: "run.started", Status: "running", Timestamp: now},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "adk-run-1", EventType: "message.delta", Status: "streaming", ContentDelta: "Halo, ada yang bisa dibantu?", Timestamp: now},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "adk-run-1", EventType: "message.completed", Status: "completed", Evidence: []agent_gateway.Evidence{{SourceID: "source-1", DocumentTitle: "Admissions"}}, Timestamp: now},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "adk-run-1", EventType: "run.completed", Status: "completed", Timestamp: now},
	}
	for _, event := range events {
		if err := receive(event); err != nil {
			return err
		}
	}
	return nil
}

func TestConversationMessageStreamsAndPersists(t *testing.T) {
	ownerID, unitA := uuid.New(), uuid.New()
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}},
		Permissions: []string{conversationapp.PermissionRead, conversationapp.PermissionReply},
	}}}
	store := &streamStore{conversation: conversationapp.Conversation{
		ID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitA, Status: "active",
	}}
	service := conversationapp.NewService(store, completedRuntime{}, time.Second)
	router := NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		Authenticator: staticAuthenticator{principal: principal}, Conversations: service,
	})

	request := httptest.NewRequest(http.MethodPost, "/api/v1/conversations/"+store.conversation.ID.String()+"/messages", strings.NewReader(`{"message":"Halo"}`))
	request.Header.Set("Authorization", "Bearer test")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "message-test-1")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("stream status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("X-Vercel-AI-UI-Message-Stream") != "v1" || recorder.Header().Get("X-Run-ID") == "" {
		t.Fatalf("missing stream headers: %v", recorder.Header())
	}
	body := recorder.Body.String()
	for _, expected := range []string{`"type":"start"`, `"type":"text-delta"`, `"delta":"Halo, ada yang bisa dibantu?"`, `"type":"finish"`} {
		if !strings.Contains(body, expected) {
			t.Fatalf("stream missing %s: %s", expected, body)
		}
	}
	if store.completed == nil || store.completed.Content != "Halo, ada yang bisa dibantu?" {
		t.Fatalf("assistant response was not persisted: %+v", store.completed)
	}
	if !strings.Contains(string(store.completed.Metadata), "source-1") {
		t.Fatalf("evidence was not persisted with the assistant message: %s", store.completed.Metadata)
	}
}

type countingTestRuntime struct {
	calls *atomic.Int32
}

func (r countingTestRuntime) Stream(context.Context, agent_gateway.ExecutionRequest, func(agent_gateway.Event) error) error {
	r.calls.Add(1)
	return errors.New("unexpected runtime invocation")
}

func conversationMessageTestRouter(store *streamStore, principal access.Principal, runtime conversationapp.Runtime) http.Handler {
	service := conversationapp.NewService(store, runtime, time.Second)
	return NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		Authenticator: staticAuthenticator{principal: principal}, Conversations: service,
	})
}

func conversationMessageTestRequest(conversationID uuid.UUID) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/conversations/"+conversationID.String()+"/messages", strings.NewReader(`{"message":"Halo"}`))
	request.Header.Set("Authorization", "Bearer test")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "message-idempotency-1")
	return request
}

func TestConversationMessageIdempotencyValidationAndConflicts(t *testing.T) {
	ownerID, unitID := uuid.New(), uuid.New()
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{conversationapp.PermissionRead, conversationapp.PermissionReply},
	}}}

	t.Run("invalid key", func(t *testing.T) {
		store := &streamStore{conversation: conversationapp.Conversation{ID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitID, Status: "active"}}
		var calls atomic.Int32
		router := conversationMessageTestRouter(store, principal, countingTestRuntime{calls: &calls})
		for name, key := range map[string]string{
			"missing": "", "too long": strings.Repeat("a", 129), "invalid character": "contains space",
		} {
			t.Run(name, func(t *testing.T) {
				request := conversationMessageTestRequest(store.conversation.ID)
				if key == "" {
					request.Header.Del("Idempotency-Key")
				} else {
					request.Header.Set("Idempotency-Key", key)
				}
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, request)
				if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"INVALID_IDEMPOTENCY_KEY"`) {
					t.Fatalf("invalid key response = %d %s", recorder.Code, recorder.Body.String())
				}
			})
		}
		if calls.Load() != 0 {
			t.Fatal("invalid key invoked runtime")
		}
	})

	t.Run("payload mismatch", func(t *testing.T) {
		store := &streamStore{
			conversation: conversationapp.Conversation{ID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitID, Status: "active"},
			startErr:     conversationapp.ErrIdempotencyKeyReused,
		}
		var calls atomic.Int32
		router := conversationMessageTestRouter(store, principal, countingTestRuntime{calls: &calls})
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, conversationMessageTestRequest(store.conversation.ID))
		if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), `"code":"IDEMPOTENCY_KEY_REUSED"`) {
			t.Fatalf("mismatch response = %d %s", recorder.Code, recorder.Body.String())
		}
		if calls.Load() != 0 {
			t.Fatal("payload mismatch invoked runtime")
		}
	})

	for _, status := range []conversationapp.ExecutionStatus{
		conversationapp.ExecutionQueued,
		conversationapp.ExecutionRunning,
	} {
		t.Run("same key "+string(status), func(t *testing.T) {
			runID := uuid.New()
			store := &streamStore{
				conversation: conversationapp.Conversation{ID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitID, Status: "active"},
				submission: conversationapp.Submission{Existing: &conversationapp.ExistingExecution{Execution: conversationapp.Execution{
					ID: runID, EducationUnitID: unitID, Status: string(status),
				}}},
			}
			store.submission.Existing.Execution.ConversationID = store.conversation.ID
			var calls atomic.Int32
			router := conversationMessageTestRouter(store, principal, countingTestRuntime{calls: &calls})
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, conversationMessageTestRequest(store.conversation.ID))
			assertActiveExecutionResponse(t, recorder, runID, store.conversation.ID, string(status))
			if calls.Load() != 0 {
				t.Fatalf("same-key active duplicate invoked runtime %d times", calls.Load())
			}
		})
	}

	t.Run("different key while active", func(t *testing.T) {
		runID, conversationID := uuid.New(), uuid.New()
		store := &streamStore{
			conversation: conversationapp.Conversation{ID: conversationID, OwnerUserID: ownerID, EducationUnitID: unitID, Status: "active"},
			startErr: &conversationapp.ActiveExecutionError{Execution: conversationapp.Execution{
				ID: runID, ConversationID: conversationID, EducationUnitID: unitID, Status: string(conversationapp.ExecutionRunning),
			}},
		}
		var calls atomic.Int32
		router := conversationMessageTestRouter(store, principal, countingTestRuntime{calls: &calls})
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, conversationMessageTestRequest(conversationID))
		assertActiveExecutionResponse(t, recorder, runID, conversationID, "running")
		if calls.Load() != 0 {
			t.Fatalf("different-key active conflict invoked runtime %d times", calls.Load())
		}
	})
}

func assertActiveExecutionResponse(t *testing.T, recorder *httptest.ResponseRecorder, runID, conversationID uuid.UUID, status string) {
	t.Helper()
	if recorder.Code != http.StatusConflict {
		t.Fatalf("active execution status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("X-Run-ID"); got != runID.String() {
		t.Fatalf("X-Run-ID = %q, want %q", got, runID)
	}
	if got := recorder.Header().Get("X-Run-Status"); got != status {
		t.Fatalf("X-Run-Status = %q, want %q", got, status)
	}
	if got := recorder.Header().Get("X-Idempotency-Replay"); got != "true" {
		t.Fatalf("X-Idempotency-Replay = %q, want true", got)
	}
	if got := recorder.Header().Get("X-Conversation-ID"); got != conversationID.String() {
		t.Fatalf("X-Conversation-ID = %q, want %q", got, conversationID)
	}
	var response struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
			Details   struct {
				RunID          string `json:"run_id"`
				ConversationID string `json:"conversation_id"`
				Status         string `json:"status"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Error.Code != "ACTIVE_EXECUTION" || response.Error.RequestID == "" {
		t.Fatalf("unexpected active execution response: %+v", response)
	}
	if response.Error.Details.RunID != runID.String() || response.Error.Details.ConversationID != conversationID.String() || response.Error.Details.Status != status {
		t.Fatalf("unexpected active execution details: %+v", response.Error.Details)
	}
}

func TestConversationMessageTerminalReplay(t *testing.T) {
	ownerID, unitID := uuid.New(), uuid.New()
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{conversationapp.PermissionRead, conversationapp.PermissionReply},
	}}}

	t.Run("completed", func(t *testing.T) {
		runID, conversationID := uuid.New(), uuid.New()
		store := &streamStore{
			conversation: conversationapp.Conversation{ID: conversationID, OwnerUserID: ownerID, EducationUnitID: unitID, Status: "active"},
			submission: conversationapp.Submission{Existing: &conversationapp.ExistingExecution{
				Execution: conversationapp.Execution{ID: runID, ConversationID: conversationID, EducationUnitID: unitID, Status: string(conversationapp.ExecutionCompleted)},
				AssistantMessage: &conversationapp.Message{
					ID: uuid.New(), ConversationID: conversationID, Direction: "outbound", SenderType: "agent", Content: "Persisted answer", Status: "completed",
					Metadata: json.RawMessage(`{"evidence":[{"source_id":"source-1","document_title":"Source"}]}`),
				},
			}},
		}
		var calls atomic.Int32
		router := conversationMessageTestRouter(store, principal, countingTestRuntime{calls: &calls})
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, conversationMessageTestRequest(conversationID))
		body := recorder.Body.String()
		if recorder.Code != http.StatusOK || recorder.Header().Get("X-Run-ID") != runID.String() || recorder.Header().Get("X-Idempotency-Replay") != "true" {
			t.Fatalf("completed replay response = %d headers=%v body=%s", recorder.Code, recorder.Header(), body)
		}
		for _, expected := range []string{`"type":"start"`, `"delta":"Persisted answer"`, `"source_id":"source-1"`, `"type":"finish"`} {
			if !strings.Contains(body, expected) {
				t.Fatalf("completed replay missing %s: %s", expected, body)
			}
		}
		if calls.Load() != 0 {
			t.Fatal("completed replay invoked runtime")
		}
	})

	t.Run("failed", func(t *testing.T) {
		runID, conversationID := uuid.New(), uuid.New()
		errorCode := "PROVIDER_ERROR"
		store := &streamStore{
			conversation: conversationapp.Conversation{ID: conversationID, OwnerUserID: ownerID, EducationUnitID: unitID, Status: "active"},
			submission: conversationapp.Submission{Existing: &conversationapp.ExistingExecution{Execution: conversationapp.Execution{
				ID: runID, ConversationID: conversationID, EducationUnitID: unitID, Status: string(conversationapp.ExecutionFailed), ErrorCode: &errorCode,
			}}},
		}
		var calls atomic.Int32
		router := conversationMessageTestRouter(store, principal, countingTestRuntime{calls: &calls})
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, conversationMessageTestRequest(conversationID))
		body := recorder.Body.String()
		if recorder.Code != http.StatusOK || recorder.Header().Get("X-Run-Error-Code") != errorCode || !strings.Contains(body, `"type":"error"`) || strings.Contains(body, `"type":"finish"`) {
			t.Fatalf("failed replay response = %d headers=%v body=%s", recorder.Code, recorder.Header(), body)
		}
		if calls.Load() != 0 {
			t.Fatal("failed replay invoked runtime")
		}
	})
}

func TestConversationCrossScopeAndUnauthenticatedAccess(t *testing.T) {
	ownerID, unitA, unitB := uuid.New(), uuid.New(), uuid.New()
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}},
		Permissions: []string{conversationapp.PermissionRead},
	}}}
	store := &streamStore{conversation: conversationapp.Conversation{
		ID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitB, Status: "active",
	}}
	router := NewRouter(Dependencies{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test",
		Authenticator: staticAuthenticator{principal: principal},
		Conversations: conversationapp.NewService(store, completedRuntime{}, time.Second),
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/conversations/"+store.conversation.ID.String(), nil)
	request.Header.Set("Authorization", "Bearer test")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("cross-scope status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/v1/conversations/"+store.conversation.ID.String(), nil)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", recorder.Code)
	}
}
