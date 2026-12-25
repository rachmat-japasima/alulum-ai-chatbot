package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (e *whatsappIntegrationEnv) insertOutbound(t *testing.T, text string) (uuid.UUID, uuid.UUID, string) {
	t.Helper()
	address := e.id() + "@c.us"
	one := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var value string
		if err := e.client.DB.Raw(query, args...).Scan(&value).Error; err != nil {
			t.Fatal(err)
		}
		parsed, err := uuid.Parse(value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	contactID := one(`INSERT INTO contacts (channel_id, provider_address) VALUES (?, ?) RETURNING id`, e.channelID, address)
	conversationID := one(`INSERT INTO conversations (channel_id, contact_id, status) VALUES (?, ?, 'active') RETURNING id`, e.channelID, contactID)
	messageID := one(`
		INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content, status)
		VALUES (?, ?, 'outbound', 'agent', ?, 'queued') RETURNING id`,
		conversationID, e.channelID, text)
	payload := marshalJSON(t, map[string]string{"recipient": address, "text": text})
	outboxID := one(`
		INSERT INTO message_outbox (message_id, idempotency_key, payload, status)
		VALUES (?, ?, ?::jsonb, 'pending') RETURNING id`,
		messageID, "whatsapp-outbound:"+uuid.NewString(), string(payload))
	return messageID, outboxID, address
}

func testOutboxConfig(owner string) OutboxConfig {
	return OutboxConfig{
		Owner: owner, Batch: 5, Interval: time.Second, Lease: 30 * time.Second,
		RetryInterval: 5 * time.Second, MaxAttempts: 3, RequestTimeout: 2 * time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestIntegrationOutboxDispatchSuccessAndRequestContract(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	type captured struct {
		Path     string
		APIKey   string
		Session  string
		ChatID   string
		Text     string
		Contains string
	}
	var mu sync.Mutex
	var requests []captured
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Session string `json:"session"`
			ChatID  string `json:"chatId"`
			Text    string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode waha request: %v", err)
		}
		mu.Lock()
		requests = append(requests, captured{
			Path: r.URL.Path, APIKey: r.Header.Get("X-Api-Key"),
			Session: body.Session, ChatID: body.ChatID, Text: body.Text,
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"waha-provider-1"}`)
	}))
	defer server.Close()

	messageID, outboxID, address := env.insertOutbound(t, "Balasan outbox")
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-a"))
	if err != nil {
		t.Fatal(err)
	}
	processed, err := dispatcher.ProcessOnce(context.Background())
	if err != nil || processed != 1 {
		t.Fatalf("processed=%d err=%v", processed, err)
	}
	if len(requests) != 1 {
		t.Fatalf("requests=%d", len(requests))
	}
	request := requests[0]
	if request.Path != "/api/sendText" || request.APIKey != "waha-secret-key" || request.Session != "default" ||
		request.ChatID != address || request.Text != "Balasan outbox" {
		t.Fatalf("unexpected waha request: %+v", request)
	}

	var outbox struct {
		Status            string
		Attempts          int
		FencingGeneration int64
		LastError         *string
		LeaseOwner        *string
		LeaseExpiresAt    *time.Time
	}
	if err := env.client.DB.Raw(`
		SELECT status, attempts, fencing_generation, last_error, lease_owner, lease_expires_at
		FROM message_outbox WHERE id = ?`, outboxID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if outbox.Status != "sent" || outbox.Attempts != 1 || outbox.FencingGeneration != 2 ||
		outbox.LastError != nil || outbox.LeaseOwner != nil || outbox.LeaseExpiresAt != nil {
		t.Fatalf("unexpected outbox state: %+v", outbox)
	}
	var message struct {
		Status            string
		ProviderMessageID *string
	}
	if err := env.client.DB.Raw(`SELECT status, provider_message_id FROM messages WHERE id = ?`, messageID).Scan(&message).Error; err != nil {
		t.Fatal(err)
	}
	if message.Status != "sent" || message.ProviderMessageID == nil || *message.ProviderMessageID != "waha-provider-1" {
		t.Fatalf("unexpected message state: %+v", message)
	}
	var delivery struct {
		Status            string
		ProviderMessageID *string
		ProviderResponse  []byte
		ErrorCode         *string
	}
	if err := env.client.DB.Raw(`
		SELECT status, provider_message_id, provider_response, error_code
		FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if delivery.Status != "accepted" || delivery.ProviderMessageID == nil || *delivery.ProviderMessageID != "waha-provider-1" || delivery.ErrorCode != nil {
		t.Fatalf("unexpected delivery state: %+v", delivery)
	}
	response := string(delivery.ProviderResponse)
	if strings.Contains(response, "Balasan outbox") || strings.Contains(response, "waha-secret-key") || strings.Contains(response, address) {
		t.Fatalf("delivery response leaked payload or secret: %s", response)
	}

	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("second scan processed=%d err=%v", processed, err)
	}
	if len(requests) != 1 {
		t.Fatal("sent outbox row was resent")
	}
}

func TestIntegrationOutboxPreWriteRetryBackoffAndExhaustion(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	messageID, outboxID, _ := env.insertOutbound(t, "retry body")
	client, err := NewWAHAClient("http://127.0.0.1:1", "waha-secret-key", "default", 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	config := testOutboxConfig("worker-retry")
	config.RetryInterval = 10 * time.Second
	config.MaxAttempts = 2
	dispatcher, err := NewOutboxDispatcher(env.store, client, config)
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("first attempt processed=%d err=%v", processed, err)
	}

	state := func() (status string, attempts int, lastError *string, availableInFuture bool, messageStatus string, deliveries int64) {
		t.Helper()
		var row struct {
			Status    string
			Attempts  int
			LastError *string
		}
		if err := env.client.DB.Raw(`SELECT status, attempts, last_error FROM message_outbox WHERE id = ?`, outboxID).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		var future bool
		if err := env.client.DB.Raw(`
			SELECT available_at > now() + interval '5 seconds' FROM message_outbox WHERE id = ?`, outboxID).Scan(&future).Error; err != nil {
			t.Fatal(err)
		}
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil {
			t.Fatal(err)
		}
		var total int64
		if err := env.client.DB.Raw(`SELECT count(*) FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&total).Error; err != nil {
			t.Fatal(err)
		}
		return row.Status, row.Attempts, row.LastError, future, messageStatus, total
	}
	status, attempts, lastError, future, messageStatus, deliveries := state()
	if status != "pending" || attempts != 1 || lastError == nil || *lastError != CodeDeliveryRetryable ||
		!future || messageStatus != "queued" || deliveries != 1 {
		t.Fatalf("after first pre-write failure: status=%s attempts=%d last=%v future=%v msg=%s deliveries=%d",
			status, attempts, lastError, future, messageStatus, deliveries)
	}
	var firstDelivery struct {
		ProviderResponse []byte
		ErrorCode        *string
	}
	if err := env.client.DB.Raw(`
		SELECT provider_response, error_code FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&firstDelivery).Error; err != nil {
		t.Fatal(err)
	}
	if firstDelivery.ErrorCode == nil || *firstDelivery.ErrorCode != CodeDeliveryRetryable ||
		strings.Contains(string(firstDelivery.ProviderResponse), "retry body") || strings.Contains(string(firstDelivery.ProviderResponse), "waha-secret-key") {
		t.Fatalf("failed delivery leaked or wrong code: response=%s code=%v", firstDelivery.ProviderResponse, firstDelivery.ErrorCode)
	}

	if err := env.client.DB.Exec(`UPDATE message_outbox SET available_at = now() WHERE id = ?`, outboxID).Error; err != nil {
		t.Fatal(err)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("second attempt processed=%d err=%v", processed, err)
	}
	status, attempts, lastError, _, messageStatus, deliveries = state()
	if status != "dead_lettered" || attempts != 2 || lastError == nil || *lastError != CodeDeliveryRetryExhausted ||
		messageStatus != "failed" || deliveries != 2 {
		t.Fatalf("after exhaustion: status=%s attempts=%d last=%v msg=%s deliveries=%d",
			status, attempts, lastError, messageStatus, deliveries)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("scan after exhaustion processed=%d err=%v", processed, err)
	}
	if _, _, _, _, _, deliveriesAfter := state(); deliveriesAfter != 2 {
		t.Fatalf("exhausted row was retried, deliveries=%d", deliveriesAfter)
	}
}

func TestIntegrationOutboxRetryableStatusesAndPermanentRejection(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	var status atomic.Int32
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := requestCount.Add(1)
		code := int(status.Load())
		w.WriteHeader(code)
		if code >= 400 && code < 500 && code != http.StatusTooManyRequests {
			_, _ = io.WriteString(w, `{"message":"bad request secret body"}`)
		} else {
			_, _ = io.WriteString(w, fmt.Sprintf(`{"id":"waha-success-%d"}`, count))
		}
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-status"))
	if err != nil {
		t.Fatal(err)
	}

	for _, retryStatus := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("retry_%d_then_success", retryStatus), func(t *testing.T) {
			status.Store(int32(retryStatus))
			_, outboxID, _ := env.insertOutbound(t, "retryable")
			before := requestCount.Load()
			if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
				t.Fatalf("processed=%d err=%v", processed, err)
			}
			if requestCount.Load() != before+1 {
				t.Fatalf("first request count delta=%d", requestCount.Load()-before)
			}
			var row struct {
				Status    string
				Attempts  int
				LastError *string
			}
			if err := env.client.DB.Raw(`SELECT status, attempts, last_error FROM message_outbox WHERE id = ?`, outboxID).Scan(&row).Error; err != nil {
				t.Fatal(err)
			}
			if row.Status != "pending" || row.Attempts != 1 || row.LastError == nil || *row.LastError != CodeDeliveryRetryable {
				t.Fatalf("retryable status row: %+v", row)
			}
			if err := env.client.DB.Exec(`UPDATE message_outbox SET available_at = now() WHERE id = ?`, outboxID).Error; err != nil {
				t.Fatal(err)
			}
			status.Store(http.StatusOK)
			if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
				t.Fatalf("retry processed=%d err=%v", processed, err)
			}
			if err := env.client.DB.Raw(`SELECT status FROM message_outbox WHERE id = ?`, outboxID).Scan(&row.Status).Error; err != nil || row.Status != "sent" {
				t.Fatalf("retry success status=%q err=%v", row.Status, err)
			}
		})
	}

	for _, rejectStatus := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprintf("reject_%d", rejectStatus), func(t *testing.T) {
			status.Store(int32(rejectStatus))
			messageID, outboxID, _ := env.insertOutbound(t, "rejected body")
			before := requestCount.Load()
			if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
				t.Fatalf("processed=%d err=%v", processed, err)
			}
			var outbox struct {
				Status    string
				Attempts  int
				LastError *string
			}
			if err := env.client.DB.Raw(`SELECT status, attempts, last_error FROM message_outbox WHERE id = ?`, outboxID).Scan(&outbox).Error; err != nil {
				t.Fatal(err)
			}
			if outbox.Status != "failed" || outbox.Attempts != 1 || outbox.LastError == nil || *outbox.LastError != CodeDeliveryRejected {
				t.Fatalf("rejected outbox: %+v", outbox)
			}
			var messageStatus string
			if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
				t.Fatalf("rejected message status=%q err=%v", messageStatus, err)
			}
			var delivery struct {
				Status           string
				ErrorCode        *string
				ProviderResponse []byte
			}
			if err := env.client.DB.Raw(`
				SELECT status, error_code, provider_response FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&delivery).Error; err != nil {
				t.Fatal(err)
			}
			if delivery.Status != "failed" || delivery.ErrorCode == nil || *delivery.ErrorCode != CodeDeliveryRejected {
				t.Fatalf("rejected delivery: %+v", delivery)
			}
			if strings.Contains(string(delivery.ProviderResponse), "rejected body") || strings.Contains(string(delivery.ProviderResponse), "waha-secret-key") {
				t.Fatalf("delivery response leaked payload or secret: %s", delivery.ProviderResponse)
			}
			if requestCount.Load() != before+1 {
				t.Fatalf("rejected request count delta=%d", requestCount.Load()-before)
			}
			if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
				t.Fatalf("rejected scan processed=%d err=%v", processed, err)
			}
			if requestCount.Load() != before+1 {
				t.Fatal("permanently rejected row was resent")
			}
		})
	}
}

func TestIntegrationOutboxPostWriteAmbiguousNeverResent(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	var status atomic.Int32
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, `{"error":"ambiguous"}`)
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-ambiguous"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ambiguousStatus := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusGatewayTimeout} {
		t.Run(fmt.Sprintf("ambiguous_%d", ambiguousStatus), func(t *testing.T) {
			status.Store(int32(ambiguousStatus))
			messageID, outboxID, _ := env.insertOutbound(t, "ambiguous body")
			before := requestCount.Load()
			if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
				t.Fatalf("processed=%d err=%v", processed, err)
			}
			var outbox struct {
				Status    string
				Attempts  int
				LastError *string
			}
			if err := env.client.DB.Raw(`SELECT status, attempts, last_error FROM message_outbox WHERE id = ?`, outboxID).Scan(&outbox).Error; err != nil {
				t.Fatal(err)
			}
			if outbox.Status != "dead_lettered" || outbox.Attempts != 1 || outbox.LastError == nil || *outbox.LastError != CodeDeliveryAmbiguous {
				t.Fatalf("ambiguous outbox: %+v", outbox)
			}
			var messageStatus string
			if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
				t.Fatalf("ambiguous message status=%q err=%v", messageStatus, err)
			}
			var delivery struct {
				Status    string
				ErrorCode *string
			}
			if err := env.client.DB.Raw(`SELECT status, error_code FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&delivery).Error; err != nil {
				t.Fatal(err)
			}
			if delivery.Status != "failed" || delivery.ErrorCode == nil || *delivery.ErrorCode != CodeDeliveryAmbiguous {
				t.Fatalf("ambiguous delivery: %+v", delivery)
			}
			if requestCount.Load() != before+1 {
				t.Fatal("ambiguous attempt did not send exactly once")
			}
			if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
				t.Fatalf("ambiguous rescan processed=%d err=%v", processed, err)
			}
			if requestCount.Load() != before+1 {
				t.Fatal("ambiguous outbox was resent")
			}
		})
	}
}

func TestIntegrationOutboxShutdownAfterWriteNeverResends(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	messageID, outboxID, _ := env.insertOutbound(t, "shutdown body")
	received := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		once.Do(func() { close(received) })
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	config := testOutboxConfig("worker-shutdown")
	config.RequestTimeout = 5 * time.Second
	dispatcher, err := NewOutboxDispatcher(env.store, client, config)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		processed, err := dispatcher.ProcessOnce(ctx)
		if err == nil && processed != 1 {
			err = fmt.Errorf("shutdown processed=%d want 1", processed)
		}
		done <- err
	}()
	select {
	case <-received:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("waha request did not arrive")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown dispatch error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown dispatch did not finish")
	}
	if requestCount.Load() != 1 {
		t.Fatalf("shutdown requests=%d want 1", requestCount.Load())
	}
	var outbox struct {
		Status     string
		Attempts   int
		LastError  *string
		LeaseOwner *string
	}
	if err := env.client.DB.Raw(`
		SELECT status, attempts, last_error, lease_owner
		FROM message_outbox WHERE id = ?`, outboxID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if outbox.Status != "dead_lettered" || outbox.Attempts != 1 || outbox.LastError == nil ||
		*outbox.LastError != CodeDeliveryAmbiguous || outbox.LeaseOwner != nil {
		t.Fatalf("shutdown outbox: %+v", outbox)
	}
	var messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
		t.Fatalf("shutdown message status=%q err=%v", messageStatus, err)
	}
	var delivery struct {
		Status    string
		ErrorCode *string
	}
	if err := env.client.DB.Raw(`
		SELECT status, error_code FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if delivery.Status != "failed" || delivery.ErrorCode == nil || *delivery.ErrorCode != CodeDeliveryAmbiguous {
		t.Fatalf("shutdown delivery: %+v", delivery)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("post-shutdown scan processed=%d err=%v", processed, err)
	}
	if requestCount.Load() != 1 {
		t.Fatalf("post-write shutdown request was resent: %d", requestCount.Load())
	}
}

func TestIntegrationOutboxExpiredProcessingLeaseSweepNeverReclaims(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		_, _ = io.WriteString(w, `{"id":"should-not-happen"}`)
	}))
	defer server.Close()
	messageID, outboxID, _ := env.insertOutbound(t, "expired lease body")
	if err := env.client.DB.Exec(`
		UPDATE message_outbox
		SET status = 'processing', lease_owner = 'dead-worker', lease_expires_at = now() - interval '1 minute',
			fencing_generation = 2, attempts = 1
		WHERE id = ?`, outboxID).Error; err != nil {
		t.Fatal(err)
	}
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-sweep"))
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("sweep scan processed=%d err=%v", processed, err)
	}
	var outbox struct {
		Status     string
		LastError  *string
		LeaseOwner *string
	}
	if err := env.client.DB.Raw(`SELECT status, last_error, lease_owner FROM message_outbox WHERE id = ?`, outboxID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if outbox.Status != "dead_lettered" || outbox.LastError == nil || *outbox.LastError != CodeDeliveryAmbiguous || outbox.LeaseOwner != nil {
		t.Fatalf("expired lease outbox: %+v", outbox)
	}
	var messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
		t.Fatalf("expired lease message status=%q err=%v", messageStatus, err)
	}
	var delivery struct {
		Status    string
		ErrorCode *string
	}
	if err := env.client.DB.Raw(`SELECT status, error_code FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	if delivery.Status != "failed" || delivery.ErrorCode == nil || *delivery.ErrorCode != CodeDeliveryAmbiguous {
		t.Fatalf("expired lease delivery: %+v", delivery)
	}
	if requestCount.Load() != 0 {
		t.Fatal("expired processing lease was resent")
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("repeat sweep processed=%d err=%v", processed, err)
	}
	var deliveryCount int64
	if err := env.client.DB.Raw(`SELECT count(*) FROM message_deliveries WHERE outbox_id = ?`, outboxID).Scan(&deliveryCount).Error; err != nil || deliveryCount != 1 {
		t.Fatalf("repeat sweep delivery count=%d err=%v", deliveryCount, err)
	}
	if requestCount.Load() != 0 {
		t.Fatal("expired lease was reclaimed and sent")
	}
}

func TestIntegrationOutboxRejectsInvalidPayloadAndStaleFencing(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		_, _ = io.WriteString(w, `{"id":"waha-id"}`)
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	config := testOutboxConfig("worker-validate")
	config.Batch = 1
	dispatcher, err := NewOutboxDispatcher(env.store, client, config)
	if err != nil {
		t.Fatal(err)
	}

	messageID, outboxID, _ := env.insertOutbound(t, "")
	if err := env.client.DB.Exec(`UPDATE message_outbox SET payload = '{"recipient":"","text":""}'::jsonb WHERE id = ?`, outboxID).Error; err != nil {
		t.Fatal(err)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("invalid payload processed=%d err=%v", processed, err)
	}
	var outbox struct {
		Status    string
		LastError *string
	}
	if err := env.client.DB.Raw(`SELECT status, last_error FROM message_outbox WHERE id = ?`, outboxID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if outbox.Status != "failed" || outbox.LastError == nil || *outbox.LastError != CodeDeliveryRejected {
		t.Fatalf("invalid payload outbox: %+v", outbox)
	}
	if requestCount.Load() != 0 {
		t.Fatal("invalid payload was sent to WAHA")
	}
	var messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
		t.Fatalf("invalid payload message status=%q err=%v", messageStatus, err)
	}

	// Stale fencing generation must not overwrite a row taken over by another worker.
	_, fenceOutboxID, _ := env.insertOutbound(t, "fence body")
	if err := env.client.DB.Exec(`UPDATE message_outbox SET available_at = now() WHERE id = ?`, fenceOutboxID).Error; err != nil {
		t.Fatal(err)
	}
	attempts, err := dispatcher.claim(context.Background())
	if err != nil || len(attempts) != 1 {
		t.Fatalf("claim attempts=%d err=%v", len(attempts), err)
	}
	if err := env.client.DB.Exec(`
		UPDATE message_outbox SET lease_owner = 'new-owner', fencing_generation = fencing_generation + 1 WHERE id = ?`,
		fenceOutboxID).Error; err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.finishSent(context.Background(), attempts[0], SendTextResult{ProviderMessageID: "stale"}); !errors.Is(err, ErrOutboxLeaseLost) {
		t.Fatalf("stale finish error=%v want ErrOutboxLeaseLost", err)
	}
	var owner string
	if err := env.client.DB.Raw(`SELECT lease_owner FROM message_outbox WHERE id = ?`, fenceOutboxID).Scan(&owner).Error; err != nil || owner != "new-owner" {
		t.Fatalf("stale finish overwrote owner=%q err=%v", owner, err)
	}
}

func TestIntegrationOutboxConcurrentDispatchOnce(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	type requestInfo struct {
		Text string
	}
	var mu sync.Mutex
	seen := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu.Lock()
		seen[body.Text]++
		mu.Unlock()
		time.Sleep(15 * time.Millisecond)
		_, _ = io.WriteString(w, `{"id":"waha-`+body.Text+`"}`)
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	config := testOutboxConfig("worker-concurrent")
	config.Batch = 1
	dispatcher, err := NewOutboxDispatcher(env.store, client, config)
	if err != nil {
		t.Fatal(err)
	}
	const rows = 4
	texts := make([]string, rows)
	for index := range rows {
		texts[index] = fmt.Sprintf("concurrent-text-%d", index)
		env.insertOutbound(t, texts[index])
	}
	errs := make(chan error, rows*2)
	start := make(chan struct{})
	var wait sync.WaitGroup
	for worker := 0; worker < rows*2; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, err := dispatcher.ProcessOnce(context.Background())
			errs <- err
		}()
	}
	close(start)
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent dispatch error: %v", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != rows {
		t.Fatalf("dispatched %d unique rows, want %d", len(seen), rows)
	}
	for _, text := range texts {
		if seen[text] != 1 {
			t.Fatalf("text %q dispatched %d times", text, seen[text])
		}
	}
}

func TestIntegrationOutboxFenceCancelsMessageAndSkipsProvider(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	messageID, outboxID, address := env.insertOutbound(t, "fenced outbox body")
	var conversationID uuid.UUID
	var row struct {
		ConversationID uuid.UUID
	}
	if err := env.client.DB.Raw(`SELECT conversation_id FROM messages WHERE id = ?`, messageID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	conversationID = row.ConversationID
	if err := env.client.DB.Exec(`
		UPDATE conversations SET handling_mode = 'human', handling_revision = 2 WHERE id = ?`, conversationID).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.client.DB.Exec(`
		UPDATE message_outbox
		SET status = 'processing', lease_owner = 'worker-fence', lease_expires_at = now() + interval '1 minute',
			fencing_generation = 1, attempts = 1
		WHERE id = ?`, outboxID).Error; err != nil {
		t.Fatal(err)
	}
	var providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		_, _ = io.WriteString(w, `{"id":"should-not-send"}`)
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-fence-f6"))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.dispatch(context.Background(), OutboxAttempt{
		ID: outboxID, MessageID: messageID, IdempotencyKey: "fenced-outbox:" + outboxID.String(),
		Recipient: address, Text: "fenced outbox body", Attempts: 1, FencingGeneration: 1, LeaseOwner: "worker-fence",
	}); err != nil {
		t.Fatalf("fenced dispatch: %v", err)
	}
	if providerCalls.Load() != 0 {
		t.Fatalf("fenced outbox invoked provider %d times", providerCalls.Load())
	}
	var outboxStatus, messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM message_outbox WHERE id = ?`, outboxID).Scan(&outboxStatus).Error; err != nil || outboxStatus != "cancelled" {
		t.Fatalf("fenced outbox status=%q err=%v", outboxStatus, err)
	}
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
		t.Fatalf("fenced outbox message status=%q err=%v", messageStatus, err)
	}
}
