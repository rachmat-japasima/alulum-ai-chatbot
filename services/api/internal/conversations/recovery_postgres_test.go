package conversations

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
)

func TestPostgresLeaseHeartbeatFencingAndTerminalImmutability(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	service := environment.service(&countingRuntime{})
	submission := environment.submit(t, service, "lease-fencing-key", "question", nil)
	pending := *submission.Pending

	ownerA := "owner-a"
	leaseA, err := environment.store.ClaimRunning(context.Background(), ClaimRunningParams{
		RunID: pending.RunID, OwnerID: ownerA,
		LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Deadline: time.Now().UTC().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if leaseA.Generation <= 1 {
		t.Fatalf("claim did not advance fencing generation: %d", leaseA.Generation)
	}
	var firstHeartbeat time.Time
	if err := environment.client.DB.Raw(`
		SELECT heartbeat_at FROM agent_runs WHERE id = ?`, pending.RunID).Scan(&firstHeartbeat).Error; err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := environment.store.RenewLease(context.Background(), pending.RunID, leaseA.Generation, ownerA, time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var renewedHeartbeat time.Time
	if err := environment.client.DB.Raw(`
		SELECT heartbeat_at FROM agent_runs WHERE id = ?`, pending.RunID).Scan(&renewedHeartbeat).Error; err != nil {
		t.Fatal(err)
	}
	if !renewedHeartbeat.After(firstHeartbeat) {
		t.Fatalf("heartbeat was not renewed: first=%s renewed=%s", firstHeartbeat, renewedHeartbeat)
	}
	if err := environment.store.RenewLease(context.Background(), pending.RunID, leaseA.Generation-1, ownerA, time.Now().UTC().Add(time.Minute)); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale heartbeat should lose the lease, got %v", err)
	}
	if err := environment.store.AppendRunEvent(context.Background(), AppendRunEventParams{
		RunID: pending.RunID, FencingGeneration: leaseA.Generation, OwnerID: ownerA,
		Sequence: 1, EventType: "message.delta", Payload: []byte(`{"content_delta":"before recovery"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := environment.store.ReleaseExecutionLease(context.Background(), pending.RunID, leaseA.Generation, ownerA); err != nil {
		t.Fatal(err)
	}
	var released struct {
		RecoveryState string
		Expired       bool
	}
	if err := environment.client.DB.Raw(`
		SELECT recovery_state, lease_expires_at <= now() AS expired
		FROM agent_runs WHERE id = ?`, pending.RunID).Scan(&released).Error; err != nil {
		t.Fatal(err)
	}
	if released.RecoveryState != "lease_expired" || !released.Expired {
		t.Fatalf("execution lease was not released for recovery: %+v", released)
	}
	claims, err := environment.store.ClaimExpiredRuns(context.Background(), ClaimExpiredParams{
		OwnerID: "owner-b", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].FencingGeneration <= leaseA.Generation {
		t.Fatalf("expired run was not fenced: claims=%+v original_generation=%d", claims, leaseA.Generation)
	}
	recovered := claims[0]
	if recovered.PartialContent != "before recovery" {
		t.Fatalf("durable execution prefix was not loaded: %q", recovered.PartialContent)
	}
	if err := environment.store.AppendRunEvent(context.Background(), AppendRunEventParams{
		RunID: pending.RunID, FencingGeneration: leaseA.Generation, OwnerID: ownerA,
		Sequence: 2, EventType: "message.delta", Payload: []byte(`{"content_delta":"stale"}`),
	}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale generation appended an event: %v", err)
	}
	if _, err := environment.store.CompleteExecution(context.Background(), CompleteExecutionParams{
		RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
		Content: "stale answer", Metadata: []byte(`{}`), FencingGeneration: leaseA.Generation, OwnerID: ownerA,
	}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale generation completed the run: %v", err)
	}
	message, err := environment.store.CompleteExecution(context.Background(), CompleteExecutionParams{
		RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
		Content: "recovered answer", Metadata: []byte(`{"evidence":[]}`),
		FencingGeneration: recovered.FencingGeneration, OwnerID: "owner-b",
		ExternalRunID: "runtime-recovered", SessionID: pending.ConversationID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if message.Content != "recovered answer" {
		t.Fatalf("unexpected recovered message: %+v", message)
	}
	if err := environment.client.DB.Exec(`UPDATE agent_runs SET status = 'running' WHERE id = ?`, pending.RunID).Error; err == nil {
		t.Fatal("terminal run transitioned back to running")
	}
	var claimAudit int64
	if err := environment.client.DB.Raw(`
		SELECT count(*) FROM agent_run_recovery_log
		WHERE run_id = ? AND action = 'claim'`, pending.RunID).Scan(&claimAudit).Error; err != nil {
		t.Fatal(err)
	}
	if claimAudit != 1 {
		t.Fatalf("expected one audited recovery claim, got %d", claimAudit)
	}
}

func TestPostgresConcurrentRecoveryAndTerminalTransition(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	service := environment.service(&countingRuntime{})
	pending := *environment.submit(t, service, "concurrent-recovery-key", "question", nil).Pending
	if _, err := environment.store.ClaimRunning(context.Background(), ClaimRunningParams{
		RunID: pending.RunID, OwnerID: "original-owner",
		LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Deadline: time.Now().UTC().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := environment.client.DB.Exec(`UPDATE agent_runs SET lease_expires_at = now() - interval '1 second' WHERE id = ?`, pending.RunID).Error; err != nil {
		t.Fatal(err)
	}

	const workers = 8
	type claimResult struct {
		run *RecoveryRun
		err error
	}
	claimed := make(chan claimResult, workers)
	var start sync.WaitGroup
	start.Add(1)
	for index := 0; index < workers; index++ {
		go func(index int) {
			start.Wait()
			runs, err := environment.store.ClaimExpiredRuns(context.Background(), ClaimExpiredParams{
				OwnerID: "worker-" + uuid.NewString(), LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Limit: 1,
			})
			result := claimResult{err: err}
			if len(runs) == 1 {
				result.run = &runs[0]
			}
			claimed <- result
		}(index)
	}
	start.Done()
	var winner RecoveryRun
	for index := 0; index < workers; index++ {
		result := <-claimed
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.run != nil {
			candidate := *result.run
			if winner.ID != uuid.Nil {
				t.Fatalf("multiple workers claimed the run: %s and %s", winner.ID, candidate.ID)
			}
			winner = candidate
		}
	}
	if winner.ID == uuid.Nil {
		t.Fatal("no worker claimed the expired run")
	}
	if err := environment.client.DB.Exec(`UPDATE agent_runs SET lease_expires_at = now() - interval '1 second' WHERE id = ?`, pending.RunID).Error; err != nil {
		t.Fatal(err)
	}
	restarted, err := environment.store.ClaimExpiredRuns(context.Background(), ClaimExpiredParams{
		OwnerID: "restarted-worker", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Limit: 1,
	})
	if err != nil || len(restarted) != 1 || restarted[0].FencingGeneration <= winner.FencingGeneration {
		t.Fatalf("worker restart did not reclaim safely: restarted=%+v err=%v", restarted, err)
	}
	winner = restarted[0]

	const finishers = 2
	results := make(chan error, finishers)
	for index := 0; index < finishers; index++ {
		go func() {
			_, err := environment.store.CompleteExecution(context.Background(), CompleteExecutionParams{
				RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
				Content: "single recovered answer", Metadata: []byte(`{}`),
				FencingGeneration: winner.FencingGeneration, OwnerID: winner.LeaseOwner,
			})
			results <- err
		}()
	}
	successes, leaseLosses := 0, 0
	for index := 0; index < finishers; index++ {
		err := <-results
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrLeaseLost):
			leaseLosses++
		default:
			t.Fatalf("unexpected completion error: %v", err)
		}
	}
	if successes != 1 || leaseLosses != 1 {
		t.Fatalf("terminal transition race was not serialized: success=%d lease_lost=%d", successes, leaseLosses)
	}
	var outputCount int64
	if err := environment.client.DB.Raw(`SELECT count(*) FROM messages WHERE agent_run_id = ?`, pending.RunID).Scan(&outputCount).Error; err != nil {
		t.Fatal(err)
	}
	if outputCount != 1 {
		t.Fatalf("concurrent recovery produced %d outputs", outputCount)
	}
}

func TestPostgresPartialEventsAndRuntimeTimeoutMapping(t *testing.T) {
	t.Run("partial delta is durable before failure persistence", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		runtime := &countingRuntime{events: []agent_gateway.Event{
			{ContractVersion: agent_gateway.ContractVersion, RunID: "partial-run", EventType: "run.started", Status: "running"},
			{ContractVersion: agent_gateway.ContractVersion, RunID: "partial-run", EventType: "message.delta", Status: "streaming", ContentDelta: "durable partial"},
		}}
		service := environment.service(runtime)
		pending := *environment.submit(t, service, "partial-event-key", "question", nil).Pending
		if err := service.Run(context.Background(), pending, func(agent_gateway.FrontendEvent) error { return nil }); err != nil {
			t.Fatal(err)
		}
		var events int64
		if err := environment.client.DB.Raw(`SELECT count(*) FROM agent_run_events WHERE run_id = ?`, pending.RunID).Scan(&events).Error; err != nil {
			t.Fatal(err)
		}
		var output string
		if err := environment.client.DB.Raw(`SELECT content FROM messages WHERE agent_run_id = ?`, pending.RunID).Scan(&output).Error; err != nil {
			t.Fatal(err)
		}
		if events != 2 || output != "durable partial" {
			t.Fatalf("partial output was not durable: events=%d output=%q", events, output)
		}
	})

	t.Run("runtime timeout maps to timed_out", func(t *testing.T) {
		environment := newIdempotencyEnvironment(t)
		runtime := &countingRuntime{events: []agent_gateway.Event{
			{ContractVersion: agent_gateway.ContractVersion, RunID: "timeout-run", EventType: "message.delta", Status: "streaming", ContentDelta: "partial"},
			{ContractVersion: agent_gateway.ContractVersion, RunID: "timeout-run", EventType: "run.failed", Status: "timed_out", ErrorCode: "TIMEOUT"},
		}}
		service := environment.service(runtime)
		pending := *environment.submit(t, service, "runtime-timeout-key", "question", nil).Pending
		if err := service.Run(context.Background(), pending, func(agent_gateway.FrontendEvent) error { return nil }); err != nil {
			t.Fatal(err)
		}
		var persisted struct {
			Status string
			Code   string
		}
		if err := environment.client.DB.Raw(`SELECT status, failure_code AS code FROM agent_runs WHERE id = ?`, pending.RunID).Scan(&persisted).Error; err != nil {
			t.Fatal(err)
		}
		if persisted.Status != "timed_out" || persisted.Code != "TIMEOUT" {
			t.Fatalf("runtime timeout mapped incorrectly: %+v", persisted)
		}
	})
}

func TestPostgresRetryDuringRecoveryKeepsOneInboundMessage(t *testing.T) {
	environment := newIdempotencyEnvironment(t)
	runtime := &countingRuntime{}
	service := environment.service(runtime)
	original := *environment.submit(t, service, "recovery-retry-original", "question", nil).Pending
	if _, err := environment.store.ClaimRunning(context.Background(), ClaimRunningParams{
		RunID: original.RunID, OwnerID: "original-owner",
		LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Deadline: time.Now().UTC().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := environment.client.DB.Exec(`UPDATE agent_runs SET lease_expires_at = now() - interval '1 second' WHERE id = ?`, original.RunID).Error; err != nil {
		t.Fatal(err)
	}
	claimed, err := environment.store.ClaimExpiredRuns(context.Background(), ClaimExpiredParams{
		OwnerID: "recovery-owner", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Limit: 1,
	})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("expected recovery claim, runs=%+v err=%v", claimed, err)
	}
	if _, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
		ConversationID: environment.conversation.ID, Content: "question", IdempotencyKey: "recovery-retry-original", TraceID: "trace",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
		ConversationID: environment.conversation.ID, Content: "different", IdempotencyKey: "recovery-retry-different", TraceID: "trace",
	}); !errors.Is(err, ErrActiveExecution) {
		t.Fatalf("new key should conflict during recovery, got %v", err)
	}
	if _, err := service.Submit(context.Background(), environment.principal, SubmitMessageParams{
		ConversationID: environment.conversation.ID, Content: "question", IdempotencyKey: "recovery-retry-blocked", RetryOfRunID: &original.RunID, TraceID: "trace",
	}); !errors.Is(err, ErrInvalidRetryReference) {
		t.Fatalf("retry reference should be blocked while active, got %v", err)
	}
	if err := environment.store.FailExecution(context.Background(), FailExecutionParams{
		RunID: original.RunID, InputMessageID: original.InputMessageID, ConversationID: original.ConversationID,
		Status: ExecutionFailed, ErrorCode: "RUNTIME_INTERRUPTED", FencingGeneration: claimed[0].FencingGeneration, OwnerID: "recovery-owner",
	}); err != nil {
		t.Fatal(err)
	}
	retry := environment.submit(t, service, "recovery-retry-new", "question", &original.RunID)
	if retry.Pending == nil || retry.Pending.InputMessageID != original.InputMessageID {
		t.Fatalf("retry did not preserve trigger message: %+v", retry.Pending)
	}
	var inbound int64
	if err := environment.client.DB.Raw(`SELECT count(*) FROM messages WHERE conversation_id = ? AND direction = 'inbound'`, environment.conversation.ID).Scan(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	if inbound != 1 || runtime.calls.Load() != 0 {
		t.Fatalf("recovery retry invoked or duplicated input: inbound=%d runtime_calls=%d", inbound, runtime.calls.Load())
	}
}

func TestPostgresFencedTerminalPathsSettleInboundMessageAndJob(t *testing.T) {
	seedInboundJob := func(t *testing.T, environment *idempotencyEnvironment, runID, messageID, conversationID uuid.UUID) uuid.UUID {
		t.Helper()
		webhookID, jobID := uuid.New(), uuid.New()
		if err := environment.client.DB.Exec(`INSERT INTO webhook_events (id, provider, provider_event_id, signature_valid, status)
			VALUES (?, 'waha', ?, true, 'processed')`, webhookID, "fence-hook-"+webhookID.String()).Error; err != nil {
			t.Fatal(err)
		}
		if err := environment.client.DB.Exec(`INSERT INTO whatsapp_inbound_jobs (id, webhook_event_id, message_id, conversation_id, agent_run_id, status)
			VALUES (?, ?, ?, ?, ?, 'leased')`, jobID, webhookID, messageID, conversationID, runID).Error; err != nil {
			t.Fatal(err)
		}
		return jobID
	}
	assertSettled := func(t *testing.T, environment *idempotencyEnvironment, runID, messageID, jobID uuid.UUID) {
		t.Helper()
		var run struct {
			Status      string
			FailureCode *string
		}
		if err := environment.client.DB.Raw(`SELECT status, failure_code FROM agent_runs WHERE id = ?`, runID).Scan(&run).Error; err != nil ||
			run.Status != "cancelled" || run.FailureCode == nil || *run.FailureCode != "HANDLING_TAKEOVER" {
			t.Fatalf("fenced run=%+v err=%v", run, err)
		}
		var messageStatus string
		if err := environment.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
			t.Fatalf("fenced message=%q err=%v", messageStatus, err)
		}
		var job struct {
			Status        string
			LastErrorCode *string
		}
		if err := environment.client.DB.Raw(`SELECT status, last_error_code FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil ||
			job.Status != "cancelled" || job.LastErrorCode == nil || *job.LastErrorCode != "HANDLING_TAKEOVER" {
			t.Fatalf("fenced job=%+v err=%v", job, err)
		}
	}
	prepare := func(t *testing.T) (*idempotencyEnvironment, PendingExecution) {
		t.Helper()
		environment := newIdempotencyEnvironment(t)
		service := environment.service(&countingRuntime{})
		pending := *environment.submit(t, service, "fence-settle-"+uuid.NewString(), "question", nil).Pending
		if _, err := environment.store.ClaimRunning(context.Background(), ClaimRunningParams{
			RunID: pending.RunID, OwnerID: "owner-a",
			LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Deadline: time.Now().UTC().Add(time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
		return environment, pending
	}

	t.Run("complete execution fence", func(t *testing.T) {
		environment, pending := prepare(t)
		jobID := seedInboundJob(t, environment, pending.RunID, pending.InputMessageID, pending.ConversationID)
		if err := environment.client.DB.Exec(`UPDATE conversations SET handling_mode = 'human', handling_revision = 2 WHERE id = ?`, pending.ConversationID).Error; err != nil {
			t.Fatal(err)
		}
		// Reload generation/owner set by ClaimRunning.
		var lease struct {
			FencingGeneration int64
			LeaseOwner        *string
		}
		if err := environment.client.DB.Raw(`SELECT fencing_generation, lease_owner FROM agent_runs WHERE id = ?`, pending.RunID).Scan(&lease).Error; err != nil || lease.LeaseOwner == nil {
			t.Fatalf("lease=%+v err=%v", lease, err)
		}
		if _, err := environment.store.CompleteExecution(context.Background(), CompleteExecutionParams{
			RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
			Content: "fenced output", Metadata: []byte(`{}`), FencingGeneration: lease.FencingGeneration, OwnerID: *lease.LeaseOwner,
		}); !errors.Is(err, ErrHandlingFenced) {
			t.Fatalf("complete fence err=%v", err)
		}
		assertSettled(t, environment, pending.RunID, pending.InputMessageID, jobID)
	})

	t.Run("fail execution fence", func(t *testing.T) {
		environment, pending := prepare(t)
		jobID := seedInboundJob(t, environment, pending.RunID, pending.InputMessageID, pending.ConversationID)
		if err := environment.client.DB.Exec(`UPDATE conversations SET handling_mode = 'human', handling_revision = 2 WHERE id = ?`, pending.ConversationID).Error; err != nil {
			t.Fatal(err)
		}
		var lease struct {
			FencingGeneration int64
			LeaseOwner        *string
		}
		if err := environment.client.DB.Raw(`SELECT fencing_generation, lease_owner FROM agent_runs WHERE id = ?`, pending.RunID).Scan(&lease).Error; err != nil || lease.LeaseOwner == nil {
			t.Fatalf("lease=%+v err=%v", lease, err)
		}
		if err := environment.store.FailExecution(context.Background(), FailExecutionParams{
			RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
			Status: ExecutionFailed, ErrorCode: "RUNTIME_FAILED", Metadata: []byte(`{}`),
			FencingGeneration: lease.FencingGeneration, OwnerID: *lease.LeaseOwner,
		}); !errors.Is(err, ErrHandlingFenced) {
			t.Fatalf("fail fence err=%v", err)
		}
		assertSettled(t, environment, pending.RunID, pending.InputMessageID, jobID)
	})

	t.Run("claim expired runs fence", func(t *testing.T) {
		environment, pending := prepare(t)
		jobID := seedInboundJob(t, environment, pending.RunID, pending.InputMessageID, pending.ConversationID)
		if err := environment.client.DB.Exec(`UPDATE conversations SET handling_mode = 'human', handling_revision = 2 WHERE id = ?`, pending.ConversationID).Error; err != nil {
			t.Fatal(err)
		}
		claimed, err := environment.store.ClaimExpiredRuns(context.Background(), ClaimExpiredParams{
			OwnerID: "owner-b", LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Limit: 20,
		})
		if err != nil || len(claimed) != 0 {
			t.Fatalf("fenced recovery claims=%+v err=%v", claimed, err)
		}
		assertSettled(t, environment, pending.RunID, pending.InputMessageID, jobID)
	})
}
