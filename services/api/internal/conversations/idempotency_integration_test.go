package conversations

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

type idempotencyEnvironment struct {
	databaseURL  string
	client       *database.Client
	store        *PostgresStore
	principal    access.Principal
	conversation Conversation
}

func newIdempotencyEnvironment(t *testing.T) *idempotencyEnvironment {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client, err := database.Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	userID, unitID := uuid.New(), uuid.New()
	if err := client.DB.Exec("INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Idempotency User')", userID, userID.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(
		"INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Idempotency Unit', ?)",
		unitID, unitID.String()[:8], unitID.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	principal := access.Principal{UserID: userID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{PermissionCreate, PermissionRead, PermissionReply},
	}}}
	environment := &idempotencyEnvironment{
		databaseURL: databaseURL, client: client, store: NewPostgresStore(client.DB), principal: principal,
	}
	t.Cleanup(func() {
		if environment.client != nil {
			_ = environment.client.DB.Exec("DELETE FROM conversations WHERE owner_user_id = ?", userID).Error
			_ = environment.client.DB.Exec("DELETE FROM education_units WHERE id = ?", unitID).Error
			_ = environment.client.DB.Exec("DELETE FROM users WHERE id = ?", userID).Error
			_ = environment.client.Close()
		}
	})
	service := NewService(environment.store, noopRuntime{}, time.Second)
	conversation, err := service.Create(context.Background(), principal, unitID, "Idempotency conversation")
	if err != nil {
		t.Fatal(err)
	}
	environment.conversation = conversation
	return environment
}

func (e *idempotencyEnvironment) service(runtime Runtime) *Service {
	return NewService(NewPostgresStore(e.client.DB), runtime, time.Second)
}

func (e *idempotencyEnvironment) reopen(t *testing.T) {
	t.Helper()
	if err := e.client.Close(); err != nil {
		t.Fatal(err)
	}
	client, err := database.Open(context.Background(), e.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	e.client = client
	e.store = NewPostgresStore(client.DB)
}

func (e *idempotencyEnvironment) submit(t *testing.T, service *Service, key, content string, retryOf *uuid.UUID) Submission {
	t.Helper()
	submission, err := service.Submit(context.Background(), e.principal, SubmitMessageParams{
		ConversationID: e.conversation.ID, Content: content, IdempotencyKey: key, RetryOfRunID: retryOf, TraceID: "idempotency-trace",
	})
	if err != nil {
		t.Fatal(err)
	}
	return submission
}

func (e *idempotencyEnvironment) counts(t *testing.T) (runs, messages int64) {
	t.Helper()
	if err := e.client.DB.Raw("SELECT count(*) FROM agent_runs WHERE conversation_id = ?", e.conversation.ID).Scan(&runs).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.client.DB.Raw("SELECT count(*) FROM messages WHERE conversation_id = ?", e.conversation.ID).Scan(&messages).Error; err != nil {
		t.Fatal(err)
	}
	return runs, messages
}

type countingRuntime struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	events  []agent_gateway.Event
}

func (r *countingRuntime) Stream(ctx context.Context, _ agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
	r.calls.Add(1)
	if r.started != nil {
		close(r.started)
	}
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, event := range r.events {
		if err := receive(event); err != nil {
			return err
		}
	}
	return nil
}

func completedEvents(runID, content string) []agent_gateway.Event {
	return []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: runID, EventType: "run.started", Status: "running"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: runID, EventType: "message.delta", Status: "streaming", ContentDelta: content},
		{ContractVersion: agent_gateway.ContractVersion, RunID: runID, EventType: "message.completed", Status: "completed", Evidence: []agent_gateway.Evidence{{SourceID: "source-1", DocumentTitle: "Source", Reference: "document-1"}}},
		{ContractVersion: agent_gateway.ContractVersion, RunID: runID, EventType: "run.completed", Status: "completed"},
	}
}

func TestPostgresConcurrentIdempotencyKeys(t *testing.T) {
	t.Run("same key creates one execution", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		service := environment.service(&countingRuntime{})
		barrier := make(chan struct{})
		results := make(chan Submission, 2)
		errorsCh := make(chan error, 2)
		for range 2 {
			go func() {
				<-barrier
				submission, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
					ConversationID: environment.conversation.ID, Content: "same payload", IdempotencyKey: "concurrent-same-key", TraceID: "trace",
				})
				errorsCh <- err
				results <- submission
			}()
		}
		close(barrier)
		var created, replay int
		for range 2 {
			if err := <-errorsCh; err != nil {
				t.Fatal(err)
			}
			submission := <-results
			if submission.Pending != nil {
				created++
			}
			if submission.Existing != nil {
				replay++
			}
		}
		if created != 1 || replay != 1 {
			t.Fatalf("expected one create and one replay, got created=%d replay=%d", created, replay)
		}
		runs, messages := environment.counts(t)
		if runs != 1 || messages != 1 {
			t.Fatalf("expected one run and inbound message, got runs=%d messages=%d", runs, messages)
		}
	})

	t.Run("different keys preserve one active execution", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		service := environment.service(&countingRuntime{})
		barrier := make(chan struct{})
		errorsCh := make(chan error, 2)
		for _, key := range []string{"concurrent-key-a", "concurrent-key-b"} {
			go func(key string) {
				<-barrier
				_, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
					ConversationID: environment.conversation.ID, Content: key, IdempotencyKey: key, TraceID: "trace",
				})
				errorsCh <- err
			}(key)
		}
		close(barrier)
		var successes, activeConflicts int
		var activeRunID uuid.UUID
		var activeStatus string
		for range 2 {
			err := <-errorsCh
			var activeErr *ActiveExecutionError
			switch {
			case err == nil:
				successes++
			case errors.As(err, &activeErr):
				activeConflicts++
				activeRunID = activeErr.Execution.ID
				activeStatus = activeErr.Execution.Status
			default:
				t.Fatalf("unexpected concurrent submission error: %v", err)
			}
		}
		if successes != 1 || activeConflicts != 1 {
			t.Fatalf("expected one success and one active conflict, got success=%d conflict=%d", successes, activeConflicts)
		}
		runs, messages := environment.counts(t)
		if runs != 1 || messages != 1 {
			t.Fatalf("expected one run and inbound message, got runs=%d messages=%d", runs, messages)
		}
		var persisted struct {
			ID     uuid.UUID
			Status string
		}
		if err := environment.client.DB.Raw(
			"SELECT id, status FROM agent_runs WHERE conversation_id = ?",
			environment.conversation.ID,
		).Scan(&persisted).Error; err != nil {
			t.Fatal(err)
		}
		if activeRunID != persisted.ID || activeStatus != persisted.Status {
			t.Fatalf("active error returned run=%s status=%s, persisted run=%s status=%s", activeRunID, activeStatus, persisted.ID, persisted.Status)
		}
	})
}

func TestPostgresPayloadMismatchDoesNotMutateOriginal(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	service := environment.service(&countingRuntime{})
	original := environment.submit(t, service, "payload-mismatch-key", "original", nil)
	if original.Pending == nil {
		t.Fatal("expected a new execution")
	}
	_, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
		ConversationID: environment.conversation.ID, Content: "different", IdempotencyKey: "payload-mismatch-key", TraceID: "trace",
	})
	if !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("expected idempotency reuse conflict, got %v", err)
	}
	runs, messages := environment.counts(t)
	if runs != 1 || messages != 1 {
		t.Fatalf("mismatch mutated submissions: runs=%d messages=%d", runs, messages)
	}
	var content string
	if err := environment.client.DB.Raw("SELECT content FROM messages WHERE conversation_id = ?", environment.conversation.ID).Scan(&content).Error; err != nil {
		t.Fatal(err)
	}
	if content != "original" {
		t.Fatalf("original message changed to %q", content)
	}
}

func TestPostgresDuplicateWhileRuntimeRunningDoesNotInvokeRuntimeAgain(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	runtime := &countingRuntime{
		started: make(chan struct{}), release: make(chan struct{}),
		events: completedEvents("runtime-running", "completed answer"),
	}
	service := environment.service(runtime)
	original := environment.submit(t, service, "running-duplicate-key", "question", nil)
	if original.Pending == nil {
		t.Fatal("expected a new execution")
	}
	runDone := make(chan error, 1)
	go func() {
		runDone <- service.Run(context.Background(), *original.Pending, func(agent_gateway.FrontendEvent) error { return nil })
	}()
	select {
	case <-runtime.started:
	case <-time.After(2 * time.Second):
		t.Fatal("runtime did not start")
	}
	duplicate := environment.submit(t, service, "running-duplicate-key", "question", nil)
	if duplicate.Existing == nil || duplicate.Existing.Execution.Status != string(ExecutionRunning) {
		t.Fatalf("expected running duplicate, got %+v", duplicate)
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Fatalf("runtime called %d times while original is running", got)
	}
	close(runtime.release)
	if err := <-runDone; err != nil {
		t.Fatal(err)
	}
	completed := environment.submit(t, service, "running-duplicate-key", "question", nil)
	if completed.Existing == nil || completed.Existing.Execution.Status != string(ExecutionCompleted) || completed.Existing.AssistantMessage == nil {
		t.Fatalf("expected completed replay, got %+v", completed)
	}
	if got := runtime.calls.Load(); got != 1 {
		t.Fatalf("completed replay invoked runtime again, calls=%d", got)
	}
}

func TestPostgresRestartResolvesPersistedIdempotencyState(t *testing.T) {
	t.Run("queued before runtime invocation", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		service := environment.service(&countingRuntime{})
		original := environment.submit(t, service, "restart-queued-key", "question", nil)
		if original.Pending == nil {
			t.Fatal("expected a new execution")
		}
		environment.reopen(t)
		runtime := &countingRuntime{}
		replayed := environment.submit(t, environment.service(runtime), "restart-queued-key", "question", nil)
		if replayed.Existing == nil || replayed.Existing.Execution.Status != string(ExecutionQueued) || replayed.Existing.Execution.ID != original.Pending.RunID {
			t.Fatalf("unexpected queued replay after restart: %+v", replayed)
		}
		if runtime.calls.Load() != 0 {
			t.Fatal("duplicate submission automatically invoked runtime")
		}
		runs, messages := environment.counts(t)
		if runs != 1 || messages != 1 {
			t.Fatalf("restart duplicate created rows: runs=%d messages=%d", runs, messages)
		}
	})

	t.Run("running execution resolves without automatic recovery", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		service := environment.service(&countingRuntime{})
		original := environment.submit(t, service, "restart-running-key", "question", nil)
		if original.Pending == nil {
			t.Fatal("expected a new execution")
		}
		if _, err := environment.store.ClaimRunning(context.Background(), ClaimRunningParams{
			RunID: original.Pending.RunID, OwnerID: "restart-test",
			LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Deadline: time.Now().UTC().Add(time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
		environment.reopen(t)
		runtime := &countingRuntime{events: completedEvents("unexpected-recovery", "must not run")}
		replayed := environment.submit(t, environment.service(runtime), "restart-running-key", "question", nil)
		if replayed.Existing == nil || replayed.Existing.Execution.Status != string(ExecutionRunning) || replayed.Existing.Execution.ID != original.Pending.RunID {
			t.Fatalf("unexpected running replay after restart: %+v", replayed)
		}
		if runtime.calls.Load() != 0 {
			t.Fatal("restart automatically replayed the runtime call")
		}
	})

	t.Run("terminal result persisted before stream completion", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		runtime := &countingRuntime{events: completedEvents("terminal-before-finish", "durable answer")}
		service := environment.service(runtime)
		original := environment.submit(t, service, "restart-terminal-key", "question", nil)
		if original.Pending == nil {
			t.Fatal("expected a new execution")
		}
		emitErr := errors.New("stream ended before finish")
		err := service.Run(context.Background(), *original.Pending, func(event agent_gateway.FrontendEvent) error {
			if event.Type == "finish" {
				return emitErr
			}
			return nil
		})
		if !errors.Is(err, emitErr) {
			t.Fatalf("expected stream completion error, got %v", err)
		}
		environment.reopen(t)
		newRuntime := &countingRuntime{events: completedEvents("duplicate-terminal", "must not run")}
		replayed := environment.submit(t, environment.service(newRuntime), "restart-terminal-key", "question", nil)
		if replayed.Existing == nil || replayed.Existing.Execution.Status != string(ExecutionCompleted) || replayed.Existing.AssistantMessage == nil {
			t.Fatalf("expected completed replay after restart: %+v", replayed)
		}
		if replayed.Existing.Execution.ID != original.Pending.RunID || replayed.Existing.AssistantMessage.Content != "durable answer" {
			t.Fatalf("replay changed execution identity or result: %+v", replayed.Existing)
		}
		if runtime.calls.Load() != 1 || newRuntime.calls.Load() != 0 {
			t.Fatalf("terminal replay invoked runtime again: original=%d replay=%d", runtime.calls.Load(), newRuntime.calls.Load())
		}
	})
}

func TestPostgresTerminalFailureReplayAndExplicitRetry(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	runtime := &countingRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "failed-run", EventType: "run.failed", Status: "failed", ErrorCode: "PROVIDER_ERROR"},
	}}
	service := environment.service(runtime)
	original := environment.submit(t, service, "failed-original-key", "question", nil)
	if original.Pending == nil {
		t.Fatal("expected a new execution")
	}
	if err := service.Run(context.Background(), *original.Pending, func(agent_gateway.FrontendEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
	replayed := environment.submit(t, service, "failed-original-key", "question", nil)
	if replayed.Existing == nil || replayed.Existing.Execution.Status != string(ExecutionFailed) {
		t.Fatalf("expected failed execution replay, got %+v", replayed)
	}
	if _, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
		ConversationID: environment.conversation.ID, Content: "different question", IdempotencyKey: "failed-invalid-retry-key", RetryOfRunID: &original.Pending.RunID, TraceID: "trace",
	}); !errors.Is(err, ErrInvalidRetryReference) {
		t.Fatalf("expected mismatched retry content to be rejected, got %v", err)
	}
	retry := environment.submit(t, service, "failed-retry-key", "question", &original.Pending.RunID)
	if retry.Pending == nil {
		t.Fatal("expected explicit retry to create a run")
	}
	var persisted struct {
		RetryOfRunID     uuid.UUID
		TriggerMessageID uuid.UUID
	}
	if err := environment.client.DB.Raw("SELECT retry_of_run_id, trigger_message_id FROM agent_runs WHERE id = ?", retry.Pending.RunID).Scan(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.RetryOfRunID != original.Pending.RunID {
		t.Fatalf("retry causation mismatch: got %s want %s", persisted.RetryOfRunID, original.Pending.RunID)
	}
	if persisted.TriggerMessageID != original.Pending.InputMessageID || retry.Pending.InputMessageID != original.Pending.InputMessageID {
		t.Fatalf("retry recreated the inbound message: run trigger=%s pending input=%s original input=%s", persisted.TriggerMessageID, retry.Pending.InputMessageID, original.Pending.InputMessageID)
	}
	runs, messages := environment.counts(t)
	if runs != 2 || messages != 1 {
		t.Fatalf("expected two runs and one inbound message, got runs=%d messages=%d", runs, messages)
	}
	if runtime.calls.Load() != 1 {
		t.Fatalf("failure replay invoked runtime again, calls=%d", runtime.calls.Load())
	}
}

func TestPostgresCancelledDuplicateReplaysPartialResult(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	runtime := &countingRuntime{events: []agent_gateway.Event{
		{ContractVersion: agent_gateway.ContractVersion, RunID: "cancelled-run", EventType: "run.started", Status: "running"},
		{ContractVersion: agent_gateway.ContractVersion, RunID: "cancelled-run", EventType: "message.delta", Status: "streaming", ContentDelta: "partial answer"},
	}}
	service := environment.service(runtime)
	original := environment.submit(t, service, "cancelled-key", "question", nil)
	if original.Pending == nil {
		t.Fatal("expected a new execution")
	}
	disconnect := errors.New("disconnect")
	err := service.Run(context.Background(), *original.Pending, func(event agent_gateway.FrontendEvent) error {
		if event.Type == "text-delta" {
			return disconnect
		}
		return nil
	})
	if !errors.Is(err, disconnect) {
		t.Fatalf("expected disconnect, got %v", err)
	}
	replayed := environment.submit(t, service, "cancelled-key", "question", nil)
	if replayed.Existing == nil || replayed.Existing.Execution.Status != string(ExecutionCancelled) || replayed.Existing.AssistantMessage == nil {
		t.Fatalf("expected persisted cancellation replay, got %+v", replayed)
	}
	if replayed.Existing.AssistantMessage.Content != "partial answer" || runtime.calls.Load() != 1 {
		t.Fatalf("unexpected cancellation replay: message=%+v calls=%d", replayed.Existing.AssistantMessage, runtime.calls.Load())
	}
}

func TestPostgresInvalidRetryReference(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	service := environment.service(&countingRuntime{})
	_, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
		ConversationID: environment.conversation.ID, Content: "retry", IdempotencyKey: "invalid-retry-key", RetryOfRunID: ptrUUID(uuid.New()), TraceID: "trace",
	})
	if !errors.Is(err, ErrInvalidRetryReference) {
		t.Fatalf("expected invalid retry reference, got %v", err)
	}
	runs, messages := environment.counts(t)
	if runs != 0 || messages != 0 {
		t.Fatalf("invalid retry persisted data: runs=%d messages=%d", runs, messages)
	}
}

func ptrUUID(value uuid.UUID) *uuid.UUID { return &value }

func TestPostgresHumanColonIdempotencyKeyAndCrossModeReplay(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	ctx := context.Background()
	setMode := func(mode string, revision int64) {
		t.Helper()
		if err := environment.client.DB.Exec(`
			UPDATE conversations SET handling_mode = ?, handling_revision = ? WHERE id = ?`,
			mode, revision, environment.conversation.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	submit := func(service *Service, key, content string) (Submission, error) {
		return service.Submit(ctx, environment.principal, SubmitMessageParams{
			ConversationID: environment.conversation.ID, Content: content, IdempotencyKey: key, TraceID: "cross-mode-trace",
		})
	}

	// F2: human-mode idempotency keys may contain colons; the conversation
	// event CHECK must accept them while conversation-wide replay remains exact.
	setMode("human", 2)
	human, err := submit(environment.service(nil), "human:colon:key", "human colon payload")
	if err != nil || human.Human == nil || human.Human.Existing || human.Pending != nil || human.Existing != nil {
		t.Fatalf("human colon submit=%+v err=%v", human, err)
	}
	if runs, messages := environment.counts(t); runs != 0 || messages != 1 {
		t.Fatalf("human colon counts runs=%d messages=%d", runs, messages)
	}
	humanReplay, err := submit(environment.service(nil), "human:colon:key", "human colon payload")
	if err != nil || humanReplay.Human == nil || !humanReplay.Human.Existing || humanReplay.Human.MessageID != human.Human.MessageID {
		t.Fatalf("human colon replay=%+v err=%v", humanReplay, err)
	}
	if _, err := submit(environment.service(nil), "human:colon:key", "changed payload"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("human colon key reuse err=%v", err)
	}
	var humanEvents int64
	if err := environment.client.DB.Raw(`
		SELECT count(*) FROM conversation_events
		WHERE conversation_id = ? AND event_type = 'human_inbound' AND idempotency_key = ?`,
		environment.conversation.ID, "human:colon:key").Scan(&humanEvents).Error; err != nil || humanEvents != 1 {
		t.Fatalf("human_inbound event count=%d err=%v", humanEvents, err)
	}

	// F3: a human-mode submission replayed after returning to AI mode resolves
	// the persisted inbound event without invoking the runtime or creating runs.
	setMode("ai", 3)
	humanReplayInAI, err := submit(environment.service(nil), "human:colon:key", "human colon payload")
	if err != nil || humanReplayInAI.Human == nil || !humanReplayInAI.Human.Existing || humanReplayInAI.Human.MessageID != human.Human.MessageID {
		t.Fatalf("human replay in ai mode=%+v err=%v", humanReplayInAI, err)
	}
	if _, err := submit(environment.service(nil), "human:colon:key", "changed after ai"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("human key reuse in ai mode err=%v", err)
	}
	if runs, messages := environment.counts(t); runs != 0 || messages != 1 {
		t.Fatalf("human replay in ai mode mutated counts runs=%d messages=%d", runs, messages)
	}

	ai, err := submit(environment.service(&countingRuntime{}), "ai:cross:key", "ai cross payload")
	if err != nil || ai.Pending == nil || ai.Existing != nil || ai.Human != nil {
		t.Fatalf("ai submit=%+v err=%v", ai, err)
	}
	if runs, messages := environment.counts(t); runs != 1 || messages != 2 {
		t.Fatalf("ai submit counts runs=%d messages=%d", runs, messages)
	}

	// An AI-mode submission replayed after takeover to human mode resolves the
	// persisted run snapshot instead of writing another human inbound message.
	setMode("human", 4)
	aiReplayInHuman, err := submit(environment.service(nil), "ai:cross:key", "ai cross payload")
	if err != nil || aiReplayInHuman.Existing == nil || aiReplayInHuman.Existing.Execution.ID != ai.Pending.RunID || aiReplayInHuman.Pending != nil || aiReplayInHuman.Human != nil {
		t.Fatalf("ai replay in human mode=%+v err=%v", aiReplayInHuman, err)
	}
	if _, err := submit(environment.service(nil), "ai:cross:key", "changed after takeover"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("ai key reuse in human mode err=%v", err)
	}
	if runs, messages := environment.counts(t); runs != 1 || messages != 2 {
		t.Fatalf("ai replay in human mode mutated counts runs=%d messages=%d", runs, messages)
	}
}
