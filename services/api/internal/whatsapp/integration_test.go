package whatsapp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

type whatsappIntegrationEnv struct {
	t          *testing.T
	client     *database.Client
	store      *PostgresStore
	service    *Service
	channelID  uuid.UUID
	original   string
	eventMatch string
}

func newWhatsappIntegrationEnv(t *testing.T) *whatsappIntegrationEnv {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	var channel struct {
		ID     uuid.UUID
		Status string
	}
	if err := client.DB.Raw(`
		SELECT id, status FROM channels
		WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`).Scan(&channel).Error; err != nil {
		t.Fatal(err)
	}
	if channel.ID == uuid.Nil {
		t.Fatal("whatsapp waha channel was not seeded")
	}
	prefix := "itest-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16] + "-"
	store := NewPostgresStore(client.DB)
	env := &whatsappIntegrationEnv{
		t: t, client: client, store: store, service: NewService(store, "default"),
		channelID: channel.ID, original: channel.Status, eventMatch: prefix + "%",
	}
	t.Cleanup(func() {
		db := client.DB
		_ = db.Exec(`DELETE FROM webhook_events WHERE provider_event_id LIKE ?`, prefix+"%")
		_ = db.Exec(`DELETE FROM conversations WHERE contact_id IN (SELECT id FROM contacts WHERE provider_address LIKE ?)`, prefix+"%")
		_ = db.Exec(`DELETE FROM contacts WHERE provider_address LIKE ?`, prefix+"%")
		_ = db.Exec(`UPDATE channels SET status = ? WHERE id = ?`, channel.Status, channel.ID)
		_ = client.Close()
	})
	return env
}

func (e *whatsappIntegrationEnv) id() string {
	return e.eventMatch[:len(e.eventMatch)-1] + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

func (e *whatsappIntegrationEnv) messageRaw(eventID, messageID, address, body string, overrides map[string]any) []byte {
	payload := map[string]any{
		"id": messageID, "from": address, "to": "628000@c.us", "timestamp": 1790000000,
		"fromMe": false, "body": body, "type": "chat", "hasMedia": false,
	}
	for key, value := range overrides {
		if value == nil {
			delete(payload, key)
			continue
		}
		payload[key] = value
	}
	event := map[string]any{
		"id": eventID, "event": "message", "session": "default", "payload": payload,
	}
	return marshalJSON(e.t, event)
}

func (e *whatsappIntegrationEnv) ackRaw(eventID, messageID, ackName string, ack int) []byte {
	return marshalJSON(e.t, map[string]any{
		"id": eventID, "event": "message.ack", "session": "default",
		"payload": map[string]any{"id": messageID, "ack": ack, "ackName": ackName},
	})
}

func (e *whatsappIntegrationEnv) ingest(raw []byte) (WebhookResult, error) {
	event, err := ParseWebhook(raw, "default")
	if err != nil {
		return WebhookResult{}, err
	}
	return e.service.Ingest(context.Background(), raw, event)
}

func (e *whatsappIntegrationEnv) mustIngest(raw []byte) WebhookResult {
	e.t.Helper()
	result, err := e.ingest(raw)
	if err != nil {
		e.t.Fatalf("ingest failed: %v", err)
	}
	return result
}

func (e *whatsappIntegrationEnv) count(query string, args ...any) int64 {
	e.t.Helper()
	var total int64
	if err := e.client.DB.Raw(query, args...).Scan(&total).Error; err != nil {
		e.t.Fatalf("count query failed: %v", err)
	}
	return total
}

func marshalJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func TestIntegrationIngestMessagePersistenceDedupeAndRollback(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	eventID, messageID, address := env.id(), env.id(), env.id()+"@c.us"
	raw := env.messageRaw(eventID, messageID, address, " Halo ", nil)
	if result := env.mustIngest(raw); result.Status != WebhookStatusAccepted || result.Reason != "" {
		t.Fatalf("unexpected ingest result: %+v", result)
	}

	var event struct {
		SignatureValid bool
		Status         string
		ErrorCode      *string
	}
	if err := env.client.DB.Raw(`
		SELECT signature_valid, status, error_code FROM webhook_events
		WHERE provider = 'waha' AND provider_event_id = ?`, eventID).Scan(&event).Error; err != nil {
		t.Fatal(err)
	}
	if !event.SignatureValid || event.Status != "processed" || event.ErrorCode != nil {
		// webhook_events.status stays "processed" (DB row state); HTTP result is "accepted".
		t.Fatalf("unexpected webhook event row: %+v", event)
	}
	contactIDValue := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var value string
		if err := env.client.DB.Raw(query, args...).Scan(&value).Error; err != nil {
			t.Fatal(err)
		}
		parsed, err := uuid.Parse(value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	contactID := contactIDValue(`SELECT id FROM contacts WHERE provider_address = ?`, address)
	if contactID == uuid.Nil {
		t.Fatal("contact missing")
	}
	var conversation struct {
		ID          uuid.UUID
		ChannelID   uuid.UUID
		ContactID   uuid.UUID
		Status      string
		OwnerUserID *uuid.UUID
		UnitID      *uuid.UUID
	}
	if err := env.client.DB.Raw(`
		SELECT id, channel_id, contact_id, status, owner_user_id, education_unit_id
		FROM conversations WHERE contact_id = ?`, contactID).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	conversationID := conversation.ID
	if conversationID == uuid.Nil || conversation.ChannelID != env.channelID || conversation.Status != "active" ||
		conversation.OwnerUserID != nil || conversation.UnitID != nil {
		t.Fatalf("unexpected conversation: %+v", conversation)
	}
	var message struct {
		ID        uuid.UUID
		ChannelID uuid.UUID
		Direction string
		Content   string
		Status    string
	}
	if err := env.client.DB.Raw(`
		SELECT id, channel_id, direction, content, status FROM messages
		WHERE provider_message_id = ?`, messageID).Scan(&message).Error; err != nil {
		t.Fatal(err)
	}
	if message.ID == uuid.Nil || message.Direction != "inbound" || message.Content != "Halo" ||
		message.Status != "queued" || message.ChannelID != env.channelID {
		t.Fatalf("unexpected inbound message: %+v", message)
	}
	var job struct {
		MessageID      uuid.UUID
		ConversationID uuid.UUID
		Status         string
		Attempts       int
		MaxAttempts    int
	}
	if err := env.client.DB.Raw(`
		SELECT message_id, conversation_id, status, attempts, max_attempts
		FROM whatsapp_inbound_jobs WHERE message_id = ?`, message.ID).Scan(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.MessageID != message.ID || job.ConversationID != conversationID || job.Status != "queued" ||
		job.Attempts != 0 || job.MaxAttempts != 5 {
		t.Fatalf("unexpected inbound job: %+v", job)
	}

	if duplicate := env.mustIngest(raw); duplicate.Status != WebhookStatusDuplicate || duplicate.Reason != "" {
		t.Fatalf("duplicate event result: %+v", duplicate)
	}
	if env.count(`SELECT count(*) FROM webhook_events WHERE provider_event_id = ?`, eventID) != 1 ||
		env.count(`SELECT count(*) FROM messages WHERE provider_message_id = ?`, messageID) != 1 ||
		env.count(`SELECT count(*) FROM whatsapp_inbound_jobs WHERE message_id = ?`, message.ID) != 1 {
		t.Fatal("duplicate event mutated persisted rows")
	}

	duplicateMessageEvent := env.id()
	if result := env.mustIngest(env.messageRaw(duplicateMessageEvent, messageID, address, "Halo", nil)); result.Status != WebhookStatusIgnored || result.Reason != reasonDuplicateMessage {
		t.Fatalf("duplicate message result: %+v", result)
	}
	var ignored struct {
		Status    string
		ErrorCode *string
	}
	if err := env.client.DB.Raw(`SELECT status, error_code FROM webhook_events WHERE provider_event_id = ?`, duplicateMessageEvent).Scan(&ignored).Error; err != nil {
		t.Fatal(err)
	}
	if ignored.Status != "ignored" || ignored.ErrorCode == nil || *ignored.ErrorCode != reasonDuplicateMessage {
		t.Fatalf("duplicate message event row: %+v", ignored)
	}
	if env.count(`SELECT count(*) FROM messages WHERE provider_message_id = ?`, messageID) != 1 ||
		env.count(`SELECT count(*) FROM whatsapp_inbound_jobs WHERE message_id = ?`, message.ID) != 1 {
		t.Fatal("duplicate message created extra rows")
	}

	concurrentEvent, concurrentMessage, concurrentAddress := env.id(), env.id(), env.id()+"@c.us"
	concurrentRaw := env.messageRaw(concurrentEvent, concurrentMessage, concurrentAddress, "concurrent", nil)
	const workers = 8
	results := make(chan WebhookResult, workers)
	errs := make(chan error, workers)
	start := make(chan struct{})
	var wait sync.WaitGroup
	for i := 0; i < workers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			result, err := env.ingest(concurrentRaw)
			results <- result
			errs <- err
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ingest error: %v", err)
		}
	}
	processed, duplicate := 0, 0
	for result := range results {
		switch result.Status {
		case WebhookStatusAccepted:
			processed++
		case WebhookStatusDuplicate:
			duplicate++
		default:
			t.Fatalf("unexpected concurrent result: %+v", result)
		}
	}
	if processed != 1 || duplicate != workers-1 {
		t.Fatalf("concurrent accepted=%d duplicate=%d", processed, duplicate)
	}
	if env.count(`SELECT count(*) FROM messages WHERE provider_message_id = ?`, concurrentMessage) != 1 ||
		env.count(`SELECT count(*) FROM whatsapp_inbound_jobs WHERE message_id = (SELECT id FROM messages WHERE provider_message_id = ?)`, concurrentMessage) != 1 {
		t.Fatal("concurrent ingest persisted duplicate message or job")
	}

	rollbackEvent, rollbackMessage, rollbackAddress := env.id(), env.id(), env.id()+"@c.us"
	if err := env.client.DB.Exec(`
		CREATE OR REPLACE FUNCTION dlv07_reject_inbound_job() RETURNS trigger AS $$
		BEGIN
			RAISE EXCEPTION 'injected webhook persistence failure';
		END;
		$$ LANGUAGE plpgsql`).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.client.DB.Exec(`
		CREATE TRIGGER dlv07_reject_inbound_job_insert
		BEFORE INSERT ON whatsapp_inbound_jobs
		FOR EACH ROW EXECUTE FUNCTION dlv07_reject_inbound_job()`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.client.DB.Exec(`DROP TRIGGER IF EXISTS dlv07_reject_inbound_job_insert ON whatsapp_inbound_jobs`)
		_ = env.client.DB.Exec(`DROP FUNCTION IF EXISTS dlv07_reject_inbound_job()`)
	})
	if _, err := env.ingest(env.messageRaw(rollbackEvent, rollbackMessage, rollbackAddress, "rollback", nil)); err == nil {
		t.Fatal("expected injected persistence failure")
	}
	if err := env.client.DB.Exec(`DROP TRIGGER dlv07_reject_inbound_job_insert ON whatsapp_inbound_jobs`).Error; err != nil {
		t.Fatal(err)
	}
	if env.count(`SELECT count(*) FROM webhook_events WHERE provider_event_id = ?`, rollbackEvent) != 0 ||
		env.count(`SELECT count(*) FROM contacts WHERE provider_address = ?`, rollbackAddress) != 0 ||
		env.count(`SELECT count(*) FROM messages WHERE provider_message_id = ?`, rollbackMessage) != 0 {
		t.Fatal("failed ingest was not fully rolled back")
	}
}

func TestIntegrationDuplicateMessageHasNoContactOrConversationMutation(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	eventID, messageID := env.id(), env.id()
	address := env.id() + "@c.us"
	if result := env.mustIngest(env.messageRaw(eventID, messageID, address, "Pertama", nil)); result.Status != WebhookStatusAccepted {
		t.Fatalf("initial ingest result: %+v", result)
	}
	var before struct {
		ContactID      uuid.UUID
		ContactUpdated time.Time
	}
	if err := env.client.DB.Raw(`
		SELECT id AS contact_id, updated_at AS contact_updated
		FROM contacts WHERE provider_address = ?`, address).Scan(&before).Error; err != nil {
		t.Fatal(err)
	}
	if before.ContactID == uuid.Nil {
		t.Fatal("initial contact missing")
	}
	if result := env.mustIngest(env.messageRaw(env.id(), messageID, address, "Duplikat", nil)); result.Status != WebhookStatusIgnored || result.Reason != reasonDuplicateMessage {
		t.Fatalf("same-sender duplicate result: %+v", result)
	}
	var after struct {
		ContactCount int64
		ConvCount    int64
		MessageCount int64
	}
	var contactUpdated time.Time
	if err := env.client.DB.Raw(`SELECT updated_at FROM contacts WHERE id = ?`, before.ContactID).Scan(&contactUpdated).Error; err != nil {
		t.Fatal(err)
	}
	if !contactUpdated.Equal(before.ContactUpdated) {
		t.Fatalf("duplicate message mutated contact updated_at %v -> %v", before.ContactUpdated, contactUpdated)
	}
	otherAddress := env.id() + "@c.us"
	if result := env.mustIngest(env.messageRaw(env.id(), messageID, otherAddress, "Duplikat pengirim lain", nil)); result.Status != WebhookStatusIgnored || result.Reason != reasonDuplicateMessage {
		t.Fatalf("different-sender duplicate result: %+v", result)
	}
	if err := env.client.DB.Raw(`
		SELECT
			(SELECT count(*) FROM contacts WHERE provider_address IN (?, ?)) AS contact_count,
			(SELECT count(*) FROM conversations WHERE contact_id IN (SELECT id FROM contacts WHERE provider_address IN (?, ?))) AS conv_count,
			(SELECT count(*) FROM messages WHERE provider_message_id = ?) AS message_count`,
		address, otherAddress, address, otherAddress, messageID).Scan(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.ContactCount != 1 || after.ConvCount != 1 || after.MessageCount != 1 {
		t.Fatalf("duplicate message mutated contacts/conversations/messages: %+v", after)
	}
	if env.count(`SELECT count(*) FROM contacts WHERE provider_address = ?`, otherAddress) != 0 {
		t.Fatal("different-sender duplicate created a contact")
	}
}

func TestIntegrationIngestIgnoredPayloadsAndSessionStatus(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	longBody := strings.Repeat("é", MaxProviderMessageRunes+1)
	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"own echo", env.messageRaw(env.id(), env.id(), env.id()+"@c.us", "Halo", map[string]any{"fromMe": true}), reasonOwnEcho},
		{"image type", env.messageRaw(env.id(), env.id(), env.id()+"@c.us", "Halo", map[string]any{"type": "image"}), reasonUnsupportedMessage},
		{"media flag", env.messageRaw(env.id(), env.id(), env.id()+"@c.us", "Halo", map[string]any{"hasMedia": true}), reasonUnsupportedMessage},
		{"blank body", env.messageRaw(env.id(), env.id(), env.id()+"@c.us", "   ", nil), reasonEmptyMessage},
		{"long body", env.messageRaw(env.id(), env.id(), env.id()+"@c.us", longBody, nil), reasonMessageTooLong},
		{"unknown event", marshalJSON(t, map[string]any{"id": env.id(), "event": "message.any", "session": "default", "payload": map[string]any{}}), reasonUnsupportedEvent},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := env.mustIngest(test.raw)
			if result.Status != WebhookStatusIgnored || result.Reason != test.want {
				t.Fatalf("got %+v want ignored reason %s", result, test.want)
			}
			event, err := ParseWebhook(test.raw, "default")
			if err != nil {
				t.Fatal(err)
			}
			var row struct {
				Status    string
				ErrorCode *string
			}
			if err := env.client.DB.Raw(`SELECT status, error_code FROM webhook_events WHERE provider_event_id = ?`, event.ID).Scan(&row).Error; err != nil {
				t.Fatal(err)
			}
			if row.Status != "ignored" || row.ErrorCode == nil || *row.ErrorCode != test.want {
				t.Fatalf("event row: %+v", row)
			}
		})
	}
	if env.count(`SELECT count(*) FROM contacts WHERE provider_address LIKE ?`, env.eventMatch) != 0 {
		t.Fatal("ignored payloads created contacts")
	}

	var webStatus string
	if err := env.client.DB.Raw(`SELECT status FROM channels WHERE key = 'web'`).Scan(&webStatus).Error; err != nil {
		t.Fatal(err)
	}
	for _, status := range []struct{ payload, want string }{{"WORKING", "active"}, {"STOPPED", "disconnected"}, {"FAILED", "disconnected"}} {
		raw := marshalJSON(t, map[string]any{
			"id": env.id(), "event": "session.status", "session": "default",
			"payload": map[string]any{"status": status.payload},
		})
		if result := env.mustIngest(raw); result.Status != WebhookStatusAccepted {
			t.Fatalf("session status %s result=%+v", status.payload, result)
		}
		var current string
		if err := env.client.DB.Raw(`SELECT status FROM channels WHERE id = ?`, env.channelID).Scan(&current).Error; err != nil {
			t.Fatal(err)
		}
		if current != status.want {
			t.Fatalf("session status %s -> channel status %q want %q", status.payload, current, status.want)
		}
	}
	var webAfter string
	if err := env.client.DB.Raw(`SELECT status FROM channels WHERE key = 'web'`).Scan(&webAfter).Error; err != nil {
		t.Fatal(err)
	}
	if webAfter != webStatus {
		t.Fatalf("whatsapp session update changed web channel status: %q -> %q", webStatus, webAfter)
	}
}

func TestIntegrationAckMonotonicErrorAndUnknownHandling(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)

	// Build an outbound message with an accepted delivery (provider accepted send).
	outbound := func(providerID, status string) (uuid.UUID, uuid.UUID) {
		t.Helper()
		address := env.id() + "@c.us"
		one := func(query string, args ...any) uuid.UUID {
			t.Helper()
			var value string
			if err := env.client.DB.Raw(query, args...).Scan(&value).Error; err != nil {
				t.Fatal(err)
			}
			parsed, err := uuid.Parse(value)
			if err != nil {
				t.Fatal(err)
			}
			return parsed
		}
		contactID := one(`INSERT INTO contacts (channel_id, provider_address) VALUES (?, ?) RETURNING id`, env.channelID, address)
		conversationID := one(`INSERT INTO conversations (channel_id, contact_id, status) VALUES (?, ?, 'active') RETURNING id`, env.channelID, contactID)
		messageID := one(`
			INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, provider_message_id, status)
			VALUES (?, ?, 'outbound', 'agent', 'Balasan', ?, ?) RETURNING id`,
			conversationID, env.channelID, providerID, status)
		outboxID := one(`
			INSERT INTO message_outbox (message_id, idempotency_key, payload, status)
			VALUES (?, ?, '{"recipient":"x","text":"Balasan"}'::jsonb, 'sent') RETURNING id`,
			messageID, "whatsapp-outbound:"+uuid.NewString())
		if err := env.client.DB.Exec(`
			INSERT INTO message_deliveries (outbox_id, provider_message_id, status, provider_response)
			VALUES (?, ?, 'accepted', '{"status":"accepted"}'::jsonb)`, outboxID, providerID).Error; err != nil {
			t.Fatal(err)
		}
		return messageID, outboxID
	}
	messageStatus := func(messageID uuid.UUID) string {
		t.Helper()
		var status string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&status).Error; err != nil {
			t.Fatal(err)
		}
		return status
	}
	outboxState := func(outboxID uuid.UUID) (string, *string) {
		t.Helper()
		var row struct {
			Status    string
			LastError *string
		}
		if err := env.client.DB.Raw(`SELECT status, last_error FROM message_outbox WHERE id = ?`, outboxID).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.Status, row.LastError
	}

	providerID1 := env.id()
	message1, outbox1 := outbound(providerID1, "sent")
	readRaw := env.ackRaw(env.id(), providerID1, "READ", 3)
	for _, step := range []struct {
		name       string
		raw        []byte
		wantStatus string
		wantReason string
		message    string
	}{
		{"server", env.ackRaw(env.id(), providerID1, "SERVER", 1), WebhookStatusAccepted, "", "sent"},
		{"device", env.ackRaw(env.id(), providerID1, "DEVICE", 2), WebhookStatusAccepted, "", "delivered"},
		{"played no downgrade", env.ackRaw(env.id(), providerID1, "PLAYED", 2), WebhookStatusIgnored, reasonAckNoDowngrade, "delivered"},
		{"server downgrade", env.ackRaw(env.id(), providerID1, "SERVER", 1), WebhookStatusIgnored, reasonAckNoDowngrade, "delivered"},
		{"read", readRaw, WebhookStatusAccepted, "", "read"},
		{"device after read", env.ackRaw(env.id(), providerID1, "DEVICE", 2), WebhookStatusIgnored, reasonAckNoDowngrade, "read"},
		{"pending ignored", env.ackRaw(env.id(), providerID1, "PENDING", 0), WebhookStatusIgnored, reasonUnknownAck, "read"},
		{"unknown ack ignored", env.ackRaw(env.id(), providerID1, "OTHER", 9), WebhookStatusIgnored, reasonUnknownAck, "read"},
	} {
		result := env.mustIngest(step.raw)
		if result.Status != step.wantStatus || result.Reason != step.wantReason {
			t.Fatalf("%s: got %+v want status=%s reason=%s", step.name, result, step.wantStatus, step.wantReason)
		}
		if got := messageStatus(message1); got != step.message {
			t.Fatalf("%s: message status=%q want %q", step.name, got, step.message)
		}
	}
	if result := env.mustIngest(readRaw); result.Status != WebhookStatusDuplicate {
		t.Fatalf("duplicate ack event result: %+v", result)
	}
	if got := env.count(`SELECT count(*) FROM message_deliveries WHERE outbox_id = ?`, outbox1); got != 4 {
		t.Fatalf("unexpected delivery rows for monotonic ack: %d", got)
	}

	// ERROR after provider sent is ignored and does not fail the message.
	providerID2 := env.id()
	message2, outbox2 := outbound(providerID2, "sent")
	if result := env.mustIngest(env.ackRaw(env.id(), providerID2, "SERVER", 1)); result.Status != WebhookStatusAccepted {
		t.Fatalf("server ack: %+v", result)
	}
	if result := env.mustIngest(env.ackRaw(env.id(), providerID2, "ERROR", 0)); result.Status != WebhookStatusIgnored || result.Reason != reasonAckAfterError {
		t.Fatalf("post-send ERROR: %+v", result)
	}
	if got := messageStatus(message2); got != "sent" {
		t.Fatalf("post-send ERROR changed message to %q", got)
	}
	if status, _ := outboxState(outbox2); status != "sent" {
		t.Fatalf("post-send ERROR changed outbox to %q", status)
	}

	// ERROR before SERVER is terminal; later new-event ACKs are ignored.
	providerID3 := env.id()
	message3, outbox3 := outbound(providerID3, "sent")
	errorRaw := env.ackRaw(env.id(), providerID3, "ERROR", 0)
	if result := env.mustIngest(errorRaw); result.Status != WebhookStatusAccepted {
		t.Fatalf("pre-sent ERROR: %+v", result)
	}
	if got := messageStatus(message3); got != "failed" {
		t.Fatalf("ERROR message status=%q", got)
	}
	if status, lastError := outboxState(outbox3); status != "failed" || lastError == nil || *lastError != "DELIVERY_FAILED" {
		t.Fatalf("ERROR outbox state=%q last_error=%v", status, lastError)
	}
	if result := env.mustIngest(env.ackRaw(env.id(), providerID3, "SERVER", 1)); result.Status != WebhookStatusIgnored || result.Reason != reasonAckAfterError {
		t.Fatalf("ACK after ERROR: %+v", result)
	}
	if result := env.mustIngest(errorRaw); result.Status != WebhookStatusDuplicate {
		t.Fatalf("duplicate ERROR event: %+v", result)
	}
	if got := env.count(`SELECT count(*) FROM message_deliveries WHERE outbox_id = ? AND status = 'failed' AND error_code = 'DELIVERY_FAILED'`, outbox3); got != 1 {
		t.Fatalf("failed delivery count=%d", got)
	}

	// Unknown provider message ID.
	if result := env.mustIngest(env.ackRaw(env.id(), env.id(), "SERVER", 1)); result.Status != WebhookStatusIgnored || result.Reason != reasonUnknownMessage {
		t.Fatalf("unknown provider message ack: %+v", result)
	}
}
