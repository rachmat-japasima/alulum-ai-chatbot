package recovery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
)

type fakeRecoveryStore struct {
	runs          []conversations.RecoveryRun
	claimErr      error
	completed     *conversations.CompleteExecutionParams
	failed        *conversations.FailExecutionParams
	scheduled     *conversations.RecoveryActionParams
	manual        *conversations.RecoveryActionParams
	recorded      []conversations.RecoveryActionParams
	claimCalls    int
	scheduleCalls int
}

func (s *fakeRecoveryStore) ClaimExpiredRuns(context.Context, conversations.ClaimExpiredParams) ([]conversations.RecoveryRun, error) {
	s.claimCalls++
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	runs := s.runs
	s.runs = nil
	return runs, nil
}

func (s *fakeRecoveryStore) ScheduleRecoveryRetry(_ context.Context, _ uuid.UUID, _ int64, _ string, _ time.Time, action conversations.RecoveryActionParams) error {
	s.scheduled = &action
	s.scheduleCalls++
	return nil
}

func (s *fakeRecoveryStore) MarkRecoveryManual(_ context.Context, action conversations.RecoveryActionParams) error {
	s.manual = &action
	return nil
}

func (s *fakeRecoveryStore) RecordRecoveryAction(_ context.Context, action conversations.RecoveryActionParams) error {
	s.recorded = append(s.recorded, action)
	return nil
}

func (s *fakeRecoveryStore) CompleteExecution(_ context.Context, params conversations.CompleteExecutionParams) (conversations.Message, error) {
	s.completed = &params
	return conversations.Message{ID: uuid.New(), ConversationID: params.ConversationID, Content: params.Content}, nil
}

func (s *fakeRecoveryStore) FailExecution(_ context.Context, params conversations.FailExecutionParams) error {
	s.failed = &params
	return nil
}

type fakeControl struct {
	status      agent_gateway.ControlSnapshot
	statusErr   error
	cancel      agent_gateway.ControlSnapshot
	cancelErr   error
	statusCalls int
	cancelCalls int
}

func (c *fakeControl) Status(context.Context, string) (agent_gateway.ControlSnapshot, error) {
	c.statusCalls++
	return c.status, c.statusErr
}

func (c *fakeControl) Cancel(context.Context, string) (agent_gateway.ControlSnapshot, error) {
	c.cancelCalls++
	return c.cancel, c.cancelErr
}

func recoveryRun() conversations.RecoveryRun {
	deadline := time.Now().UTC().Add(-time.Minute)
	return conversations.RecoveryRun{
		ID: uuid.New(), ConversationID: uuid.New(), InputMessageID: uuid.New(), RequestID: uuid.NewString(),
		Status: conversations.ExecutionRunning, FencingGeneration: 2, LeaseOwner: "worker", RuntimeDeadlineAt: &deadline,
	}
}

func controlSnapshot(status agent_gateway.ControlStatus, result *agent_gateway.ControlResult) agent_gateway.ControlSnapshot {
	return agent_gateway.ControlSnapshot{
		ControlVersion: agent_gateway.ControlVersion, RequestID: "request", RunID: "runtime", SessionID: "session",
		Status: status, UpdatedAt: time.Now().UTC(), TerminalResult: result,
	}
}

func testWorker(t *testing.T, store Store, control RuntimeControl) *Worker {
	t.Helper()
	worker, err := New(store, control, Config{
		WorkerID: "worker", Interval: time.Second, LeaseDuration: time.Minute,
		RuntimeGrace: time.Second, RequestTimeout: time.Second, BatchSize: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestWorkerImportsCompletedResult(t *testing.T) {
	run := recoveryRun()
	result := &agent_gateway.ControlResult{Content: "completed answer", Evidence: []agent_gateway.Evidence{{SourceID: "source-1"}}}
	snapshot := controlSnapshot(agent_gateway.ControlCompleted, result)
	snapshot.RequestID = run.RequestID
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	control := &fakeControl{status: snapshot}
	if err := testWorker(t, store, control).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.completed == nil || store.completed.Content != "completed answer" || store.completed.FencingGeneration != run.FencingGeneration {
		t.Fatalf("completed result was not imported: %+v", store.completed)
	}
	if store.completed.RecoveryAction == nil || store.completed.RecoveryAction.Action != "terminal_import" {
		t.Fatalf("terminal import was not audited in the write: %+v", store.completed.RecoveryAction)
	}
	if store.scheduleCalls != 1 || store.scheduled == nil || store.scheduled.Outcome != "LEASE_RENEWED" {
		t.Fatalf("recovery lease was not renewed before the control request: %+v", store.scheduled)
	}
}

func TestWorkerWaitsForActiveRuntimeWithoutCancellingBeforeDeadline(t *testing.T) {
	run := recoveryRun()
	deadline := time.Now().UTC().Add(time.Minute)
	run.RuntimeDeadlineAt = &deadline
	snapshot := controlSnapshot(agent_gateway.ControlRunning, nil)
	snapshot.RequestID = run.RequestID
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	control := &fakeControl{status: snapshot}
	if err := testWorker(t, store, control).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if control.cancelCalls != 0 || store.scheduled == nil || store.scheduled.Outcome != "RUNTIME_ACTIVE" {
		t.Fatalf("active runtime was not deferred safely: cancel=%d scheduled=%+v", control.cancelCalls, store.scheduled)
	}
}

func TestWorkerCreatesTombstoneDecisionAfterNotFound(t *testing.T) {
	run := recoveryRun()
	tombstone := &agent_gateway.ControlResult{ErrorCode: stringPointer("ABANDONED_BEFORE_START")}
	snapshot := controlSnapshot(agent_gateway.ControlCancelled, tombstone)
	snapshot.RequestID = run.RequestID
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	control := &fakeControl{
		statusErr: &agent_gateway.ControlError{StatusCode: 404, Code: "RUN_NOT_FOUND"},
		cancel:    snapshot,
	}
	if err := testWorker(t, store, control).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if control.cancelCalls != 1 || store.failed == nil || store.failed.Status != conversations.ExecutionFailed || store.failed.ErrorCode != "RUNTIME_NOT_STARTED" {
		t.Fatalf("not-found tombstone was not applied: cancel=%d failed=%+v", control.cancelCalls, store.failed)
	}
}

func TestWorkerMapsInterruptedAndUnavailableStates(t *testing.T) {
	t.Run("interrupted", func(t *testing.T) {
		run := recoveryRun()
		snapshot := controlSnapshot(agent_gateway.ControlInterrupted, &agent_gateway.ControlResult{Content: "partial"})
		snapshot.RequestID = run.RequestID
		store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
		if err := testWorker(t, store, &fakeControl{status: snapshot}).RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if store.failed == nil || store.failed.Status != conversations.ExecutionFailed || store.failed.ErrorCode != "RUNTIME_INTERRUPTED" || store.failed.PartialContent != "partial" {
			t.Fatalf("interrupted runtime mapped incorrectly: %+v", store.failed)
		}
	})

	t.Run("unavailable", func(t *testing.T) {
		run := recoveryRun()
		store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
		control := &fakeControl{statusErr: fmt.Errorf("%w: unavailable", agent_gateway.ErrRuntimeUnavailable)}
		if err := testWorker(t, store, control).RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if store.failed != nil || store.scheduled == nil || store.scheduled.Outcome != "RUNTIME_UNAVAILABLE" {
			t.Fatalf("unavailable runtime should defer without terminalizing: failed=%+v scheduled=%+v", store.failed, store.scheduled)
		}
	})
}

func TestWorkerPreservesDurablePartialWhenRuntimeResultIsEmpty(t *testing.T) {
	run := recoveryRun()
	run.PartialContent = "durable prefix"
	snapshot := controlSnapshot(agent_gateway.ControlInterrupted, &agent_gateway.ControlResult{})
	snapshot.RequestID = run.RequestID
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	if err := testWorker(t, store, &fakeControl{status: snapshot}).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.failed == nil || store.failed.PartialContent != "durable prefix" {
		t.Fatalf("durable prefix was discarded: %+v", store.failed)
	}
}

func TestWorkerRejectsContradictoryPartialContent(t *testing.T) {
	run := recoveryRun()
	run.PartialContent = "durable prefix"
	snapshot := controlSnapshot(agent_gateway.ControlInterrupted, &agent_gateway.ControlResult{Content: "different text"})
	snapshot.RequestID = run.RequestID
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	if err := testWorker(t, store, &fakeControl{status: snapshot}).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.failed != nil || store.manual == nil || store.manual.Outcome != "PARTIAL_CONTENT_CONFLICT" {
		t.Fatalf("contradictory content was not sent to manual review: failed=%+v manual=%+v", store.failed, store.manual)
	}
}

func TestWorkerDoesNotRepresentTruncatedCompletionAsComplete(t *testing.T) {
	run := recoveryRun()
	snapshot := controlSnapshot(agent_gateway.ControlCompleted, &agent_gateway.ControlResult{
		Content:   "bounded partial content",
		ErrorCode: stringPointer("OUTPUT_TRUNCATED"),
	})
	snapshot.RequestID = run.RequestID
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	if err := testWorker(t, store, &fakeControl{status: snapshot}).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.completed != nil {
		t.Fatalf("truncated output was persisted as completed: %+v", store.completed)
	}
	if store.failed == nil || store.failed.Status != conversations.ExecutionFailed || store.failed.ErrorCode != "OUTPUT_TRUNCATED" || store.failed.PartialContent != "bounded partial content" {
		t.Fatalf("truncated output was not preserved as a failed partial result: %+v", store.failed)
	}
}

func TestWorkerDoesNotCallRuntimeWithoutDurableClaim(t *testing.T) {
	store := &fakeRecoveryStore{claimErr: errors.New("postgres unavailable")}
	control := &fakeControl{}
	if err := testWorker(t, store, control).RunOnce(context.Background()); err == nil {
		t.Fatal("expected claim failure")
	}
	if control.statusCalls != 0 || control.cancelCalls != 0 {
		t.Fatalf("runtime was called without a durable claim: status=%d cancel=%d", control.statusCalls, control.cancelCalls)
	}
}

func TestWorkerRejectsInvalidRequestIDBeforeControlRequest(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer server.Close()
	client, err := agent_gateway.NewClient(server.URL, "token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	run := recoveryRun()
	run.RequestID = "req-non-uuid-e2"
	store := &fakeRecoveryStore{runs: []conversations.RecoveryRun{run}}
	worker := testWorker(t, store, client)
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatalf("recovery sent an invalid request ID: calls=%d", calls.Load())
	}
	if store.manual == nil || store.manual.Outcome != "INVALID_CONTROL_RESPONSE" {
		t.Fatalf("invalid recovery identity was not sent to manual review: %+v", store.manual)
	}
}

func stringPointer(value string) *string { return &value }
