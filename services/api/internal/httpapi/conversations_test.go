package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

func (s *streamStore) StartExecution(_ context.Context, params conversationapp.StartExecutionParams) (conversationapp.PendingExecution, error) {
	s.pending = conversationapp.PendingExecution{
		RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: params.TraceID,
		ConversationID: params.ConversationID, EducationUnitID: s.conversation.EducationUnitID,
		InputMessageID: uuid.New(), UserMessage: params.Content,
	}
	return s.pending, nil
}

func (s *streamStore) MarkRunning(context.Context, uuid.UUID) error { return nil }

func (s *streamStore) RecordRuntimeReference(context.Context, uuid.UUID, string, string) error {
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
