package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

func (s *authorizationStore) ClaimRunning(context.Context, ClaimRunningParams) (RunLease, error) {
	return RunLease{}, errors.New("unexpected ClaimRunning")
}

func (s *authorizationStore) RenewLease(context.Context, uuid.UUID, int64, string, time.Time) error {
	return errors.New("unexpected RenewLease")
}

func (s *authorizationStore) ReleaseExecutionLease(context.Context, uuid.UUID, int64, string) error {
	return errors.New("unexpected ReleaseExecutionLease")
}

func (s *authorizationStore) RecordRuntimeReference(context.Context, uuid.UUID, int64, string, string, string) error {
	return errors.New("unexpected RecordRuntimeReference")
}

func (s *authorizationStore) AppendRunEvent(context.Context, AppendRunEventParams) error {
	return errors.New("unexpected AppendRunEvent")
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
	events    []AppendRunEventParams
	released  int
}

func (s *executionStore) ClaimRunning(_ context.Context, params ClaimRunningParams) (RunLease, error) {
	return RunLease{
		RunID: params.RunID, OwnerID: params.OwnerID, Generation: 2,
		ExpiresAt: params.LeaseExpiresAt, Deadline: params.Deadline,
	}, nil
}

func (s *executionStore) RenewLease(context.Context, uuid.UUID, int64, string, time.Time) error {
	return nil
}

func (s *executionStore) ReleaseExecutionLease(context.Context, uuid.UUID, int64, string) error {
	s.released++
	return nil
}

func (s *executionStore) RecordRuntimeReference(context.Context, uuid.UUID, int64, string, string, string) error {
	return nil
}

func (s *executionStore) AppendRunEvent(_ context.Context, params AppendRunEventParams) error {
	s.events = append(s.events, params)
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
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "message.delta", Status: "streaming", ContentDelta: "answer", Structured: json.RawMessage(`{"secret":"hidden reasoning"}`)},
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
	if len(store.events) != 2 || store.events[0].Sequence != 1 || store.events[1].Sequence != 2 {
		t.Fatalf("execution events were not durably sequenced: %+v", store.events)
	}
	if strings.Contains(string(store.events[0].Payload), "hidden reasoning") || strings.Contains(string(store.events[0].Payload), "secret") {
		t.Fatalf("durable event retained raw structured payload: %s", store.events[0].Payload)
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

func TestRunMapsRuntimeTimedOutTerminalEvent(t *testing.T) {
	store := &executionStore{}
	service := NewService(store, scriptedRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "message.delta", Status: "streaming", ContentDelta: "partial"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "run.failed", Status: "timed_out", ErrorCode: "TIMEOUT"},
	}}, time.Second)
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	if err := service.Run(context.Background(), pending, func(agent_gateway.FrontendEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if store.failed == nil || store.failed.Status != ExecutionTimedOut || store.failed.ErrorCode != "TIMEOUT" {
		t.Fatalf("runtime timeout mapped incorrectly: %+v", store.failed)
	}
}

type shutdownRuntime struct {
	started chan struct{}
}

func (r *shutdownRuntime) Stream(ctx context.Context, _ agent_gateway.ExecutionRequest, _ func(agent_gateway.Event) error) error {
	close(r.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestRunCancelsAndPersistsDuringShutdown(t *testing.T) {
	store := &executionStore{}
	runtime := &shutdownRuntime{started: make(chan struct{})}
	service := NewService(store, runtime, time.Minute)
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	done := make(chan error, 1)
	go func() {
		done <- service.Run(context.Background(), pending, func(agent_gateway.FrontendEvent) error { return nil })
	}()
	select {
	case <-runtime.started:
	case <-time.After(time.Second):
		t.Fatal("runtime did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("run did not finish after shutdown")
	}
	if store.failed == nil || store.failed.Status != ExecutionCancelled || store.failed.ErrorCode != "GO_API_SHUTDOWN" {
		t.Fatalf("shutdown was not persisted: %+v", store.failed)
	}
}

func TestDetachedRunReleasesLeaseInsteadOfTerminalizingOnDisconnect(t *testing.T) {
	store := &executionStore{}
	service := NewServiceWithOptions(store, scriptedRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "run.started", Status: "running"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "message.delta", Status: "streaming", ContentDelta: "partial"},
	}}, ServiceOptions{RuntimeTimeout: time.Minute, DetachedExecution: true})
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	disconnect := errors.New("browser disconnected")
	err := service.Run(context.Background(), pending, func(event agent_gateway.FrontendEvent) error {
		if event.Type == "text-delta" {
			return disconnect
		}
		return nil
	})
	if !errors.Is(err, disconnect) {
		t.Fatalf("expected disconnect, got %v", err)
	}
	if store.failed != nil || store.released != 1 {
		t.Fatalf("detached execution should remain recoverable: failed=%+v releases=%d", store.failed, store.released)
	}
}

func TestDetachedRunContinuesToPersistAfterFrontendDisconnect(t *testing.T) {
	store := &executionStore{}
	service := NewServiceWithOptions(store, scriptedRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "run.started", Status: "running"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "message.delta", Status: "streaming", ContentDelta: "answer after disconnect"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-run", EventType: "run.completed", Status: "completed"},
	}}, ServiceOptions{RuntimeTimeout: time.Minute, DetachedExecution: true})
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	disconnect := errors.New("browser disconnected")
	err := service.Run(context.Background(), pending, func(event agent_gateway.FrontendEvent) error {
		if event.Type == "text-delta" {
			return disconnect
		}
		return nil
	})
	if !errors.Is(err, disconnect) {
		t.Fatalf("expected the frontend transport error, got %v", err)
	}
	if store.completed == nil || store.completed.Content != "answer after disconnect" || store.released != 0 {
		t.Fatalf("detached execution did not continue to durable completion: completed=%+v releases=%d", store.completed, store.released)
	}
}

func TestDetachedRunReleasesLeaseDuringShutdown(t *testing.T) {
	store := &executionStore{}
	runtime := &shutdownRuntime{started: make(chan struct{})}
	service := NewServiceWithOptions(store, runtime, ServiceOptions{RuntimeTimeout: time.Minute, DetachedExecution: true})
	pending := PendingExecution{RunID: uuid.New(), RequestID: uuid.NewString(), TraceID: "trace", ConversationID: uuid.New(), InputMessageID: uuid.New(), UserMessage: "question"}
	done := make(chan error, 1)
	go func() {
		done <- service.Run(context.Background(), pending, func(agent_gateway.FrontendEvent) error { return nil })
	}()
	select {
	case <-runtime.started:
	case <-time.After(time.Second):
		t.Fatal("runtime did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("detached run did not release after shutdown")
	}
	if store.failed != nil || store.released != 1 {
		t.Fatalf("detached shutdown should remain recoverable: failed=%+v releases=%d", store.failed, store.released)
	}
}

type invalidClaimStore struct {
	executionStore
	markCalls int
}

func (s *invalidClaimStore) ClaimRunning(context.Context, ClaimRunningParams) (RunLease, error) {
	s.markCalls++
	return RunLease{}, ErrInvalidTransition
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
