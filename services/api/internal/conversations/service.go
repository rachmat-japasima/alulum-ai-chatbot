package conversations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
)

const (
	maxUserMessageRunes  = 20000
	maxAssistantResponse = 200000
	defaultAgentTimeout  = 60 * time.Second
	persistenceTimeout   = 5 * time.Second
	maxIdempotencyKeyLen = 128
)

var allowedTools = []string{"search_knowledge", "get_education_unit_info", "get_unit_fallback_contact"}
var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

type Service struct {
	store          Store
	runtime        Runtime
	runtimeTimeout time.Duration
}

func NewService(store Store, runtime Runtime, runtimeTimeout time.Duration) *Service {
	if runtimeTimeout <= 0 {
		runtimeTimeout = defaultAgentTimeout
	}
	return &Service{store: store, runtime: runtime, runtimeTimeout: runtimeTimeout}
}

func (s *Service) Create(ctx context.Context, principal access.Principal, educationUnitID uuid.UUID, title string) (Conversation, error) {
	if educationUnitID == uuid.Nil || !principal.AllowsUnit(PermissionCreate, educationUnitID) {
		return Conversation{}, ErrForbidden
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Percakapan baru"
	}
	if utf8.RuneCountInString(title) > 200 {
		return Conversation{}, fmt.Errorf("%w: title must not exceed 200 characters", ErrValidation)
	}
	return s.store.CreateConversation(ctx, principal.UserID, educationUnitID, title)
}

func (s *Service) List(ctx context.Context, principal access.Principal, unitFilter *uuid.UUID, limit, offset int) ([]Conversation, int64, error) {
	all, unitIDs := principal.AuthorizedUnits(PermissionRead)
	if unitFilter != nil {
		if !principal.AllowsUnit(PermissionRead, *unitFilter) {
			return nil, 0, ErrForbidden
		}
	} else if !all && len(unitIDs) == 0 {
		return nil, 0, ErrForbidden
	}
	return s.store.ListConversations(ctx, principal.UserID, all, unitIDs, unitFilter, limit, offset)
}

func (s *Service) Get(ctx context.Context, principal access.Principal, conversationID uuid.UUID) (Conversation, error) {
	return s.authorizeConversation(ctx, principal, conversationID, PermissionRead)
}

func (s *Service) Messages(ctx context.Context, principal access.Principal, conversationID uuid.UUID, limit, offset int) ([]Message, int64, error) {
	if _, err := s.authorizeConversation(ctx, principal, conversationID, PermissionRead); err != nil {
		return nil, 0, err
	}
	return s.store.ListMessages(ctx, conversationID, limit, offset)
}

func (s *Service) Submit(ctx context.Context, principal access.Principal, params SubmitMessageParams) (Submission, error) {
	conversation, err := s.authorizeConversation(ctx, principal, params.ConversationID, PermissionReply)
	if err != nil {
		return Submission{}, err
	}
	if s.runtime == nil {
		return Submission{}, ErrRuntimeUnavailable
	}
	if !validIdempotencyKey(params.IdempotencyKey) {
		return Submission{}, fmt.Errorf("%w: expected 1 to %d characters matching [A-Za-z0-9._:-]", ErrInvalidIdempotencyKey, maxIdempotencyKeyLen)
	}
	if params.RetryOfRunID != nil && *params.RetryOfRunID == uuid.Nil {
		return Submission{}, ErrInvalidRetryReference
	}
	content := strings.TrimSpace(params.Content)
	if content == "" {
		return Submission{}, fmt.Errorf("%w: message must not be empty", ErrValidation)
	}
	if utf8.RuneCountInString(content) > maxUserMessageRunes {
		return Submission{}, fmt.Errorf("%w: message must not exceed %d characters", ErrValidation, maxUserMessageRunes)
	}

	validatedScope := agent_gateway.ValidatedScope{Type: string(access.ScopeUnit), EducationUnitIDs: []string{conversation.EducationUnitID.String()}}
	if all, _ := principal.AuthorizedUnits(PermissionReply); all {
		validatedScope = agent_gateway.ValidatedScope{Type: string(access.ScopeAllUnits)}
	}
	fingerprint, err := submissionFingerprint(principal.UserID, params.ConversationID, conversation.EducationUnitID, validatedScope, params.RetryOfRunID, content, s.runtimeTimeout)
	if err != nil {
		return Submission{}, err
	}
	submission, err := s.store.StartExecution(ctx, StartExecutionParams{
		ConversationID:     params.ConversationID,
		OwnerUserID:        principal.UserID,
		TraceID:            params.TraceID,
		Content:            content,
		IdempotencyKey:     params.IdempotencyKey,
		RequestFingerprint: fingerprint,
		RetryOfRunID:       params.RetryOfRunID,
	})
	if err != nil {
		return Submission{}, err
	}
	if submission.Pending != nil {
		submission.Pending.ValidatedScope = validatedScope
	}
	return submission, nil
}

func validIdempotencyKey(value string) bool {
	return len(value) <= maxIdempotencyKeyLen && idempotencyKeyPattern.MatchString(value)
}

func submissionFingerprint(ownerUserID, conversationID, educationUnitID uuid.UUID, scope agent_gateway.ValidatedScope, retryOfRunID *uuid.UUID, content string, runtimeTimeout time.Duration) (string, error) {
	retryID := ""
	if retryOfRunID != nil {
		retryID = retryOfRunID.String()
	}
	canonical := struct {
		Version          string                       `json:"version"`
		OwnerUserID      uuid.UUID                    `json:"owner_user_id"`
		ConversationID   uuid.UUID                    `json:"conversation_id"`
		EducationUnitID  uuid.UUID                    `json:"education_unit_id"`
		Channel          string                       `json:"channel"`
		Message          string                       `json:"message"`
		Locale           string                       `json:"locale"`
		ValidatedScope   agent_gateway.ValidatedScope `json:"validated_scope"`
		AllowedTools     []string                     `json:"allowed_tools"`
		ResponseMode     string                       `json:"response_mode"`
		RuntimeTimeoutMS int64                        `json:"runtime_timeout_ms"`
		RetryOfRunID     string                       `json:"retry_of_run_id,omitempty"`
	}{
		Version: "message-submission-v1", OwnerUserID: ownerUserID, ConversationID: conversationID, EducationUnitID: educationUnitID,
		Channel: "web", Message: content, Locale: "id-ID", ValidatedScope: scope,
		AllowedTools: append([]string(nil), allowedTools...), ResponseMode: "stream",
		RuntimeTimeoutMS: runtimeTimeout.Milliseconds(), RetryOfRunID: retryID,
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("encode request fingerprint: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return fmt.Sprintf("%x", digest), nil
}

func (s *Service) Run(parent context.Context, pending PendingExecution, emit func(agent_gateway.FrontendEvent) error) error {
	runCtx, cancel := context.WithTimeout(parent, s.runtimeTimeout)
	defer cancel()
	if err := s.store.MarkRunning(runCtx, pending.RunID); err != nil {
		return fmt.Errorf("mark execution running: %w", err)
	}

	translator := agent_gateway.NewFrontendTranslator(pending.RunID.String())
	var content strings.Builder
	var evidence []agent_gateway.Evidence
	var finalized bool
	var emitFailure error
	var lastExternalRunID, lastSessionID string

	runtimeErr := s.runtime.Stream(runCtx, agent_gateway.ExecutionRequest{
		ContractVersion: agent_gateway.ContractVersion,
		RequestID:       pending.RequestID,
		TraceID:         pending.TraceID,
		ConversationID:  pending.ConversationID.String(),
		Channel:         "web",
		UserMessage:     pending.UserMessage,
		Locale:          "id-ID",
		ValidatedScope:  pending.ValidatedScope,
		AllowedTools:    append([]string(nil), allowedTools...),
		ResponseMode:    "stream",
		TimeoutMS:       s.runtimeTimeout.Milliseconds(),
	}, func(event agent_gateway.Event) error {
		if event.RunID != lastExternalRunID || event.SessionID != lastSessionID {
			if err := s.store.RecordRuntimeReference(runCtx, pending.RunID, event.RunID, event.SessionID); err != nil {
				return fmt.Errorf("record runtime reference: %w", err)
			}
			lastExternalRunID, lastSessionID = event.RunID, event.SessionID
		}
		evidence = mergeEvidence(evidence, event.Evidence)
		if event.ContentDelta != "" {
			if utf8.RuneCountInString(content.String())+utf8.RuneCountInString(event.ContentDelta) > maxAssistantResponse {
				return ErrResponseTooLarge
			}
			content.WriteString(event.ContentDelta)
		}

		metadata := executionMetadata(evidence, event.Usage)
		switch event.EventType {
		case "run.completed":
			if strings.TrimSpace(content.String()) == "" {
				return ErrEmptyResponse
			}
			if err := s.complete(parent, pending, content.String(), metadata); err != nil {
				return fmt.Errorf("complete execution: %w", err)
			}
			finalized = true
		case "run.failed":
			if err := s.fail(parent, pending, ExecutionFailed, defaultErrorCode(event.ErrorCode, "RUNTIME_FAILED"), content.String(), metadata); err != nil {
				return fmt.Errorf("record failed execution: %w", err)
			}
			finalized = true
		case "run.cancelled":
			if err := s.fail(parent, pending, ExecutionCancelled, defaultErrorCode(event.ErrorCode, "RUNTIME_CANCELLED"), content.String(), metadata); err != nil {
				return fmt.Errorf("record cancelled execution: %w", err)
			}
			finalized = true
		}

		for _, frontendEvent := range translator.Translate(event) {
			if err := emit(frontendEvent); err != nil {
				emitFailure = err
				cancel()
				return err
			}
		}
		return nil
	})

	if emitFailure != nil {
		if !finalized {
			if err := s.fail(parent, pending, ExecutionCancelled, "CLIENT_DISCONNECTED", content.String(), nil); err != nil {
				return errors.Join(emitFailure, err)
			}
		}
		return emitFailure
	}
	if runtimeErr == nil && finalized {
		return nil
	}
	return s.finishRuntimeFailure(parent, runCtx, pending, runtimeErr, finalized, content.String(), executionMetadata(evidence, nil), translator, emit)
}

func (s *Service) GetExecution(ctx context.Context, principal access.Principal, runID uuid.UUID) (Execution, error) {
	execution, err := s.store.GetExecution(ctx, runID, principal.UserID)
	if err != nil {
		return Execution{}, err
	}
	if !principal.AllowsUnit(PermissionRead, execution.EducationUnitID) {
		return Execution{}, ErrForbidden
	}
	return execution, nil
}

func (s *Service) authorizeConversation(ctx context.Context, principal access.Principal, conversationID uuid.UUID, permission string) (Conversation, error) {
	conversation, err := s.store.GetConversation(ctx, conversationID, principal.UserID)
	if err != nil {
		return Conversation{}, err
	}
	if !principal.AllowsUnit(permission, conversation.EducationUnitID) {
		return Conversation{}, ErrForbidden
	}
	return conversation, nil
}

func (s *Service) complete(parent context.Context, pending PendingExecution, content string, metadata []byte) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), persistenceTimeout)
	defer cancel()
	_, err := s.store.CompleteExecution(ctx, CompleteExecutionParams{
		RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
		Content: content, Metadata: metadata,
	})
	return err
}

func (s *Service) fail(parent context.Context, pending PendingExecution, status ExecutionStatus, errorCode, partialContent string, metadata []byte) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), persistenceTimeout)
	defer cancel()
	return s.store.FailExecution(ctx, FailExecutionParams{
		RunID: pending.RunID, InputMessageID: pending.InputMessageID, ConversationID: pending.ConversationID,
		Status: status, ErrorCode: errorCode, PartialContent: partialContent, Metadata: metadata,
	})
}

func (s *Service) finishRuntimeFailure(parent, runCtx context.Context, pending PendingExecution, runtimeErr error, alreadyFinalized bool, partial string, metadata []byte, translator *agent_gateway.FrontendTranslator, emit func(agent_gateway.FrontendEvent) error) error {
	if alreadyFinalized {
		return runtimeErr
	}
	status := ExecutionFailed
	errorCode := "RUNTIME_FAILED"
	message := "The assistant could not complete this request. Please try again."
	switch {
	case runCtx.Err() == context.Canceled || errors.Is(runtimeErr, context.Canceled):
		status = ExecutionCancelled
		errorCode = "CLIENT_DISCONNECTED"
	case runCtx.Err() == context.DeadlineExceeded || errors.Is(runtimeErr, context.DeadlineExceeded):
		status = ExecutionTimedOut
		errorCode = "TIMEOUT"
		message = "The assistant request timed out. Please try again."
	case errors.Is(runtimeErr, ErrResponseTooLarge):
		errorCode = "RESPONSE_TOO_LARGE"
		message = "The assistant response was too large to process."
	case errors.Is(runtimeErr, ErrEmptyResponse):
		errorCode = "EMPTY_RESPONSE"
		message = "The assistant returned no answer. Please try again."
	case errors.Is(runtimeErr, agent_gateway.ErrInvalidEvent):
		errorCode = "INVALID_RUNTIME_EVENT"
	case errors.Is(runtimeErr, agent_gateway.ErrRuntimeUnavailable):
		errorCode = "RUNTIME_UNAVAILABLE"
	}

	persistErr := s.fail(parent, pending, status, errorCode, partial, metadata)
	if status != ExecutionCancelled {
		for _, event := range translator.Fail(message) {
			if err := emit(event); err != nil {
				persistErr = errors.Join(persistErr, err)
				break
			}
		}
	}
	return errors.Join(runtimeErr, persistErr)
}

func executionMetadata(evidence []agent_gateway.Evidence, usage *agent_gateway.Usage) []byte {
	metadata := map[string]any{}
	if len(evidence) > 0 {
		metadata["evidence"] = evidence
	}
	if usage != nil {
		metadata["usage"] = usage
	}
	value, _ := json.Marshal(metadata)
	return value
}

func mergeEvidence(current, incoming []agent_gateway.Evidence) []agent_gateway.Evidence {
	seen := make(map[string]struct{}, len(current)+len(incoming))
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

func defaultErrorCode(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
