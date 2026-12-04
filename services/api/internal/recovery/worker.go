package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
)

type Store interface {
	conversations.RecoveryStore
	CompleteExecution(context.Context, conversations.CompleteExecutionParams) (conversations.Message, error)
	FailExecution(context.Context, conversations.FailExecutionParams) error
}

type RuntimeControl interface {
	Status(context.Context, string) (agent_gateway.ControlSnapshot, error)
	Cancel(context.Context, string) (agent_gateway.ControlSnapshot, error)
}

type Config struct {
	WorkerID       string
	Interval       time.Duration
	LeaseDuration  time.Duration
	RuntimeGrace   time.Duration
	RequestTimeout time.Duration
	BatchSize      int
	Logger         *slog.Logger
}

type Worker struct {
	store  Store
	client RuntimeControl
	config Config
}

func New(store Store, client RuntimeControl, config Config) (*Worker, error) {
	if store == nil || client == nil {
		return nil, errors.New("recovery store and runtime control client are required")
	}
	if config.WorkerID == "" {
		return nil, errors.New("recovery worker ID is required")
	}
	if config.Interval <= 0 {
		config.Interval = 5 * time.Second
	}
	if config.LeaseDuration <= 0 {
		config.LeaseDuration = 20 * time.Second
	}
	if config.RuntimeGrace <= 0 {
		config.RuntimeGrace = 15 * time.Second
	}
	if config.RequestTimeout <= 0 {
		config.RequestTimeout = 10 * time.Second
	}
	if config.BatchSize <= 0 {
		config.BatchSize = 20
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Worker{store: store, client: client, config: config}, nil
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.config.Interval)
	defer ticker.Stop()
	for {
		if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
			w.config.Logger.ErrorContext(ctx, "recovery_scan_failed", "worker_id", w.config.WorkerID, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Worker) RunOnce(ctx context.Context) error {
	claimCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	runs, err := w.store.ClaimExpiredRuns(claimCtx, conversations.ClaimExpiredParams{
		OwnerID: w.config.WorkerID, LeaseExpiresAt: time.Now().UTC().Add(w.config.LeaseDuration), Limit: w.config.BatchSize,
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, run := range runs {
		if err := w.recover(ctx, run); err != nil && !errors.Is(err, conversations.ErrLeaseLost) {
			failures = append(failures, fmt.Errorf("recover run %s: %w", run.ID, err))
		}
	}
	return errors.Join(failures...)
}

func (w *Worker) recover(parent context.Context, run conversations.RecoveryRun) error {
	if err := w.renewLease(run, "STATUS_QUERY"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, w.config.RequestTimeout)
	defer cancel()
	snapshot, err := w.client.Status(ctx, run.RequestID)
	if err != nil {
		if isControlNotFound(err) {
			return w.cancelUnknown(run)
		}
		if isUnavailable(err) {
			return w.schedule(run, "status_query", "RUNTIME_UNAVAILABLE", "unavailable")
		}
		return w.manual(run, "status_query", safeErrorCode(err), "invalid_control_response")
	}
	if snapshot.Status.Terminal() {
		return w.finalize(run, snapshot)
	}
	if run.RuntimeDeadlineAt == nil {
		return w.manual(run, "status_query", "RUNTIME_DEADLINE_MISSING", string(snapshot.Status))
	}
	deadline := run.RuntimeDeadlineAt.Add(w.config.RuntimeGrace)
	if time.Now().UTC().Before(deadline) {
		return w.schedule(run, "status_query", "RUNTIME_ACTIVE", string(snapshot.Status))
	}
	return w.cancel(run)
}

func (w *Worker) cancelUnknown(run conversations.RecoveryRun) error {
	dbCtx, cancel := w.databaseContext()
	defer cancel()
	if err := w.store.RecordRecoveryAction(dbCtx, w.action(run, "status_query", "RUN_NOT_FOUND_AT_RUNTIME", "not_found")); err != nil {
		return err
	}
	return w.cancel(run)
}

func (w *Worker) cancel(run conversations.RecoveryRun) error {
	if err := w.scheduleObserved(run, "cancel_requested", "REQUESTED", "deadline_or_not_found"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), w.config.RequestTimeout)
	defer cancel()
	snapshot, err := w.client.Cancel(ctx, run.RequestID)
	if err != nil {
		if isUnavailable(err) {
			return w.schedule(run, "cancel_requested", "RUNTIME_UNAVAILABLE", "unavailable")
		}
		return w.manual(run, "cancel_requested", safeErrorCode(err), "cancel_failed")
	}
	if snapshot.Status.Terminal() {
		return w.finalize(run, snapshot)
	}
	return w.schedule(run, "cancel_requested", "RUNTIME_ACTIVE", string(snapshot.Status))
}

func (w *Worker) schedule(run conversations.RecoveryRun, action, outcome, observed string) error {
	ctx, cancel := w.databaseContext()
	defer cancel()
	return w.store.ScheduleRecoveryRetry(
		ctx, run.ID, run.FencingGeneration, w.config.WorkerID,
		time.Now().UTC().Add(w.config.Interval), w.action(run, action, outcome, observed),
	)
}

func (w *Worker) manual(run conversations.RecoveryRun, action, outcome, observed string) error {
	ctx, cancel := w.databaseContext()
	defer cancel()
	err := w.store.MarkRecoveryManual(ctx, w.action(run, "manual_review", outcome, observed))
	if err != nil {
		return err
	}
	w.config.Logger.Error("recovery_manual_review_required", "run_id", run.ID, "outcome", outcome, "observed_state", observed)
	return nil
}

func (w *Worker) renewLease(run conversations.RecoveryRun, observed string) error {
	return w.scheduleObserved(run, "status_query", "LEASE_RENEWED", observed)
}

func (w *Worker) scheduleObserved(run conversations.RecoveryRun, action, outcome, observed string) error {
	ctx, cancel := w.databaseContext()
	defer cancel()
	return w.store.ScheduleRecoveryRetry(
		ctx, run.ID, run.FencingGeneration, w.config.WorkerID,
		time.Now().UTC().Add(w.config.LeaseDuration), w.action(run, action, outcome, observed),
	)
}

func (w *Worker) action(run conversations.RecoveryRun, action, outcome, observed string) conversations.RecoveryActionParams {
	return conversations.RecoveryActionParams{
		RunID: run.ID, FencingGeneration: run.FencingGeneration, OwnerID: w.config.WorkerID,
		Action: action, Outcome: outcome, ObservedState: observed,
	}
}

func (w *Worker) finalize(run conversations.RecoveryRun, snapshot agent_gateway.ControlSnapshot) error {
	result := snapshot.TerminalResult
	if result == nil {
		return w.manual(run, "manual_review", "TERMINAL_RESULT_MISSING", string(snapshot.Status))
	}
	content, ok := mergePartialContent(run.PartialContent, result.Content)
	if !ok {
		return w.manual(run, "manual_review", "PARTIAL_CONTENT_CONFLICT", string(snapshot.Status))
	}
	metadata := resultMetadata(result)
	action := w.action(run, "terminal_import", string(snapshot.Status), string(snapshot.Status))
	externalRunID := snapshot.RunID
	sessionID := snapshot.SessionID
	truncated := snapshot.Status == agent_gateway.ControlCompleted && dereference(result.ErrorCode) == "OUTPUT_TRUNCATED"
	if snapshot.Status == agent_gateway.ControlCompleted && strings.TrimSpace(content) != "" && !truncated {
		ctx, cancel := w.databaseContext()
		defer cancel()
		_, err := w.store.CompleteExecution(ctx, conversations.CompleteExecutionParams{
			RunID: run.ID, InputMessageID: run.InputMessageID, ConversationID: run.ConversationID,
			Content: content, Metadata: metadata,
			FencingGeneration: run.FencingGeneration, OwnerID: w.config.WorkerID,
			ExternalRunID: externalRunID, SessionID: sessionID, RecoveryAction: &action,
		})
		return err
	}
	status, code := terminalFailure(snapshot.Status, result.ErrorCode)
	if code == "ABANDONED_BEFORE_START" {
		status, code = conversations.ExecutionFailed, "RUNTIME_NOT_STARTED"
	}
	if snapshot.Status == agent_gateway.ControlCompleted && strings.TrimSpace(content) == "" {
		status, code = conversations.ExecutionFailed, "EMPTY_RESPONSE"
	}
	ctx, cancel := w.databaseContext()
	defer cancel()
	return w.store.FailExecution(ctx, conversations.FailExecutionParams{
		RunID: run.ID, InputMessageID: run.InputMessageID, ConversationID: run.ConversationID,
		Status: status, ErrorCode: code, PartialContent: content, Metadata: metadata,
		FencingGeneration: run.FencingGeneration, OwnerID: w.config.WorkerID,
		ExternalRunID: externalRunID, SessionID: sessionID, RecoveryAction: &action,
	})
}

func mergePartialContent(durable, runtime string) (string, bool) {
	switch {
	case durable == "":
		return runtime, true
	case runtime == "":
		return durable, true
	case strings.HasPrefix(runtime, durable):
		return runtime, true
	case strings.HasPrefix(durable, runtime):
		return durable, true
	default:
		return "", false
	}
}

func (w *Worker) databaseContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func terminalFailure(status agent_gateway.ControlStatus, supplied *string) (conversations.ExecutionStatus, string) {
	code := dereference(supplied)
	switch status {
	case agent_gateway.ControlTimedOut:
		if code == "" {
			code = "TIMEOUT"
		}
		return conversations.ExecutionTimedOut, code
	case agent_gateway.ControlCancelled:
		if code == "" {
			code = "CANCELLED"
		}
		return conversations.ExecutionCancelled, code
	case agent_gateway.ControlInterrupted:
		if code == "" {
			code = "RUNTIME_INTERRUPTED"
		}
		return conversations.ExecutionFailed, code
	default:
		if code == "" {
			code = "RUNTIME_FAILED"
		}
		return conversations.ExecutionFailed, code
	}
}

func resultMetadata(result *agent_gateway.ControlResult) []byte {
	metadata := map[string]any{}
	if len(result.Evidence) > 0 {
		metadata["evidence"] = result.Evidence
	}
	if result.Usage != nil {
		metadata["usage"] = result.Usage
	}
	value, _ := json.Marshal(metadata)
	return value
}

func dereference(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func isControlNotFound(err error) bool {
	var controlErr *agent_gateway.ControlError
	return errors.As(err, &controlErr) && controlErr.StatusCode == 404 && controlErr.Code == "RUN_NOT_FOUND"
}

func isUnavailable(err error) bool {
	if errors.Is(err, agent_gateway.ErrRuntimeUnavailable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var controlErr *agent_gateway.ControlError
	return errors.As(err, &controlErr) && (controlErr.StatusCode == 429 || controlErr.StatusCode >= 500)
}

func safeErrorCode(err error) string {
	var controlErr *agent_gateway.ControlError
	if errors.As(err, &controlErr) && controlErr.Code != "" {
		return controlErr.Code
	}
	return "INVALID_CONTROL_RESPONSE"
}
