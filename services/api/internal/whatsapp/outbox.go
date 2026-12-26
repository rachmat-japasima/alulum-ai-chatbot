package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
	"gorm.io/gorm"
)

const (
	DeliveryAccepted  = "accepted"
	DeliverySent      = "sent"
	DeliveryDelivered = "delivered"
	DeliveryRead      = "read"
	DeliveryFailed    = "failed"

	CodeDeliveryRejected       = "DELIVERY_REJECTED"
	CodeDeliveryAmbiguous      = "DELIVERY_AMBIGUOUS"
	CodeDeliveryRetryable      = "DELIVERY_RETRYABLE"
	CodeDeliveryRetryExhausted = "DELIVERY_RETRY_EXHAUSTED"
)

var ErrOutboxLeaseLost = errors.New("outbox lease was lost")

type SendTextResult struct {
	ProviderMessageID string
	Status            string
}

type SendError struct {
	Wrote      bool
	StatusCode int
	Err        error
}

func (e *SendError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("waha sendText returned HTTP %d", e.StatusCode)
	}
	if e.Err != nil {
		return "waha sendText failed: " + e.Err.Error()
	}
	return "waha sendText failed"
}

func (e *SendError) Unwrap() error { return e.Err }

type WAHAClient struct {
	baseURL    *url.URL
	apiKey     string
	session    string
	httpClient *http.Client
}

func NewWAHAClient(rawBaseURL, apiKey, session string, timeout time.Duration) (*WAHAClient, error) {
	baseURL, err := url.Parse(strings.TrimRight(strings.TrimSpace(rawBaseURL), "/"))
	if err != nil || baseURL.Host == "" || (baseURL.Scheme != "http" && baseURL.Scheme != "https") {
		return nil, errors.New("WAHA_BASE_URL must be an absolute http or https URL")
	}
	if strings.TrimSpace(session) == "" {
		return nil, errors.New("WAHA_SESSION is required")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &WAHAClient{
		baseURL:    baseURL,
		apiKey:     apiKey,
		session:    session,
		httpClient: &http.Client{Timeout: timeout, Transport: transport},
	}, nil
}

// SendText posts one session-scoped WAHA sendText request. The trace callback
// records exactly whether request bytes reached the wire before an error, which
// is the safe retry versus ambiguous-delivery boundary.
func (c *WAHAClient) SendText(ctx context.Context, recipient, text string) (SendTextResult, error) {
	payload, err := json.Marshal(map[string]string{
		"session": c.session,
		"chatId":  recipient,
		"text":    text,
	})
	if err != nil {
		return SendTextResult{}, &SendError{Wrote: false, Err: err}
	}
	endpoint := c.baseURL.ResolveReference(&url.URL{Path: strings.TrimRight(c.baseURL.Path, "/") + "/api/sendText"})
	var wrote atomic.Bool
	trace := &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) },
	}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return SendTextResult{}, &SendError{Wrote: false, Err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		request.Header.Set("X-Api-Key", c.apiKey)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return SendTextResult{}, &SendError{Wrote: wrote.Load(), Err: err}
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return SendTextResult{}, &SendError{Wrote: true, StatusCode: response.StatusCode}
	}
	var decoded struct {
		ID  string `json:"id"`
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	_ = json.Unmarshal(body, &decoded)
	providerID := decoded.ID
	if providerID == "" {
		providerID = decoded.Key.ID
	}
	return SendTextResult{ProviderMessageID: providerID, Status: "accepted"}, nil
}

type OutboxConfig struct {
	Owner          string
	Batch          int
	Interval       time.Duration
	Lease          time.Duration
	RetryInterval  time.Duration
	MaxAttempts    int
	RequestTimeout time.Duration
	Logger         *slog.Logger
	Metrics        *observability.WorkerTracker
}

type OutboxDispatcher struct {
	store  *PostgresStore
	client *WAHAClient
	config OutboxConfig
}

func NewOutboxDispatcher(store *PostgresStore, client *WAHAClient, config OutboxConfig) (*OutboxDispatcher, error) {
	if store == nil || store.db == nil {
		return nil, errors.New("outbox store is required")
	}
	if client == nil {
		return nil, errors.New("waha client is required")
	}
	if strings.TrimSpace(config.Owner) == "" {
		return nil, errors.New("outbox owner is required")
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
	if config.RequestTimeout <= 0 {
		config.RequestTimeout = 10 * time.Second
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &OutboxDispatcher{store: store, client: client, config: config}, nil
}

type OutboxAttempt struct {
	ID                uuid.UUID
	MessageID         uuid.UUID
	IdempotencyKey    string
	Recipient         string
	Text              string
	Attempts          int
	FencingGeneration int64
	LeaseOwner        string
}

func (d *OutboxDispatcher) Run(ctx context.Context) {
	d.config.Metrics.Start()
	ticker := time.NewTicker(d.config.Interval)
	defer ticker.Stop()
	for {
		processed, err := d.ProcessOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		d.config.Metrics.Record(processed, err)
		if err != nil {
			d.config.Logger.ErrorContext(ctx, "whatsapp_outbox_scan_failed", "owner", d.config.Owner, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *OutboxDispatcher) ProcessOnce(ctx context.Context) (int, error) {
	if err := d.SweepExpired(ctx); err != nil {
		return 0, err
	}
	attempts, err := d.claim(ctx)
	if err != nil {
		return 0, err
	}
	var failures []error
	for _, attempt := range attempts {
		if err := d.dispatch(ctx, attempt); err != nil && !errors.Is(err, ErrOutboxLeaseLost) {
			failures = append(failures, err)
		}
	}
	return len(attempts), errors.Join(failures...)
}

// SweepExpired marks processing rows whose lease expired as permanently
// ambiguous; they are never reclaimed or resent.
func (d *OutboxDispatcher) SweepExpired(ctx context.Context) error {
	return d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var candidates []struct {
			ID             uuid.UUID
			MessageID      uuid.UUID
			ConversationID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT o.id, o.message_id, m.conversation_id
			FROM message_outbox AS o
			JOIN messages AS m ON m.id = o.message_id
			WHERE o.status = 'processing' AND o.lease_expires_at IS NOT NULL AND o.lease_expires_at <= now()
			ORDER BY o.lease_expires_at, o.id`).Scan(&candidates).Error; err != nil {
			return fmt.Errorf("select expired outbox leases: %w", err)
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
			var row struct {
				MessageID uuid.UUID
			}
			if err := tx.Raw(`
				UPDATE message_outbox
				SET status = 'dead_lettered', last_error = ?, lease_owner = NULL, lease_expires_at = NULL
				WHERE id = ? AND status = 'processing' AND lease_expires_at <= now()
				RETURNING message_id`, CodeDeliveryAmbiguous, candidate.ID).Scan(&row).Error; err != nil {
				return fmt.Errorf("expire outbox lease: %w", err)
			}
			if row.MessageID == uuid.Nil {
				continue
			}
			if err := insertFailedDelivery(tx, candidate.ID, nil, CodeDeliveryAmbiguous, map[string]any{"reason": "lease_expired"}); err != nil {
				return err
			}
			if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", row.MessageID).Error; err != nil {
				return fmt.Errorf("fail expired outbox message: %w", err)
			}
		}
		return nil
	})
}

func (d *OutboxDispatcher) claim(ctx context.Context) ([]OutboxAttempt, error) {
	attempts := make([]OutboxAttempt, 0, d.config.Batch)
	now := time.Now().UTC()
	leaseExpires := now.Add(d.config.Lease)
	candidateLimit := d.config.Batch * 8
	if candidateLimit < 32 {
		candidateLimit = 32
	}
	err := d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Conversation-row-first: discover candidate conversations without
		// locking, then lock each conversation with SKIP LOCKED before claiming
		// its outbox rows. Concurrent workers therefore pick disjoint
		// conversations and never lock outbox rows before their conversation.
		var conversationValues []string
		if err := tx.Raw(`
			SELECT m.conversation_id
			FROM message_outbox AS o
			JOIN messages AS m ON m.id = o.message_id
			WHERE o.status = 'pending' AND o.available_at <= now()
			GROUP BY m.conversation_id
			ORDER BY MIN(o.available_at), MIN(o.id::text)
			LIMIT ?`, candidateLimit).Scan(&conversationValues).Error; err != nil {
			return fmt.Errorf("select pending outbox conversations: %w", err)
		}
		for _, conversationValue := range conversationValues {
			if len(attempts) >= d.config.Batch {
				break
			}
			conversationID, err := uuid.Parse(conversationValue)
			if err != nil {
				return fmt.Errorf("parse outbox conversation id: %w", err)
			}
			var locked struct {
				ID uuid.UUID
			}
			if err := tx.Raw(`
				SELECT id FROM conversations WHERE id = ? FOR UPDATE SKIP LOCKED`,
				conversationID).Scan(&locked).Error; err != nil {
				return fmt.Errorf("lock outbox conversation: %w", err)
			}
			if locked.ID == uuid.Nil {
				continue
			}
			for len(attempts) < d.config.Batch {
				var idValue string
				if err := tx.Raw(`
					SELECT o.id
					FROM message_outbox AS o
					JOIN messages AS m ON m.id = o.message_id
					WHERE m.conversation_id = ? AND o.status = 'pending' AND o.available_at <= now()
					ORDER BY o.available_at, o.id
					LIMIT 1
					FOR UPDATE OF o`, conversationID).Scan(&idValue).Error; err != nil {
					return fmt.Errorf("select pending outbox row: %w", err)
				}
				if idValue == "" {
					break
				}
				id, err := uuid.Parse(idValue)
				if err != nil {
					return fmt.Errorf("parse pending outbox id: %w", err)
				}
				var row struct {
					ID                uuid.UUID
					MessageID         uuid.UUID
					IdempotencyKey    string
					Payload           []byte
					Attempts          int
					FencingGeneration int64
					LeaseOwner        string
				}
				if err := tx.Raw(`
					UPDATE message_outbox
					SET status = 'processing', lease_owner = ?, lease_expires_at = ?,
						fencing_generation = fencing_generation + 1, attempts = attempts + 1
					WHERE id = ? AND status = 'pending' AND available_at <= now()
					RETURNING id, message_id, idempotency_key, payload, attempts, fencing_generation, lease_owner`,
					d.config.Owner, leaseExpires, id).Scan(&row).Error; err != nil {
					return fmt.Errorf("claim outbox row: %w", err)
				}
				if row.ID == uuid.Nil {
					continue
				}
				var payload struct {
					Recipient string `json:"recipient"`
					Text      string `json:"text"`
				}
				_ = json.Unmarshal(row.Payload, &payload)
				attempts = append(attempts, OutboxAttempt{
					ID: row.ID, MessageID: row.MessageID, IdempotencyKey: row.IdempotencyKey,
					Recipient: payload.Recipient, Text: payload.Text,
					Attempts: row.Attempts, FencingGeneration: row.FencingGeneration,
					LeaseOwner: row.LeaseOwner,
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return attempts, nil
}

func (d *OutboxDispatcher) dispatch(ctx context.Context, attempt OutboxAttempt) error {
	conversationID, err := d.conversationIDForMessage(ctx, attempt.MessageID)
	if err != nil {
		return err
	}
	if conversationID == uuid.Nil {
		return ErrOutboxLeaseLost
	}
	// Hold the conversation row lock across fence check, provider call, and
	// terminal state write so takeover cannot commit between fence and send.
	// The transaction context is detached from shutdown cancellation so an
	// already-started provider send always persists its outcome.
	txCtx, txCancel := context.WithTimeout(context.WithoutCancel(ctx), d.config.RequestTimeout+10*time.Second)
	defer txCancel()
	tx := d.store.db.WithContext(txCtx).Begin()
	if tx.Error != nil {
		return fmt.Errorf("begin outbox dispatch: %w", tx.Error)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback().Error
		}
	}()
	var locked struct {
		ID uuid.UUID
	}
	if err := tx.Raw(`SELECT id FROM conversations WHERE id = ? FOR UPDATE`, conversationID).Scan(&locked).Error; err != nil {
		return fmt.Errorf("lock outbox conversation: %w", err)
	}
	if locked.ID == uuid.Nil {
		return ErrOutboxLeaseLost
	}
	fenced, err := d.fenceBeforeSendTx(tx, attempt)
	if err != nil {
		return err
	}
	if fenced {
		if err := tx.Commit().Error; err != nil {
			return fmt.Errorf("commit fenced outbox: %w", err)
		}
		committed = true
		return nil
	}
	if strings.TrimSpace(attempt.Recipient) == "" || strings.TrimSpace(attempt.Text) == "" {
		if err := d.finishRejectedTx(tx, attempt, CodeDeliveryRejected); err != nil {
			return err
		}
		return commitOutboxTx(tx, &committed)
	}
	requestCtx, cancel := context.WithTimeout(ctx, d.config.RequestTimeout)
	result, sendErr := d.client.SendText(requestCtx, attempt.Recipient, attempt.Text)
	cancel()
	var finishErr error
	if sendErr == nil {
		finishErr = d.finishSentTx(tx, attempt, result)
	} else {
		var sendError *SendError
		switch {
		case !errors.As(sendErr, &sendError):
			finishErr = d.finishAmbiguousTx(tx, attempt, CodeDeliveryAmbiguous, map[string]any{"reason": "unclassified_send_error"})
		case sendError.StatusCode == http.StatusTooManyRequests || sendError.StatusCode == http.StatusServiceUnavailable:
			finishErr = d.finishRetryTx(tx, attempt, CodeDeliveryRetryable, map[string]any{"http_status": sendError.StatusCode})
		case sendError.StatusCode == http.StatusBadRequest || sendError.StatusCode == http.StatusUnauthorized ||
			sendError.StatusCode == http.StatusForbidden || sendError.StatusCode == http.StatusNotFound ||
			sendError.StatusCode == http.StatusUnprocessableEntity:
			finishErr = d.finishRejectedTx(tx, attempt, CodeDeliveryRejected)
		case sendError.Wrote || sendError.StatusCode != 0:
			finishErr = d.finishAmbiguousTx(tx, attempt, CodeDeliveryAmbiguous, map[string]any{"http_status": sendError.StatusCode})
		case ctx.Err() != nil:
			finishErr = d.finishRetryTx(tx, attempt, CodeDeliveryRetryable, map[string]any{"reason": "shutdown"})
		default:
			finishErr = d.finishRetryTx(tx, attempt, CodeDeliveryRetryable, nil)
		}
	}
	if finishErr != nil {
		return finishErr
	}
	return commitOutboxTx(tx, &committed)
}

func commitOutboxTx(tx *gorm.DB, committed *bool) error {
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("commit outbox outcome: %w", err)
	}
	*committed = true
	return nil
}

func (d *OutboxDispatcher) conversationIDForMessage(ctx context.Context, messageID uuid.UUID) (uuid.UUID, error) {
	var row struct {
		ConversationID uuid.UUID
	}
	if err := d.store.db.WithContext(ctx).Raw(`
		SELECT conversation_id FROM messages WHERE id = ?`, messageID).Scan(&row).Error; err != nil {
		return uuid.Nil, fmt.Errorf("resolve outbox conversation: %w", err)
	}
	return row.ConversationID, nil
}

func lockConversations(tx *gorm.DB, values []uuid.UUID) (map[uuid.UUID]bool, error) {
	unique := make(map[uuid.UUID]struct{}, len(values))
	for _, value := range values {
		if value != uuid.Nil {
			unique[value] = struct{}{}
		}
	}
	ids := make([]uuid.UUID, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	locked := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		var row struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`
			SELECT id FROM conversations WHERE id = ? FOR UPDATE SKIP LOCKED`, id).Scan(&row).Error; err != nil {
			return nil, fmt.Errorf("lock conversation: %w", err)
		}
		if row.ID != uuid.Nil {
			locked[id] = true
		}
	}
	return locked, nil
}

func (d *OutboxDispatcher) withAttemptTx(ctx context.Context, attempt OutboxAttempt, fn func(tx *gorm.DB) error) error {
	conversationID, err := d.conversationIDForMessage(ctx, attempt.MessageID)
	if err != nil {
		return err
	}
	if conversationID == uuid.Nil {
		return ErrOutboxLeaseLost
	}
	return d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`SELECT id FROM conversations WHERE id = ? FOR UPDATE`, conversationID).Scan(&locked).Error; err != nil {
			return fmt.Errorf("lock outbox conversation: %w", err)
		}
		if locked.ID == uuid.Nil {
			return ErrOutboxLeaseLost
		}
		return fn(tx)
	})
}

func (d *OutboxDispatcher) fenceBeforeSendTx(tx *gorm.DB, attempt OutboxAttempt) (bool, error) {
	fenced := false
	var row struct {
		Status            string
		FencingGeneration int64
		LeaseOwner        *string
		SenderType        string
		HandlingMode      string
		HandlingRevision  int64
		RunRevision       *int64
	}
	if err := tx.Raw(`
		SELECT o.status, o.fencing_generation, o.lease_owner,
			m.sender_type, COALESCE(c.handling_mode, 'ai') AS handling_mode,
			c.handling_revision, runs.handling_revision AS run_revision
		FROM message_outbox AS o
		JOIN messages AS m ON m.id = o.message_id
		JOIN conversations AS c ON c.id = m.conversation_id
		LEFT JOIN agent_runs AS runs ON runs.id = m.agent_run_id
		WHERE o.id = ? FOR UPDATE OF o, m`,
		attempt.ID).Scan(&row).Error; err != nil {
		return false, fmt.Errorf("load outbox fence state: %w", err)
	}
	if row.Status != "processing" || row.FencingGeneration != attempt.FencingGeneration ||
		row.LeaseOwner == nil || *row.LeaseOwner != attempt.LeaseOwner {
		return false, ErrOutboxLeaseLost
	}
	if row.SenderType != "agent" {
		return false, nil
	}
	if row.HandlingMode == "ai" && (row.RunRevision == nil || *row.RunRevision == row.HandlingRevision) {
		return false, nil
	}
	if err := tx.Exec(`
		UPDATE message_outbox
		SET status = 'cancelled', lease_owner = NULL, lease_expires_at = NULL
		WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
		attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner).Error; err != nil {
		return false, fmt.Errorf("cancel fenced outbox row: %w", err)
	}
	if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", attempt.MessageID).Error; err != nil {
		return false, fmt.Errorf("fail fenced outbox message: %w", err)
	}
	fenced = true
	return fenced, nil
}

func (d *OutboxDispatcher) finishSent(ctx context.Context, attempt OutboxAttempt, result SendTextResult) error {
	return d.withAttemptTx(ctx, attempt, func(tx *gorm.DB) error {
		return d.finishSentTx(tx, attempt, result)
	})
}

func (d *OutboxDispatcher) finishSentTx(tx *gorm.DB, attempt OutboxAttempt, result SendTextResult) error {
	updated := tx.Exec(`
		UPDATE message_outbox
		SET status = 'sent', lease_owner = NULL, lease_expires_at = NULL, last_error = NULL
		WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
		attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner)
	if updated.Error != nil {
		return fmt.Errorf("mark outbox sent: %w", updated.Error)
	}
	if updated.RowsAffected != 1 {
		return ErrOutboxLeaseLost
	}
	var providerID *string
	if result.ProviderMessageID != "" {
		value := result.ProviderMessageID
		providerID = &value
	}
	providerResponse := map[string]any{"status": DeliveryAccepted}
	if providerID != nil {
		providerResponse["provider_message_id"] = *providerID
	}
	encoded, _ := json.Marshal(providerResponse)
	if err := tx.Exec(`
		INSERT INTO message_deliveries (outbox_id, provider_message_id, status, provider_response)
		VALUES (?, ?, 'accepted', ?::jsonb)`,
		attempt.ID, providerID, string(encoded)).Error; err != nil {
		return fmt.Errorf("persist accepted delivery: %w", err)
	}
	if err := tx.Exec(`
		UPDATE messages SET status = 'sent', provider_message_id = COALESCE(?, provider_message_id)
		WHERE id = ?`, providerID, attempt.MessageID).Error; err != nil {
		return fmt.Errorf("mark outbound message sent: %w", err)
	}
	return nil
}

func (d *OutboxDispatcher) finishRejectedTx(tx *gorm.DB, attempt OutboxAttempt, code string) error {
	updated := tx.Exec(`
		UPDATE message_outbox
		SET status = 'failed', last_error = ?, lease_owner = NULL, lease_expires_at = NULL
		WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
		code, attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner)
	if updated.Error != nil {
		return fmt.Errorf("mark outbox rejected: %w", updated.Error)
	}
	if updated.RowsAffected != 1 {
		return ErrOutboxLeaseLost
	}
	if err := insertFailedDelivery(tx, attempt.ID, nil, code, nil); err != nil {
		return err
	}
	if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", attempt.MessageID).Error; err != nil {
		return fmt.Errorf("fail outbound message: %w", err)
	}
	return nil
}

func (d *OutboxDispatcher) finishAmbiguousTx(tx *gorm.DB, attempt OutboxAttempt, code string, details map[string]any) error {
	updated := tx.Exec(`
		UPDATE message_outbox
		SET status = 'dead_lettered', last_error = ?, lease_owner = NULL, lease_expires_at = NULL
		WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
		code, attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner)
	if updated.Error != nil {
		return fmt.Errorf("mark outbox ambiguous: %w", updated.Error)
	}
	if updated.RowsAffected != 1 {
		return ErrOutboxLeaseLost
	}
	if err := insertFailedDelivery(tx, attempt.ID, nil, code, details); err != nil {
		return err
	}
	if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", attempt.MessageID).Error; err != nil {
		return fmt.Errorf("fail ambiguous outbound message: %w", err)
	}
	return nil
}

func (d *OutboxDispatcher) finishRetryTx(tx *gorm.DB, attempt OutboxAttempt, code string, details map[string]any) error {
	exhausted := attempt.Attempts >= d.config.MaxAttempts
	lastError := code
	if exhausted {
		lastError = CodeDeliveryRetryExhausted
	}
	availableAt := time.Now().UTC().Add(retryBackoff(attempt.Attempts, d.config.RetryInterval))
	var updated *gorm.DB
	if exhausted {
		updated = tx.Exec(`
			UPDATE message_outbox
			SET status = 'dead_lettered', last_error = ?, lease_owner = NULL, lease_expires_at = NULL
			WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
			lastError, attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner)
	} else {
		updated = tx.Exec(`
			UPDATE message_outbox
			SET status = 'pending', available_at = ?, last_error = ?, lease_owner = NULL, lease_expires_at = NULL
			WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
			availableAt, lastError, attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner)
	}
	if updated.Error != nil {
		return fmt.Errorf("schedule outbox retry: %w", updated.Error)
	}
	if updated.RowsAffected != 1 {
		return ErrOutboxLeaseLost
	}
	if err := insertFailedDelivery(tx, attempt.ID, nil, code, details); err != nil {
		return err
	}
	if exhausted {
		if err := tx.Exec("UPDATE messages SET status = 'failed' WHERE id = ?", attempt.MessageID).Error; err != nil {
			return fmt.Errorf("fail exhausted outbound message: %w", err)
		}
	}
	return nil
}

func insertFailedDelivery(tx *gorm.DB, outboxID uuid.UUID, providerMessageID *string, code string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	encoded, _ := json.Marshal(details)
	if err := tx.Exec(`
		INSERT INTO message_deliveries (outbox_id, provider_message_id, status, provider_response, error_code)
		VALUES (?, ?, 'failed', ?::jsonb, ?)`,
		outboxID, providerMessageID, string(encoded), code).Error; err != nil {
		return fmt.Errorf("persist failed delivery: %w", err)
	}
	return nil
}

func retryBackoff(attempt int, base time.Duration) time.Duration {
	multiplier := 1
	switch {
	case attempt <= 1:
		multiplier = 1
	case attempt == 2:
		multiplier = 6
	case attempt == 3:
		multiplier = 24
	default:
		multiplier = 120
	}
	return base * time.Duration(multiplier)
}
