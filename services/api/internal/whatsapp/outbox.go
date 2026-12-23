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
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
	ticker := time.NewTicker(d.config.Interval)
	defer ticker.Stop()
	for {
		if _, err := d.ProcessOnce(ctx); err != nil && ctx.Err() == nil {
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
		var candidateValues []string
		if err := tx.Table("message_outbox").
			Select("id").
			Where("status = 'processing' AND lease_expires_at IS NOT NULL AND lease_expires_at <= now()").
			Order("lease_expires_at, id").
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Scan(&candidateValues).Error; err != nil {
			return fmt.Errorf("select expired outbox leases: %w", err)
		}
		for _, idValue := range candidateValues {
			id, err := uuid.Parse(idValue)
			if err != nil {
				return fmt.Errorf("parse expired outbox id: %w", err)
			}
			var row struct {
				MessageID uuid.UUID
			}
			if err := tx.Raw(`
				UPDATE message_outbox
				SET status = 'dead_lettered', last_error = ?, lease_owner = NULL, lease_expires_at = NULL
				WHERE id = ? AND status = 'processing' AND lease_expires_at <= now()
				RETURNING message_id`, CodeDeliveryAmbiguous, id).Scan(&row).Error; err != nil {
				return fmt.Errorf("expire outbox lease: %w", err)
			}
			if row.MessageID == uuid.Nil {
				continue
			}
			if err := insertFailedDelivery(tx, id, nil, CodeDeliveryAmbiguous, map[string]any{"reason": "lease_expired"}); err != nil {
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
	err := d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var idValues []string
		if err := tx.Table("message_outbox").
			Select("id").
			Where("status = 'pending' AND available_at <= now()").
			Order("available_at, id").
			Limit(d.config.Batch).
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Scan(&idValues).Error; err != nil {
			return fmt.Errorf("select pending outbox rows: %w", err)
		}
		for _, idValue := range idValues {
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
		return nil
	})
	if err != nil {
		return nil, err
	}
	return attempts, nil
}

func (d *OutboxDispatcher) dispatch(ctx context.Context, attempt OutboxAttempt) error {
	fenced, err := d.fenceBeforeSend(ctx, attempt)
	if err != nil {
		return err
	}
	if fenced {
		return nil
	}
	if strings.TrimSpace(attempt.Recipient) == "" || strings.TrimSpace(attempt.Text) == "" {
		return d.finishRejected(ctx, attempt, CodeDeliveryRejected)
	}
	requestCtx, cancel := context.WithTimeout(ctx, d.config.RequestTimeout)
	defer cancel()
	result, err := d.client.SendText(requestCtx, attempt.Recipient, attempt.Text)
	resultCtx, resultCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer resultCancel()
	if err == nil {
		return d.finishSent(resultCtx, attempt, result)
	}
	var sendErr *SendError
	if !errors.As(err, &sendErr) {
		return d.finishAmbiguous(resultCtx, attempt, CodeDeliveryAmbiguous, map[string]any{"reason": "unclassified_send_error"})
	}
	if sendErr.StatusCode == http.StatusTooManyRequests || sendErr.StatusCode == http.StatusServiceUnavailable {
		return d.finishRetry(resultCtx, attempt, CodeDeliveryRetryable, map[string]any{"http_status": sendErr.StatusCode})
	}
	switch sendErr.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity:
		return d.finishRejected(resultCtx, attempt, CodeDeliveryRejected)
	}
	if sendErr.Wrote || sendErr.StatusCode != 0 {
		return d.finishAmbiguous(resultCtx, attempt, CodeDeliveryAmbiguous, map[string]any{"http_status": sendErr.StatusCode})
	}
	if ctx.Err() != nil {
		return d.finishRetry(resultCtx, attempt, CodeDeliveryRetryable, map[string]any{"reason": "shutdown"})
	}
	return d.finishRetry(resultCtx, attempt, CodeDeliveryRetryable, nil)
}

func (d *OutboxDispatcher) fenceBeforeSend(ctx context.Context, attempt OutboxAttempt) (bool, error) {
	fenced := false
	err := d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
			WHERE o.id = ? FOR UPDATE OF o, m, c`,
			attempt.ID).Scan(&row).Error; err != nil {
			return fmt.Errorf("load outbox fence state: %w", err)
		}
		if row.Status != "processing" || row.FencingGeneration != attempt.FencingGeneration ||
			row.LeaseOwner == nil || *row.LeaseOwner != attempt.LeaseOwner {
			return ErrOutboxLeaseLost
		}
		if row.SenderType != "agent" {
			return nil
		}
		if row.HandlingMode == "ai" && (row.RunRevision == nil || *row.RunRevision == row.HandlingRevision) {
			return nil
		}
		if err := tx.Exec(`
			UPDATE message_outbox
			SET status = 'cancelled', lease_owner = NULL, lease_expires_at = NULL
			WHERE id = ? AND status = 'processing' AND fencing_generation = ? AND lease_owner = ?`,
			attempt.ID, attempt.FencingGeneration, attempt.LeaseOwner).Error; err != nil {
			return fmt.Errorf("cancel fenced outbox row: %w", err)
		}
		fenced = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return fenced, nil
}

func (d *OutboxDispatcher) finishSent(ctx context.Context, attempt OutboxAttempt, result SendTextResult) error {
	return d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
	})
}

func (d *OutboxDispatcher) finishRejected(ctx context.Context, attempt OutboxAttempt, code string) error {
	return d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
	})
}

func (d *OutboxDispatcher) finishAmbiguous(ctx context.Context, attempt OutboxAttempt, code string, details map[string]any) error {
	return d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
	})
}

func (d *OutboxDispatcher) finishRetry(ctx context.Context, attempt OutboxAttempt, code string, details map[string]any) error {
	exhausted := attempt.Attempts >= d.config.MaxAttempts
	lastError := code
	if exhausted {
		lastError = CodeDeliveryRetryExhausted
	}
	availableAt := time.Now().UTC().Add(retryBackoff(attempt.Attempts, d.config.RetryInterval))
	return d.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
	})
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
