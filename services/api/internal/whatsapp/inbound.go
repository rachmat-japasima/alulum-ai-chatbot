package whatsapp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
	"gorm.io/gorm"
)

const (
	InboundStatusQueued       = "queued"
	InboundStatusLeased       = "leased"
	InboundStatusSucceeded    = "succeeded"
	InboundStatusFailed       = "failed"
	InboundStatusDeadLettered = "dead_lettered"

	maxInboundResponseRunes = 200000
)

var (
	allowedWhatsAppTools = []string{"search_knowledge", "get_education_unit_info", "get_unit_fallback_contact"}
	ErrInboundLeaseLost  = errors.New("whatsapp inbound job lease was lost")
)

type Runtime interface {
	Stream(context.Context, agent_gateway.ExecutionRequest, func(agent_gateway.Event) error) error
}

type InboundWorkerConfig struct {
	Owner          string
	Batch          int
	Interval       time.Duration
	Lease          time.Duration
	RetryInterval  time.Duration
	MaxAttempts    int
	RuntimeTimeout time.Duration
	Logger         *slog.Logger
	Metrics        *observability.WorkerTracker
}

type InboundWorker struct {
	store         *PostgresStore
	conversations *conversations.PostgresStore
	runtime       Runtime
	config        InboundWorkerConfig
}

func NewInboundWorker(store *PostgresStore, runtime Runtime, config InboundWorkerConfig) (*InboundWorker, error) {
	if store == nil || store.db == nil {
		return nil, errors.New("inbound store is required")
	}
	if runtime == nil {
		return nil, errors.New("agent runtime client is required")
	}
	if strings.TrimSpace(config.Owner) == "" {
		return nil, errors.New("inbound worker owner is required")
	}
	if config.Batch <= 0 {
		config.Batch = 5
	}
	if config.Interval <= 0 {
		config.Interval = 2 * time.Second
	}
	if config.Lease <= 0 {
		config.Lease = 30 * time.Second
	}
	if config.RetryInterval <= 0 {
		config.RetryInterval = 5 * time.Second
	}
	if config.MaxAttempts <= 0 {
		config.MaxAttempts = 5
	}
	if config.RuntimeTimeout <= 0 || config.RuntimeTimeout > 5*time.Minute {
		config.RuntimeTimeout = 60 * time.Second
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &InboundWorker{
		store: store, conversations: conversations.NewPostgresStore(store.db),
		runtime: runtime, config: config,
	}, nil
}

type InboundJob struct {
	ID                uuid.UUID
	WebhookEventID    uuid.UUID
	MessageID         uuid.UUID
	ConversationID    uuid.UUID
	AgentRunID        uuid.UUID
	TraceID           string
	Content           string
	Attempts          int
	MaxAttempts       int
	FencingGeneration int64
	LeaseOwner        string
}

func (w *InboundWorker) Run(ctx context.Context) {
	w.config.Metrics.Start()
	ticker := time.NewTicker(w.config.Interval)
	defer ticker.Stop()
	for {
		processed, err := w.ProcessOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		w.config.Metrics.Record(processed, err)
		if err != nil {
			w.config.Logger.ErrorContext(ctx, "whatsapp_inbound_scan_failed", "owner", w.config.Owner, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *InboundWorker) ProcessOnce(ctx context.Context) (int, error) {
	if err := w.SweepExpired(ctx); err != nil {
		return 0, err
	}
	jobs, err := w.claim(ctx)
	if err != nil {
		return 0, err
	}
	var failures []error
	for _, job := range jobs {
		if err := w.process(ctx, job); err != nil && !errors.Is(err, ErrInboundLeaseLost) && !errors.Is(err, conversations.ErrLeaseLost) {
			failures = append(failures, fmt.Errorf("process inbound job %s: %w", job.ID, err))
		}
	}
	return len(jobs), errors.Join(failures...)
}

func (w *InboundWorker) SweepExpired(ctx context.Context) error {
	return w.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Conversation-row-first: discover expired jobs, lock their
		// conversations in sorted order (SKIP LOCKED), then lock and settle
		// each job. Takeover always locks the conversation before jobs, so
		// this cannot deadlock with it.
		var candidates []struct {
			ID             uuid.UUID
			ConversationID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT id, conversation_id
			FROM whatsapp_inbound_jobs
			WHERE status = 'leased' AND lease_expires_at IS NOT NULL AND lease_expires_at <= now()
			ORDER BY lease_expires_at, id`).Scan(&candidates).Error; err != nil {
			return fmt.Errorf("select expired inbound leases: %w", err)
		}
		conversationIDs := make([]uuid.UUID, 0, len(candidates))
		for _, candidate := range candidates {
			conversationIDs = append(conversationIDs, candidate.ConversationID)
		}
		locked, err := lockConversations(tx, conversationIDs)
		if err != nil {
			return err
		}
		for _, candidate := range candidates {
			if !locked[candidate.ConversationID] {
				continue
			}
			var expired struct {
				InboundJob
				RunStatus *string
			}
			if err := tx.Raw(`
				SELECT job.id, job.webhook_event_id, job.message_id, job.conversation_id,
					COALESCE(job.agent_run_id, '00000000-0000-0000-0000-000000000000'::uuid) AS agent_run_id,
					job.attempts, job.max_attempts, job.fencing_generation, job.lease_owner,
					runs.status AS run_status
				FROM whatsapp_inbound_jobs AS job
				LEFT JOIN agent_runs AS runs ON runs.id = job.agent_run_id
				WHERE job.id = ? AND job.status = 'leased'
				  AND job.lease_expires_at IS NOT NULL AND job.lease_expires_at <= now()
				FOR UPDATE OF job`, candidate.ID).Scan(&expired).Error; err != nil {
				return fmt.Errorf("lock expired inbound lease: %w", err)
			}
			if expired.ID == uuid.Nil {
				continue
			}
			job := expired.InboundJob
			if expired.RunStatus != nil && *expired.RunStatus == "completed" {
				if err := tx.Exec(`
					UPDATE whatsapp_inbound_jobs
					SET status = 'succeeded', lease_owner = NULL, lease_expires_at = NULL, last_error_code = NULL
					WHERE id = ?`, job.ID).Error; err != nil {
					return fmt.Errorf("reconcile completed inbound job: %w", err)
				}
				if err := tx.Exec("UPDATE messages SET status = 'completed' WHERE id = ?", job.MessageID).Error; err != nil {
					return fmt.Errorf("complete reconciled inbound message: %w", err)
				}
				continue
			}
			if job.AgentRunID != uuid.Nil {
				if err := tx.Exec(`
					UPDATE agent_runs
					SET status = 'timed_out', failure_code = 'WORKER_LEASE_EXPIRED', completed_at = now(),
						dispatch_state = 'closed', recovery_state = 'normal',
						lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
					WHERE id = ? AND status IN ('queued', 'running')`, job.AgentRunID).Error; err != nil {
					return fmt.Errorf("expire inbound agent run: %w", err)
				}
			}
			if job.Attempts < job.MaxAttempts {
				if err := tx.Exec(`
					UPDATE whatsapp_inbound_jobs
					SET status = 'queued', available_at = now(), last_error_code = 'WORKER_LEASE_EXPIRED',
						lease_owner = NULL, lease_expires_at = NULL, agent_run_id = NULL
					WHERE id = ?`, job.ID).Error; err != nil {
					return fmt.Errorf("requeue expired inbound job: %w", err)
				}
				if err := tx.Exec("UPDATE messages SET status = 'queued' WHERE id = ?", job.MessageID).Error; err != nil {
					return fmt.Errorf("requeue expired inbound message: %w", err)
				}
			} else {
				if err := tx.Exec(`
					UPDATE whatsapp_inbound_jobs
					SET status = 'dead_lettered', last_error_code = 'WORKER_LEASE_EXPIRED',
						lease_owner = NULL, lease_expires_at = NULL
					WHERE id = ?`, job.ID).Error; err != nil {
					return fmt.Errorf("dead-letter expired inbound job: %w", err)
				}
				if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", job.MessageID).Error; err != nil {
					return fmt.Errorf("fail expired inbound message: %w", err)
				}
			}
		}
		return nil
	})
}

func (w *InboundWorker) claim(ctx context.Context) ([]InboundJob, error) {
	claimed := make([]InboundJob, 0, w.config.Batch)
	now := time.Now().UTC()
	leaseExpires := now.Add(w.config.Lease)
	candidateLimit := w.config.Batch * 8
	if candidateLimit < 32 {
		candidateLimit = 32
	}
	err := w.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Conversation-row-first: discover candidate conversations without
		// locking, lock each conversation with SKIP LOCKED, then claim at most
		// one eligible job for that conversation. Concurrent workers and
		// takeover thus pick disjoint conversations and never lock jobs first.
		var conversationValues []string
		if err := tx.Raw(`
			SELECT job.conversation_id
			FROM whatsapp_inbound_jobs AS job
			WHERE job.status = 'queued' AND job.available_at <= now()
			  AND job.attempts < LEAST(job.max_attempts, ?)
			GROUP BY job.conversation_id
			ORDER BY MIN(job.created_at), MIN(job.id::text)
			LIMIT ?`, w.config.MaxAttempts, candidateLimit).Scan(&conversationValues).Error; err != nil {
			return fmt.Errorf("select queued inbound conversations: %w", err)
		}
		for _, conversationValue := range conversationValues {
			if len(claimed) >= w.config.Batch {
				break
			}
			conversationID, err := uuid.Parse(conversationValue)
			if err != nil {
				return fmt.Errorf("parse inbound conversation id: %w", err)
			}
			var conversation struct {
				ID               uuid.UUID
				HandlingMode     string
				HandlingRevision int64
			}
			if err := tx.Raw(`
				SELECT id, COALESCE(handling_mode, 'ai') AS handling_mode, handling_revision
				FROM conversations WHERE id = ? FOR UPDATE SKIP LOCKED`,
				conversationID).Scan(&conversation).Error; err != nil {
				return fmt.Errorf("lock inbound conversation: %w", err)
			}
			if conversation.ID == uuid.Nil {
				continue
			}
			for len(claimed) < w.config.Batch {
				var idValue string
				if err := tx.Raw(`
					SELECT job.id
					FROM whatsapp_inbound_jobs AS job
					WHERE job.conversation_id = ? AND job.status = 'queued' AND job.available_at <= now()
					  AND job.attempts < LEAST(job.max_attempts, ?)
					  AND NOT EXISTS (
							SELECT 1 FROM whatsapp_inbound_jobs AS earlier
							WHERE earlier.conversation_id = job.conversation_id
							  AND earlier.status IN ('queued', 'leased')
							  AND (earlier.created_at < job.created_at
								OR (earlier.created_at = job.created_at AND earlier.id < job.id))
					  )
					  AND NOT EXISTS (
							SELECT 1 FROM agent_runs AS runs
							WHERE runs.conversation_id = job.conversation_id
							  AND runs.status IN ('queued', 'running')
					  )
					ORDER BY job.created_at, job.id
					LIMIT 1
					FOR UPDATE OF job`,
					conversationID, w.config.MaxAttempts).Scan(&idValue).Error; err != nil {
					return fmt.Errorf("select queued inbound job: %w", err)
				}
				if idValue == "" {
					break
				}
				id, err := uuid.Parse(idValue)
				if err != nil {
					return fmt.Errorf("parse queued inbound job id: %w", err)
				}
				var job InboundJob
				if err := tx.Raw(`
					UPDATE whatsapp_inbound_jobs AS job
					SET status = 'leased', lease_owner = ?, lease_expires_at = ?,
						fencing_generation = job.fencing_generation + 1, attempts = job.attempts + 1,
						max_attempts = LEAST(job.max_attempts, ?)
					FROM messages AS message
					WHERE job.id = ? AND job.status = 'queued' AND job.available_at <= now()
					  AND message.id = job.message_id
					RETURNING job.id, job.webhook_event_id, job.message_id, job.conversation_id,
						job.attempts, job.max_attempts, job.fencing_generation, job.lease_owner,
						message.content`,
					w.config.Owner, leaseExpires, w.config.MaxAttempts, id).Scan(&job).Error; err != nil {
					return fmt.Errorf("claim inbound job: %w", err)
				}
				if job.ID == uuid.Nil {
					break
				}
				if conversation.HandlingMode == "human" {
					if err := tx.Exec(`
						UPDATE whatsapp_inbound_jobs
						SET status = 'skipped', skip_reason = 'HUMAN_MODE',
							lease_owner = NULL, lease_expires_at = NULL
						WHERE id = ?`, job.ID).Error; err != nil {
						return fmt.Errorf("skip inbound job in human mode: %w", err)
					}
					if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", job.MessageID).Error; err != nil {
						return fmt.Errorf("fail skipped inbound message: %w", err)
					}
					continue
				}
				runID := uuid.New()
				traceID, err := randomTraceID()
				if err != nil {
					return err
				}
				policy, _ := json.Marshal(map[string]any{"allowed_tools": allowedWhatsAppTools})
				metadata := inboundRunMetadata(nil, nil)
				if err := tx.Exec(`
					INSERT INTO agent_runs (
						id, conversation_id, trigger_message_id, status, request_id, trace_id,
						tool_policy, metadata, started_at, lease_owner, lease_expires_at, heartbeat_at,
						runtime_deadline_at, fencing_generation, dispatch_state, recovery_state, handling_revision
					)
					VALUES (?, ?, ?, 'running', ?, ?, ?::jsonb, ?::jsonb, now(), ?, ?, now(), ?, ?, 'prepared', 'normal', ?)`,
					runID, job.ConversationID, job.MessageID, runID.String(), traceID,
					string(policy), string(metadata), job.LeaseOwner, leaseExpires, now.Add(w.config.RuntimeTimeout),
					job.FencingGeneration, conversation.HandlingRevision,
				).Error; err != nil {
					return fmt.Errorf("create inbound agent run: %w", err)
				}
				if err := tx.Exec(`
					UPDATE whatsapp_inbound_jobs SET agent_run_id = ? WHERE id = ?`, runID, job.ID).Error; err != nil {
					return fmt.Errorf("link inbound agent run: %w", err)
				}
				if err := tx.Exec(`
					UPDATE messages SET status = 'processing' WHERE id = ? AND status = 'queued'`, job.MessageID).Error; err != nil {
					return fmt.Errorf("mark inbound message processing: %w", err)
				}
				job.AgentRunID = runID
				job.TraceID = traceID
				claimed = append(claimed, job)
				// A newly leased job is an active earlier job for this
				// conversation, so no further job can be eligible.
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (w *InboundWorker) process(parent context.Context, job InboundJob) error {
	runCtx, cancel := context.WithTimeout(parent, w.config.RuntimeTimeout)
	defer cancel()
	heartbeatCtx, heartbeatCancel := context.WithCancel(context.Background())
	heartbeatDone := make(chan struct{})
	go w.heartbeat(heartbeatCtx, job, cancel, heartbeatDone)
	heartbeatStopped := false

	var content strings.Builder
	var evidence []agent_gateway.Evidence
	var lastExternalRunID, lastSessionID string
	var recordedReference bool
	var eventSequence int
	var finalized bool
	var leaseLost bool

	runtimeErr := w.runtime.Stream(runCtx, agent_gateway.ExecutionRequest{
		ContractVersion: agent_gateway.ContractVersion,
		RequestID:       job.AgentRunID.String(),
		TraceID:         job.TraceID,
		ConversationID:  job.ConversationID.String(),
		Channel:         "whatsapp",
		UserMessage:     job.Content,
		Locale:          "id-ID",
		ValidatedScope:  agent_gateway.ValidatedScope{Type: "all_units"},
		AllowedTools:    append([]string(nil), allowedWhatsAppTools...),
		ResponseMode:    "stream",
		TimeoutMS:       w.config.RuntimeTimeout.Milliseconds(),
	}, func(event agent_gateway.Event) error {
		if !recordedReference || event.RunID != lastExternalRunID || event.SessionID != lastSessionID {
			if err := w.conversations.RecordRuntimeReference(runCtx, job.AgentRunID, job.FencingGeneration, job.LeaseOwner, event.RunID, event.SessionID); err != nil {
				if errors.Is(err, conversations.ErrLeaseLost) {
					leaseLost = true
				}
				return fmt.Errorf("record runtime reference: %w", err)
			}
			lastExternalRunID, lastSessionID = event.RunID, event.SessionID
			recordedReference = true
		}
		evidence = appendInboundEvidence(evidence, event.Evidence)
		if event.ContentDelta != "" {
			if utf8.RuneCountInString(content.String())+utf8.RuneCountInString(event.ContentDelta) > maxInboundResponseRunes {
				return conversations.ErrResponseTooLarge
			}
			content.WriteString(event.ContentDelta)
		}
		if event.EventType == "run.completed" && strings.TrimSpace(content.String()) == "" {
			return conversations.ErrEmptyResponse
		}
		payload, err := json.Marshal(inboundDurableEvent(event))
		if err != nil {
			return fmt.Errorf("encode inbound execution event: %w", err)
		}
		eventSequence++
		if err := w.conversations.AppendRunEvent(runCtx, conversations.AppendRunEventParams{
			RunID: job.AgentRunID, FencingGeneration: job.FencingGeneration, OwnerID: job.LeaseOwner,
			Sequence: eventSequence, EventType: event.EventType, Payload: payload,
		}); err != nil {
			if errors.Is(err, conversations.ErrLeaseLost) {
				leaseLost = true
			}
			return fmt.Errorf("persist inbound execution event: %w", err)
		}

		metadata := inboundRunMetadata(evidence, event.Usage)
		switch event.EventType {
		case "run.completed":
			heartbeatCancel()
			<-heartbeatDone
			heartbeatStopped = true
			persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
			defer persistCancel()
			_, err := w.conversations.CompleteExecution(persistCtx, conversations.CompleteExecutionParams{
				RunID: job.AgentRunID, InputMessageID: job.MessageID, ConversationID: job.ConversationID,
				Content: content.String(), Metadata: metadata,
				FencingGeneration: job.FencingGeneration, OwnerID: job.LeaseOwner,
				ExternalRunID: lastExternalRunID, SessionID: lastSessionID,
			})
			if err != nil {
				if errors.Is(err, conversations.ErrLeaseLost) {
					leaseLost = true
				}
				return fmt.Errorf("complete inbound execution: %w", err)
			}
			finalized = true
		case "run.failed", "run.cancelled":
			heartbeatCancel()
			<-heartbeatDone
			heartbeatStopped = true
			status := conversations.ExecutionFailed
			code := defaultInboundErrorCode(event.ErrorCode, "RUNTIME_FAILED")
			if event.EventType == "run.cancelled" {
				status = conversations.ExecutionCancelled
				code = defaultInboundErrorCode(event.ErrorCode, "RUNTIME_CANCELLED")
			} else if event.Status == string(conversations.ExecutionTimedOut) {
				status = conversations.ExecutionTimedOut
			}
			persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
			defer persistCancel()
			if err := w.conversations.FailExecution(persistCtx, conversations.FailExecutionParams{
				RunID: job.AgentRunID, InputMessageID: job.MessageID, ConversationID: job.ConversationID,
				Status: status, ErrorCode: code, Metadata: metadata,
				FencingGeneration: job.FencingGeneration, OwnerID: job.LeaseOwner,
				ExternalRunID: lastExternalRunID, SessionID: lastSessionID,
			}); err != nil {
				if errors.Is(err, conversations.ErrLeaseLost) {
					leaseLost = true
				}
				return fmt.Errorf("fail inbound execution: %w", err)
			}
			if err := w.store.FinishInboundJobFailure(parent, job, code, job.Attempts < job.MaxAttempts, w.config.RetryInterval); err != nil {
				return err
			}
			finalized = true
		}
		return nil
	})
	if !heartbeatStopped {
		heartbeatCancel()
		<-heartbeatDone
	}
	if runtimeErr == nil && finalized {
		return nil
	}
	if leaseLost {
		return ErrInboundLeaseLost
	}
	if parent.Err() != nil {
		return w.handleShutdown(job, lastExternalRunID, lastSessionID)
	}
	if finalized {
		return runtimeErr
	}
	status := conversations.ExecutionFailed
	errorCode := "RUNTIME_FAILED"
	switch {
	case runCtx.Err() == context.DeadlineExceeded || errors.Is(runtimeErr, context.DeadlineExceeded):
		status = conversations.ExecutionTimedOut
		errorCode = "TIMEOUT"
	case errors.Is(runtimeErr, conversations.ErrResponseTooLarge):
		errorCode = "RESPONSE_TOO_LARGE"
	case errors.Is(runtimeErr, conversations.ErrEmptyResponse):
		errorCode = "EMPTY_RESPONSE"
	case errors.Is(runtimeErr, agent_gateway.ErrInvalidEvent):
		errorCode = "INVALID_RUNTIME_EVENT"
	case errors.Is(runtimeErr, agent_gateway.ErrRuntimeUnavailable):
		errorCode = "RUNTIME_UNAVAILABLE"
	case errors.Is(runtimeErr, context.Canceled):
		status = conversations.ExecutionCancelled
		errorCode = "CLIENT_DISCONNECTED"
	}
	persistCtx, persistCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer persistCancel()
	if err := w.conversations.FailExecution(persistCtx, conversations.FailExecutionParams{
		RunID: job.AgentRunID, InputMessageID: job.MessageID, ConversationID: job.ConversationID,
		Status: status, ErrorCode: errorCode, Metadata: inboundRunMetadata(evidence, nil),
		FencingGeneration: job.FencingGeneration, OwnerID: job.LeaseOwner,
		ExternalRunID: lastExternalRunID, SessionID: lastSessionID,
	}); err != nil {
		if errors.Is(err, conversations.ErrLeaseLost) {
			return ErrInboundLeaseLost
		}
		return errors.Join(runtimeErr, err)
	}
	if err := w.store.FinishInboundJobFailure(parent, job, errorCode, job.Attempts < job.MaxAttempts, w.config.RetryInterval); err != nil {
		return errors.Join(runtimeErr, err)
	}
	return runtimeErr
}

func (w *InboundWorker) handleShutdown(job InboundJob, externalRunID, sessionID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.conversations.FailExecution(ctx, conversations.FailExecutionParams{
		RunID: job.AgentRunID, InputMessageID: job.MessageID, ConversationID: job.ConversationID,
		Status: conversations.ExecutionCancelled, ErrorCode: "GO_API_SHUTDOWN",
		Metadata:          inboundRunMetadata(nil, nil),
		FencingGeneration: job.FencingGeneration, OwnerID: job.LeaseOwner,
		ExternalRunID: externalRunID, SessionID: sessionID,
	})
	if err := w.store.ReleaseInboundJob(ctx, job); err != nil {
		return err
	}
	return nil
}

func (w *InboundWorker) heartbeat(ctx context.Context, job InboundJob, cancel context.CancelFunc, done chan<- struct{}) {
	defer close(done)
	interval := w.config.Lease / 3
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewCtx, renewCancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := w.store.RenewInboundLease(renewCtx, job, w.config.Lease)
			renewCancel()
			if err != nil {
				if !errors.Is(err, ErrInboundLeaseLost) {
					w.config.Logger.Error("whatsapp_inbound_lease_renewal_failed", "job_id", job.ID, "error", err)
				}
				cancel()
				return
			}
		}
	}
}

func (s *PostgresStore) RenewInboundLease(ctx context.Context, job InboundJob, lease time.Duration) error {
	expiresAt := time.Now().UTC().Add(lease)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockJobConversation(tx, job.ID); err != nil {
			return err
		}
		var renewed struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`
			UPDATE whatsapp_inbound_jobs
			SET lease_expires_at = ?
			WHERE id = ? AND status = 'leased' AND lease_owner = ? AND fencing_generation = ?
			RETURNING id`,
			expiresAt, job.ID, job.LeaseOwner, job.FencingGeneration).Scan(&renewed).Error; err != nil {
			return fmt.Errorf("renew inbound job lease: %w", err)
		}
		if renewed.ID == uuid.Nil {
			return ErrInboundLeaseLost
		}
		result := tx.Exec(`
			UPDATE agent_runs
			SET lease_expires_at = ?, heartbeat_at = now()
			WHERE id = ? AND status = 'running' AND lease_owner = ? AND fencing_generation = ?`,
			expiresAt, job.AgentRunID, job.LeaseOwner, job.FencingGeneration)
		if result.Error != nil {
			return fmt.Errorf("renew inbound run lease: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrInboundLeaseLost
		}
		return nil
	})
}

func (s *PostgresStore) FinishInboundJobFailure(ctx context.Context, job InboundJob, errorCode string, retry bool, retryInterval time.Duration) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockJobConversation(tx, job.ID); err != nil {
			return err
		}
		var updated *gorm.DB
		if retry {
			updated = tx.Exec(`
				UPDATE whatsapp_inbound_jobs
				SET status = 'queued', available_at = ?, last_error_code = ?,
					lease_owner = NULL, lease_expires_at = NULL, agent_run_id = NULL
				WHERE id = ? AND status = 'leased' AND lease_owner = ? AND fencing_generation = ?`,
				time.Now().UTC().Add(retryInterval), errorCode, job.ID, job.LeaseOwner, job.FencingGeneration)
		} else {
			updated = tx.Exec(`
				UPDATE whatsapp_inbound_jobs
				SET status = 'dead_lettered', last_error_code = ?,
					lease_owner = NULL, lease_expires_at = NULL
				WHERE id = ? AND status = 'leased' AND lease_owner = ? AND fencing_generation = ?`,
				errorCode, job.ID, job.LeaseOwner, job.FencingGeneration)
		}
		if updated.Error != nil {
			return fmt.Errorf("finish inbound job attempt: %w", updated.Error)
		}
		if updated.RowsAffected != 1 {
			return ErrInboundLeaseLost
		}
		messageStatus := "failed"
		if retry {
			messageStatus = "queued"
		}
		if err := tx.Exec("UPDATE messages SET status = ? WHERE id = ?", messageStatus, job.MessageID).Error; err != nil {
			return fmt.Errorf("update inbound message outcome: %w", err)
		}
		return nil
	})
}

func (s *PostgresStore) ReleaseInboundJob(ctx context.Context, job InboundJob) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockJobConversation(tx, job.ID); err != nil {
			return err
		}
		var updated struct {
			MessageID uuid.UUID
		}
		if err := tx.Raw(`
			UPDATE whatsapp_inbound_jobs
			SET status = 'queued', available_at = now(), last_error_code = 'GO_API_SHUTDOWN',
				lease_owner = NULL, lease_expires_at = NULL, agent_run_id = NULL,
				attempts = GREATEST(attempts - 1, 0)
			WHERE id = ? AND status = 'leased' AND lease_owner = ? AND fencing_generation = ?
			RETURNING message_id`,
			job.ID, job.LeaseOwner, job.FencingGeneration).Scan(&updated).Error; err != nil {
			return fmt.Errorf("release inbound job: %w", err)
		}
		if updated.MessageID == uuid.Nil {
			return ErrInboundLeaseLost
		}
		if err := tx.Exec("UPDATE messages SET status = 'queued' WHERE id = ?", updated.MessageID).Error; err != nil {
			return fmt.Errorf("requeue inbound message: %w", err)
		}
		return nil
	})
}

// lockJobConversation resolves the job's immutable conversation id without
// locking, then locks the conversation row first (conversation-row-first lock
// order shared with takeover and outbox workers). A caller-supplied stale
// job id maps to a lease-lost error.
func lockJobConversation(tx *gorm.DB, jobID uuid.UUID) error {
	var claimed struct {
		ConversationID uuid.UUID
	}
	if err := tx.Raw(`SELECT conversation_id FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&claimed).Error; err != nil {
		return fmt.Errorf("resolve inbound job conversation: %w", err)
	}
	conversationID := claimed.ConversationID
	if conversationID == uuid.Nil {
		return ErrInboundLeaseLost
	}
	var locked struct {
		ID uuid.UUID
	}
	if err := tx.Raw(`SELECT id FROM conversations WHERE id = ? FOR UPDATE`, conversationID).Scan(&locked).Error; err != nil {
		return fmt.Errorf("lock inbound job conversation: %w", err)
	}
	if locked.ID == uuid.Nil {
		return ErrInboundLeaseLost
	}
	return nil
}

func randomTraceID() (string, error) {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", fmt.Errorf("generate trace id: %w", err)
	}
	return hex.EncodeToString(buffer[:]), nil
}

func inboundRunMetadata(evidence []agent_gateway.Evidence, usage *agent_gateway.Usage) []byte {
	metadata := map[string]any{"validated_scope": map[string]any{"type": "all_units"}}
	if len(evidence) > 0 {
		metadata["evidence"] = evidence
	}
	if usage != nil {
		metadata["usage"] = usage
	}
	encoded, _ := json.Marshal(metadata)
	return encoded
}

func appendInboundEvidence(current, incoming []agent_gateway.Evidence) []agent_gateway.Evidence {
	seen := make(map[string]struct{}, len(current))
	for _, item := range current {
		seen[item.SourceID] = struct{}{}
	}
	for _, item := range incoming {
		if _, exists := seen[item.SourceID]; exists {
			continue
		}
		current = append(current, item)
		seen[item.SourceID] = struct{}{}
	}
	return current
}

func inboundDurableEvent(event agent_gateway.Event) map[string]any {
	payload := map[string]any{"event_type": event.EventType, "status": event.Status}
	if event.ContentDelta != "" {
		payload["content_delta"] = event.ContentDelta
	}
	if event.ToolName != "" {
		payload["tool_name"] = event.ToolName
	}
	if len(event.Evidence) > 0 {
		payload["evidence"] = event.Evidence
	}
	if event.Usage != nil {
		payload["usage"] = event.Usage
	}
	if event.ErrorCode != "" {
		payload["error_code"] = event.ErrorCode
	}
	return payload
}

func defaultInboundErrorCode(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 80 {
		return fallback
	}
	return value
}
