package conversations

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
)

type authorizationStore struct {
	conversation Conversation
	execution    Execution
	startCalled  bool
}

func (s *authorizationStore) CreateConversation(context.Context, uuid.UUID, uuid.UUID, string) (Conversation, error) {
	return Conversation{}, errors.New("unexpected CreateConversation")
}

func (s *authorizationStore) GetConversation(_ context.Context, conversationID, ownerUserID uuid.UUID) (Conversation, error) {
	if conversationID != s.conversation.ID || ownerUserID != s.conversation.OwnerUserID {
		return Conversation{}, ErrNotFound
	}
	return s.conversation, nil
}

func (s *authorizationStore) ListConversations(context.Context, uuid.UUID, bool, []uuid.UUID, *uuid.UUID, int, int) ([]Conversation, int64, error) {
	return nil, 0, errors.New("unexpected ListConversations")
}

func (s *authorizationStore) ListMessages(context.Context, uuid.UUID, int, int) ([]Message, int64, error) {
	return nil, 0, errors.New("unexpected ListMessages")
}

func (s *authorizationStore) StartExecution(context.Context, StartExecutionParams) (Submission, error) {
	s.startCalled = true
	return Submission{}, errors.New("unexpected StartExecution")
}

func (s *authorizationStore) MarkRunning(context.Context, uuid.UUID) error {
	return errors.New("unexpected MarkRunning")
}

func (s *authorizationStore) RecordRuntimeReference(context.Context, uuid.UUID, string, string) error {
	return errors.New("unexpected RecordRuntimeReference")
}

func (s *authorizationStore) CompleteExecution(context.Context, CompleteExecutionParams) (Message, error) {
	return Message{}, errors.New("unexpected CompleteExecution")
}

func (s *authorizationStore) FailExecution(context.Context, FailExecutionParams) error {
	return errors.New("unexpected FailExecution")
}

func (s *authorizationStore) GetExecution(_ context.Context, runID, ownerUserID uuid.UUID) (Execution, error) {
	if runID != s.execution.ID || s.conversation.OwnerUserID != ownerUserID {
		return Execution{}, ErrNotFound
	}
	return s.execution, nil
}

type noopRuntime struct{}

func (noopRuntime) Stream(context.Context, agent_gateway.ExecutionRequest, func(agent_gateway.Event) error) error {
	return errors.New("unexpected Stream")
}

func TestConversationAccessRequiresOwnerAndScope(t *testing.T) {
	unitA, unitB := uuid.New(), uuid.New()
	ownerID := uuid.New()
	store := &authorizationStore{
		conversation: Conversation{ID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitB},
		execution:    Execution{ID: uuid.New(), ConversationID: uuid.New(), EducationUnitID: unitB},
	}
	service := NewService(store, noopRuntime{}, 0)
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}},
		Permissions: []string{PermissionRead, PermissionReply},
	}}}

	if _, err := service.Get(context.Background(), principal, store.conversation.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-scope owner access should be forbidden, got %v", err)
	}
	if _, err := service.Submit(context.Background(), principal, SubmitMessageParams{
		ConversationID: store.conversation.ID, Content: "hello", IdempotencyKey: "idempotency-1", TraceID: "trace",
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-scope reply should be forbidden, got %v", err)
	}
	if store.startCalled {
		t.Fatal("unauthorized request must not persist an execution")
	}
	if _, err := service.GetExecution(context.Background(), principal, store.execution.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-scope execution access should be forbidden, got %v", err)
	}

	principal.UserID = uuid.New()
	if _, err := service.Get(context.Background(), principal, store.conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user's conversation should be hidden, got %v", err)
	}
}

func TestConversationListRejectsUnauthorizedUnitFilter(t *testing.T) {
	unitA, unitB := uuid.New(), uuid.New()
	service := NewService(&authorizationStore{}, noopRuntime{}, 0)
	principal := access.Principal{UserID: uuid.New(), Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}},
		Permissions: []string{PermissionRead},
	}}}

	if _, _, err := service.List(context.Background(), principal, &unitB, 20, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-scope list should be forbidden, got %v", err)
	}
}

type executionStore struct {
	authorizationStore
	completed *CompleteExecutionParams
	failed    *FailExecutionParams
}

func (s *executionStore) MarkRunning(context.Context, uuid.UUID) error { return nil }

func (s *executionStore) RecordRuntimeReference(context.Context, uuid.UUID, string, string) error {
	return nil
}

func (s *executionStore) CompleteExecution(_ context.Context, params CompleteExecutionParams) (Message, error) {
	s.completed = &params
	return Message{}, nil
}

func (s *executionStore) FailExecution(_ context.Context, params FailExecutionParams) error {
	s.failed = &params
	return nil
}

type scriptedRuntime struct {
	events []agent_gateway.Event
}

func (r scriptedRuntime) Stream(_ context.Context, _ agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
	for _, event := range r.events {
		if err := receive(event); err != nil {
			return err
		}
	}
	return nil
}

func TestRunPersistsBeforeFinishEvent(t *testing.T) {
	store := &executionStore{}
	service := NewService(store, scriptedRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "message.delta", Status: "streaming", ContentDelta: "answer"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "run.completed", Status: "completed"},
	}}, time.Second)
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	var persistedBeforeFinish bool

	err := service.Run(context.Background(), pending, func(event agent_gateway.FrontendEvent) error {
		if event.Type == "finish" {
			persistedBeforeFinish = store.completed != nil
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected run error: %v", err)
	}
	if !persistedBeforeFinish || store.completed == nil || store.completed.Content != "answer" {
		t.Fatalf("response must be durable before finish: completed=%+v finish=%v", store.completed, persistedBeforeFinish)
	}
}

func TestRunMarksClientDisconnectCancelled(t *testing.T) {
	store := &executionStore{}
	service := NewService(store, scriptedRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "run.started", Status: "running"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "message.delta", Status: "streaming", ContentDelta: "partial"},
	}}, time.Second)
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	emitErr := errors.New("client disconnected")
	err := service.Run(context.Background(), pending, func(event agent_gateway.FrontendEvent) error {
		if event.Type == "text-delta" {
			return emitErr
		}
		return nil
	})
	if !errors.Is(err, emitErr) {
		t.Fatalf("expected emit error, got %v", err)
	}
	if store.failed == nil || store.failed.Status != ExecutionCancelled || store.failed.ErrorCode != "CLIENT_DISCONNECTED" || store.failed.PartialContent != "partial" {
		t.Fatalf("unexpected failure persistence: %+v", store.failed)
	}
}

type timeoutRuntime struct{}

func (timeoutRuntime) Stream(ctx context.Context, _ agent_gateway.ExecutionRequest, _ func(agent_gateway.Event) error) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunMarksTimedOut(t *testing.T) {
	store := &executionStore{}
	service := NewService(store, timeoutRuntime{}, 10*time.Millisecond)
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	var receivedError bool
	_ = service.Run(context.Background(), pending, func(event agent_gateway.FrontendEvent) error {
		receivedError = receivedError || event.Type == "error"
		return nil
	})
	if store.failed == nil || store.failed.Status != ExecutionTimedOut || store.failed.ErrorCode != "TIMEOUT" {
		t.Fatalf("unexpected timeout persistence: %+v", store.failed)
	}
	if !receivedError {
		t.Fatal("timeout should emit a user-safe terminal error")
	}
}

type invalidClaimStore struct {
	executionStore
	markCalls int
}

func (s *invalidClaimStore) MarkRunning(context.Context, uuid.UUID) error {
	s.markCalls++
	return ErrInvalidTransition
}

type countingServiceRuntime struct {
	calls int
}

func (r *countingServiceRuntime) Stream(context.Context, agent_gateway.ExecutionRequest, func(agent_gateway.Event) error) error {
	r.calls++
	return nil
}

func TestRunDoesNotInvokeRuntimeWhenExecutionClaimFails(t *testing.T) {
	store := &invalidClaimStore{}
	runtime := &countingServiceRuntime{}
	service := NewService(store, runtime, time.Second)
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	err := service.Run(context.Background(), pending, func(agent_gateway.FrontendEvent) error { return nil })
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected execution claim failure, got %v", err)
	}
	if store.markCalls != 1 || runtime.calls != 0 {
		t.Fatalf("claim failure mutated execution or invoked runtime: claims=%d calls=%d", store.markCalls, runtime.calls)
	}
	if store.completed != nil || store.failed != nil {
		t.Fatalf("claim failure changed persisted terminal state: completed=%+v failed=%+v", store.completed, store.failed)
	}
}
