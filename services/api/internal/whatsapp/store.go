package whatsapp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	WebhookStatusAccepted  = "accepted"
	WebhookStatusIgnored   = "ignored"
	WebhookStatusDuplicate = "duplicate"

	reasonOwnEcho            = "OWN_ECHO"
	reasonUnsupportedMessage = "UNSUPPORTED_MESSAGE"
	reasonEmptyMessage       = "EMPTY_MESSAGE"
	reasonMessageTooLong     = "MESSAGE_TOO_LONG"
	reasonDuplicateMessage   = "DUPLICATE_MESSAGE"
	reasonUnknownMessage     = "UNKNOWN_PROVIDER_MESSAGE"
	reasonUnsupportedEvent   = "UNSUPPORTED_EVENT"
	reasonUnknownAck         = "UNKNOWN_ACK"
	reasonAckAfterError      = "ACK_AFTER_ERROR"
	reasonAckNoDowngrade     = "ACK_NO_DOWNGRADE"
)

type WebhookResult struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type Ingestor interface {
	Ingest(ctx context.Context, raw []byte, event Webhook) (WebhookResult, error)
}

type Service struct {
	store   *PostgresStore
	session string
}

func NewService(store *PostgresStore, session string) *Service {
	if session == "" {
		session = DefaultSession
	}
	return &Service{store: store, session: session}
}

func (s *Service) Session() string {
	return s.session
}

type PostgresStore struct {
	db *gorm.DB
}

func NewPostgresStore(db *gorm.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// Ingest persists one already-authenticated WAHA webhook atomically. Duplicate
// event IDs return the existing result without mutating state.
func (s *Service) Ingest(ctx context.Context, raw []byte, event Webhook) (WebhookResult, error) {
	var result WebhookResult
	err := s.store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var insertedEvent struct {
			ID uuid.UUID
		}
		if err := tx.Raw(`
			INSERT INTO webhook_events (provider, provider_event_id, signature_valid, payload, status)
			VALUES (?, ?, true, ?::jsonb, 'processing')
			ON CONFLICT (provider, provider_event_id) DO NOTHING
			RETURNING id`, ProviderWAHA, event.ID, string(raw)).Scan(&insertedEvent).Error; err != nil {
			return fmt.Errorf("persist webhook event: %w", err)
		}
		eventID := insertedEvent.ID
		if eventID == uuid.Nil {
			result = WebhookResult{Status: WebhookStatusDuplicate}
			return nil
		}

		ignore := func(reason string) error {
			if err := markWebhookEvent(tx, eventID, "ignored", reason); err != nil {
				return err
			}
			result = WebhookResult{Status: WebhookStatusIgnored, Reason: reason}
			return nil
		}
		processed := func() error {
			if err := markWebhookEvent(tx, eventID, "processed", ""); err != nil {
				return err
			}
			result = WebhookResult{Status: WebhookStatusAccepted}
			return nil
		}

		var channel struct {
			ID     uuid.UUID
			Status string
		}
		if err := tx.Raw(`
			SELECT id, status FROM channels
			WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'
			FOR UPDATE`).Scan(&channel).Error; err != nil {
			return fmt.Errorf("load whatsapp channel: %w", err)
		}
		if channel.ID == uuid.Nil {
			return errors.New("whatsapp waha channel is not configured")
		}

		switch event.Event {
		case EventMessage:
			message := event.Message
			if message == nil {
				return ignore(reasonUnsupportedMessage)
			}
			reason := messageIgnoreReason(*message)
			if reason != "" {
				return ignore(reason)
			}
			var existing struct {
				ID uuid.UUID
			}
			if err := tx.Raw(`
				SELECT id FROM messages
				WHERE channel_id = ? AND provider_message_id = ?`,
				channel.ID, message.ID).Scan(&existing).Error; err != nil {
				return fmt.Errorf("check duplicate whatsapp message: %w", err)
			}
			if existing.ID != uuid.Nil {
				return ignore(reasonDuplicateMessage)
			}
			body := strings.TrimSpace(message.Body)
			contactID, err := upsertContact(tx, channel.ID, message.From)
			if err != nil {
				return err
			}
			conversationID, err := ensureConversation(tx, channel.ID, contactID)
			if err != nil {
				return err
			}
			metadata, _ := json.Marshal(map[string]any{
				"provider":           ProviderWAHA,
				"provider_timestamp": message.Timestamp.Unix(),
				"webhook_event_id":   event.ID,
			})
			var inserted struct {
				ID        uuid.UUID
				CreatedAt time.Time
			}
			if err := tx.Raw(`
				INSERT INTO messages (
					conversation_id, channel_id, direction, sender_type, content_type,
					content, provider_message_id, status, metadata
				)
				VALUES (?, ?, 'inbound', 'contact', 'text', ?, ?, 'queued', ?::jsonb)
				ON CONFLICT (channel_id, provider_message_id) WHERE provider_message_id IS NOT NULL DO NOTHING
				RETURNING id, created_at`,
				conversationID, channel.ID, body, message.ID, string(metadata),
			).Scan(&inserted).Error; err != nil {
				return fmt.Errorf("persist inbound whatsapp message: %w", err)
			}
			if inserted.ID == uuid.Nil {
				return ignore(reasonDuplicateMessage)
			}
			if err := tx.Exec(`
				UPDATE conversations SET last_message_at = ? WHERE id = ?`,
				inserted.CreatedAt, conversationID).Error; err != nil {
				return fmt.Errorf("update whatsapp conversation activity: %w", err)
			}
			if err := tx.Exec(`
				INSERT INTO whatsapp_inbound_jobs (webhook_event_id, message_id, conversation_id)
				VALUES (?, ?, ?)`, eventID, inserted.ID, conversationID).Error; err != nil {
				return fmt.Errorf("queue whatsapp inbound job: %w", err)
			}
			return processed()

		case EventMessageAck:
			return s.processAck(tx, eventID, channel.ID, event, ignore, processed)

		case EventSessionStatus:
			status := "disconnected"
			if event.SessionStatus != nil && event.SessionStatus.Status == "WORKING" {
				status = "active"
			}
			if err := tx.Exec(`
				UPDATE channels SET status = ?
				WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`,
				status).Error; err != nil {
				return fmt.Errorf("update whatsapp session status: %w", err)
			}
			return processed()

		default:
			return ignore(reasonUnsupportedEvent)
		}
	})
	if err != nil {
		return WebhookResult{}, err
	}
	return result, nil
}

func (s *Service) processAck(
	tx *gorm.DB,
	eventID, channelID uuid.UUID,
	event Webhook,
	ignore func(string) error,
	processed func() error,
) error {
	ack := event.Ack
	if ack == nil {
		return ignore(reasonUnknownAck)
	}
	var row struct {
		MessageID     uuid.UUID
		MessageStatus string
		OutboxID      uuid.UUID
		OutboxStatus  string
	}
	err := tx.Raw(`
		SELECT m.id AS message_id, m.status AS message_status,
			o.id AS outbox_id, o.status AS outbox_status
		FROM messages AS m
		JOIN message_outbox AS o ON o.message_id = m.id
		WHERE m.channel_id = ? AND m.provider_message_id = ? AND m.direction = 'outbound'
		FOR UPDATE OF m, o`, channelID, ack.ID).Scan(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("load ack target message: %w", err)
	}
	if row.MessageID == uuid.Nil {
		return ignore(reasonUnknownMessage)
	}

	ackName := strings.ToUpper(strings.TrimSpace(ack.AckName))
	if ackName == "PENDING" {
		return ignore(reasonUnknownAck)
	}
	targetStatus, targetRank, known := ackTarget(ackName)
	failed := row.MessageStatus == "failed" || row.OutboxStatus == "failed" || row.OutboxStatus == "dead_lettered"
	currentRank, rankErr := deliveryRank(tx, row.OutboxID, row.OutboxStatus)
	if rankErr != nil {
		return rankErr
	}
	providerResponse, _ := json.Marshal(map[string]any{"ack": ack.Ack, "ack_name": ackName})

	if ackName == "ERROR" {
		if failed || currentRank > 1 {
			return ignore(reasonAckAfterError)
		}
		if err := tx.Exec(`UPDATE messages SET status = 'failed' WHERE id = ?`, row.MessageID).Error; err != nil {
			return fmt.Errorf("mark whatsapp message failed: %w", err)
		}
		if err := tx.Exec(`
			UPDATE message_outbox SET status = 'failed', last_error = 'DELIVERY_FAILED',
				lease_owner = NULL, lease_expires_at = NULL
			WHERE id = ?`, row.OutboxID).Error; err != nil {
			return fmt.Errorf("mark whatsapp outbox failed: %w", err)
		}
		if err := tx.Exec(`
			INSERT INTO message_deliveries (outbox_id, provider_message_id, status, provider_response, error_code)
			VALUES (?, ?, 'failed', ?::jsonb, 'DELIVERY_FAILED')`,
			row.OutboxID, ack.ID, string(providerResponse)).Error; err != nil {
			return fmt.Errorf("persist whatsapp failure ack: %w", err)
		}
		return processed()
	}
	if !known {
		return ignore(reasonUnknownAck)
	}
	if failed {
		return ignore(reasonAckAfterError)
	}
	if currentRank >= targetRank {
		return ignore(reasonAckNoDowngrade)
	}
	if err := tx.Exec(`UPDATE messages SET status = ? WHERE id = ?`, targetStatus, row.MessageID).Error; err != nil {
		return fmt.Errorf("update whatsapp delivery status: %w", err)
	}
	if err := tx.Exec(`
		INSERT INTO message_deliveries (outbox_id, provider_message_id, status, provider_response)
		VALUES (?, ?, ?, ?::jsonb)`,
		row.OutboxID, ack.ID, targetStatus, string(providerResponse)).Error; err != nil {
		return fmt.Errorf("persist whatsapp delivery ack: %w", err)
	}
	return processed()
}

func ackTarget(ackName string) (string, int, bool) {
	switch ackName {
	case "SERVER":
		return "sent", 2, true
	case "DEVICE", "PLAYED":
		return "delivered", 3, true
	case "READ":
		return "read", 4, true
	default:
		return "", 0, false
	}
}

func deliveryRank(tx *gorm.DB, outboxID uuid.UUID, outboxStatus string) (int, error) {
	var rank int
	if err := tx.Raw(`
		SELECT COALESCE(MAX(CASE status
			WHEN 'accepted' THEN 1
			WHEN 'sent' THEN 2
			WHEN 'delivered' THEN 3
			WHEN 'read' THEN 4
			WHEN 'failed' THEN 5
			ELSE 0 END), 0)
		FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&rank).Error; err != nil {
		return 0, fmt.Errorf("load whatsapp delivery rank: %w", err)
	}
	if rank == 0 && outboxStatus == "sent" {
		rank = 1
	}
	return rank, nil
}

func messageIgnoreReason(message MessagePayload) string {
	if message.FromMe {
		return reasonOwnEcho
	}
	if message.HasMedia || (message.Type != "" && message.Type != "text" && message.Type != "chat") {
		return reasonUnsupportedMessage
	}
	body := strings.TrimSpace(message.Body)
	if body == "" {
		return reasonEmptyMessage
	}
	if !validMessageRunes(body) || utf8.RuneCountInString(body) > MaxProviderMessageRunes {
		return reasonMessageTooLong
	}
	return ""
}

func markWebhookEvent(tx *gorm.DB, eventID uuid.UUID, status, errorCode string) error {
	if err := tx.Exec(`
		UPDATE webhook_events
		SET status = ?, processed_at = now(), error_code = NULLIF(?, '')
		WHERE id = ?`, status, errorCode, eventID).Error; err != nil {
		return fmt.Errorf("update webhook event outcome: %w", err)
	}
	return nil
}

func upsertContact(tx *gorm.DB, channelID uuid.UUID, address string) (uuid.UUID, error) {
	var inserted struct {
		ID uuid.UUID
	}
	if err := tx.Raw(`
		INSERT INTO contacts (channel_id, provider_address)
		VALUES (?, ?)
		ON CONFLICT (channel_id, provider_address) WHERE deleted_at IS NULL
		DO UPDATE SET updated_at = now()
		RETURNING id`, channelID, address).Scan(&inserted).Error; err != nil {
		return uuid.Nil, fmt.Errorf("ensure whatsapp contact: %w", err)
	}
	if inserted.ID == uuid.Nil {
		return uuid.Nil, errors.New("ensure whatsapp contact: empty id")
	}
	return inserted.ID, nil
}

func ensureConversation(tx *gorm.DB, channelID, contactID uuid.UUID) (uuid.UUID, error) {
	var existing struct {
		ID uuid.UUID
	}
	if err := tx.Raw(`
		SELECT id FROM conversations
		WHERE channel_id = ? AND contact_id = ? AND status = 'active'
		ORDER BY created_at DESC, id DESC
		LIMIT 1
		FOR UPDATE`, channelID, contactID).Scan(&existing).Error; err != nil {
		return uuid.Nil, fmt.Errorf("load whatsapp conversation: %w", err)
	}
	if existing.ID != uuid.Nil {
		return existing.ID, nil
	}
	var created struct {
		ID uuid.UUID
	}
	if err := tx.Raw(`
		INSERT INTO conversations (channel_id, contact_id, status)
		VALUES (?, ?, 'active')
		RETURNING id`, channelID, contactID).Scan(&created).Error; err != nil {
		return uuid.Nil, fmt.Errorf("create whatsapp conversation: %w", err)
	}
	return created.ID, nil
}
