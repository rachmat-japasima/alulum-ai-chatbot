package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/agent_gateway"
)

type scriptedWhatsAppRuntime struct {
	mu       sync.Mutex
	requests []agent_gateway.ExecutionRequest
	handler  func(ctx context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error
}

func (r *scriptedWhatsAppRuntime) Stream(ctx context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
	r.mu.Lock()
	r.requests = append(r.requests, request)
	r.mu.Unlock()
	return r.handler(ctx, request, receive)
}

func (r *scriptedWhatsAppRuntime) snapshot() []agent_gateway.ExecutionRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]agent_gateway.ExecutionRequest(nil), r.requests...)
}

func completingWhatsAppRuntime(answer string) *scriptedWhatsAppRuntime {
	return &scriptedWhatsAppRuntime{handler: func(_ context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
		events := []agent_gateway.Event{
			{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-external-" + request.RequestID, SessionID: "runtime-session", EventType: "run.started", Status: "running"},
			{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-external-" + request.RequestID, SessionID: "runtime-session", EventType: "message.delta", Status: "streaming", ContentDelta: answer},
			{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-external-" + request.RequestID, SessionID: "runtime-session", EventType: "message.completed", Status: "completed",
				Evidence: []agent_gateway.Evidence{{SourceID: "source-1", DocumentTitle: "Panduan", Reference: "doc-1"}}},
			{ContractVersion: agent_gateway.ContractVersion, RunID: "runtime-external-" + request.RequestID, SessionID: "runtime-session", EventType: "run.completed", Status: "completed"},
		}
		for _, event := range events {
			if err := receive(event); err != nil {
				return err
			}
		}
		return nil
	}}
}

func testInboundConfig(owner string) InboundWorkerConfig {
	return InboundWorkerConfig{
		Owner: owner, Batch: 5, Interval: time.Second, Lease: 30 * time.Second,
		RetryInterval: 5 * time.Second, MaxAttempts: 2, RuntimeTimeout: 15 * time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func (e *whatsappIntegrationEnv) inboundMessage(t *testing.T, address, body string) (eventID, messageID, conversationID, jobID uuid.UUID, addressValue string) {
	t.Helper()
	rawEventID := e.id()
	if address == "" {
		address = e.id() + "@c.us"
	}
	if result := e.mustIngest(e.messageRaw(rawEventID, e.id(), address, body, nil)); result.Status != WebhookStatusAccepted {
		t.Fatalf("inbound ingest result: %+v", result)
	}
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
	var event struct {
		ID uuid.UUID
	}
	if err := e.client.DB.Raw(`SELECT id FROM webhook_events WHERE provider_event_id = ?`, rawEventID).Scan(&event).Error; err != nil {
		t.Fatal(err)
	}
	var message struct {
		ID             uuid.UUID
		ConversationID uuid.UUID
	}
	if err := e.client.DB.Raw(`
		SELECT id, conversation_id FROM messages
		WHERE conversation_id IN (
			SELECT id FROM conversations WHERE contact_id IN (
				SELECT id FROM contacts WHERE provider_address = ?
			)
		) AND direction = 'inbound'
		ORDER BY created_at DESC, id DESC LIMIT 1`, address).Scan(&message).Error; err != nil {
		t.Fatal(err)
	}
	jobID = one(`SELECT id FROM whatsapp_inbound_jobs WHERE message_id = ?`, message.ID)
	return event.ID, message.ID, message.ConversationID, jobID, address
}

func TestIntegrationInboundWorkerSkipsHumanModeJob(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "Pertanyaan mode manusia")
	if err := env.client.DB.Exec(`
		UPDATE conversations SET handling_mode = 'human', handling_revision = 2 WHERE id = ?`, conversationID).Error; err != nil {
		t.Fatal(err)
	}
	runtime := completingWhatsAppRuntime("tidak boleh dipanggil")
	worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-human-mode"))
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOnce(context.Background())
	if err != nil || processed != 0 {
		t.Fatalf("processed=%d err=%v", processed, err)
	}
	if len(runtime.snapshot()) != 0 {
		t.Fatalf("human-mode inbound invoked runtime: %d", len(runtime.snapshot()))
	}
	var job struct {
		Status         string
		SkipReason     *string
		LeaseOwner     *string
		LeaseExpiresAt *time.Time
		AgentRunID     *uuid.UUID
	}
	if err := env.client.DB.Raw(`
		SELECT status, skip_reason, lease_owner, lease_expires_at, agent_run_id
		FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.Status != "skipped" || job.SkipReason == nil || *job.SkipReason != "HUMAN_MODE" ||
		job.LeaseOwner != nil || job.LeaseExpiresAt != nil || job.AgentRunID != nil {
		t.Fatalf("unexpected human-mode job: %+v", job)
	}
	if count := env.count(`SELECT count(*) FROM agent_runs WHERE conversation_id = ?`, conversationID); count != 0 {
		t.Fatalf("human-mode inbound created %d runs", count)
	}
	if count := env.count(`SELECT count(*) FROM messages WHERE id = ? AND direction = 'inbound'`, messageID); count != 1 {
		t.Fatalf("human-mode inbound message lost: %d", count)
	}
	var messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
		t.Fatalf("human-mode skipped inbound message status=%q err=%v", messageStatus, err)
	}
}

func TestIntegrationInboundWorkerCompletesMessageAndQueuesOutbox(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	_, messageID, conversationID, jobID, address := env.inboundMessage(t, "", "Pertanyaan wali")
	runtime := completingWhatsAppRuntime("Halo dari agen")
	worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-in-1"))
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOnce(context.Background())
	if err != nil || processed != 1 {
		t.Fatalf("processed=%d err=%v", processed, err)
	}
	requests := runtime.snapshot()
	if len(requests) != 1 {
		t.Fatalf("runtime requests=%d", len(requests))
	}
	request := requests[0]

	var run struct {
		ID                uuid.UUID
		RequestID         string
		TraceID           string
		Status            string
		ExternalRunID     *string
		SessionID         *string
		Metadata          []byte
		ToolPolicy        []byte
		FencingGeneration int64
		LeaseOwner        *string
		LeaseExpiresAt    *time.Time
	}
	if err := env.client.DB.Raw(`
		SELECT id, request_id, trace_id, status, external_run_id, session_id, metadata, tool_policy,
			fencing_generation, lease_owner, lease_expires_at
		FROM agent_runs WHERE conversation_id = ? AND trigger_message_id = ?`,
		conversationID, messageID).Scan(&run).Error; err != nil {
		t.Fatal(err)
	}
	if run.ID == uuid.Nil || run.Status != "completed" || run.ExternalRunID == nil ||
		*run.ExternalRunID != "runtime-external-"+run.ID.String() || run.SessionID == nil || *run.SessionID != "runtime-session" ||
		run.LeaseOwner != nil || run.LeaseExpiresAt != nil || run.FencingGeneration != 2 {
		t.Fatalf("unexpected agent run: %+v", run)
	}
	if request.ContractVersion != "1.1" || request.RequestID != run.ID.String() || request.TraceID != run.TraceID ||
		request.ConversationID != conversationID.String() || request.Channel != "whatsapp" ||
		request.UserMessage != "Pertanyaan wali" || request.Locale != "id-ID" ||
		request.ValidatedScope.Type != "all_units" || len(request.ValidatedScope.EducationUnitIDs) != 0 ||
		request.ResponseMode != "stream" || request.TimeoutMS != 15000 {
		t.Fatalf("unexpected runtime request: %+v", request)
	}
	if len(request.AllowedTools) != 3 || request.AllowedTools[0] != "search_knowledge" ||
		request.AllowedTools[1] != "get_education_unit_info" || request.AllowedTools[2] != "get_unit_fallback_contact" {
		t.Fatalf("unexpected allowed tools: %+v", request.AllowedTools)
	}
	var metadata struct {
		ValidatedScope struct {
			Type string `json:"type"`
		} `json:"validated_scope"`
		Evidence []agent_gateway.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(run.Metadata, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.ValidatedScope.Type != "all_units" || len(metadata.Evidence) != 1 || metadata.Evidence[0].SourceID != "source-1" {
		t.Fatalf("run metadata=%s parsed=%+v", run.Metadata, metadata)
	}
	var policy struct {
		AllowedTools []string `json:"allowed_tools"`
	}
	if err := json.Unmarshal(run.ToolPolicy, &policy); err != nil || len(policy.AllowedTools) != 3 {
		t.Fatalf("tool policy=%s err=%v", run.ToolPolicy, err)
	}

	var inboundStatus string
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&inboundStatus).Error; err != nil || inboundStatus != "completed" {
		t.Fatalf("inbound status=%q err=%v", inboundStatus, err)
	}
	var outbound struct {
		ID          uuid.UUID
		Direction   string
		SenderType  string
		Content     string
		Status      string
		AgentRunID  *uuid.UUID
		ChannelID   uuid.UUID
		ContentType string
	}
	if err := env.client.DB.Raw(`
		SELECT id, direction, sender_type, content, status, agent_run_id, channel_id, content_type
		FROM messages WHERE conversation_id = ? AND direction = 'outbound'`, conversationID).Scan(&outbound).Error; err != nil {
		t.Fatal(err)
	}
	if outbound.ID == uuid.Nil || outbound.Direction != "outbound" || outbound.SenderType != "agent" ||
		outbound.Content != "Halo dari agen" || outbound.Status != "queued" || outbound.AgentRunID == nil ||
		*outbound.AgentRunID != run.ID || outbound.ChannelID != env.channelID || outbound.ContentType != "text" {
		t.Fatalf("unexpected outbound message: %+v", outbound)
	}
	var outbox struct {
		ID             uuid.UUID
		MessageID      uuid.UUID
		IdempotencyKey string
		Payload        []byte
		Status         string
		Attempts       int
	}
	if err := env.client.DB.Raw(`
		SELECT id, message_id, idempotency_key, payload, status, attempts
		FROM message_outbox WHERE message_id = ?`, outbound.ID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	var payload map[string]string
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if outbox.ID == uuid.Nil || outbox.MessageID != outbound.ID ||
		outbox.IdempotencyKey != "whatsapp-outbound:"+run.ID.String() || outbox.Status != "pending" || outbox.Attempts != 0 ||
		payload["recipient"] != address || payload["text"] != "Halo dari agen" {
		t.Fatalf("unexpected outbox row: %+v payload=%v", outbox, payload)
	}
	var job struct {
		Status            string
		Attempts          int
		FencingGeneration int64
		LeaseOwner        *string
		LeaseExpiresAt    *time.Time
		LastErrorCode     *string
		AgentRunID        *uuid.UUID
	}
	if err := env.client.DB.Raw(`
		SELECT status, attempts, fencing_generation, lease_owner, lease_expires_at, last_error_code, agent_run_id
		FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.Status != "succeeded" || job.Attempts != 1 || job.FencingGeneration != 2 ||
		job.LeaseOwner != nil || job.LeaseExpiresAt != nil || job.LastErrorCode != nil ||
		job.AgentRunID == nil || *job.AgentRunID != run.ID {
		t.Fatalf("unexpected inbound job: %+v", job)
	}
	if env.count(`SELECT count(*) FROM agent_run_events WHERE run_id = ?`, run.ID) < 4 {
		t.Fatal("expected durable runtime events to be persisted")
	}
	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("repeat scan processed=%d err=%v", processed, err)
	}
	if len(runtime.snapshot()) != 1 {
		t.Fatal("completed inbound job invoked runtime again")
	}
	if env.count(`SELECT count(*) FROM message_outbox WHERE message_id = ?`, outbound.ID) != 1 {
		t.Fatal("repeat scan created duplicate outbox rows")
	}
}

func TestIntegrationInboundNullRecipientRoutesReplyToSender(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	eventID, messageID, address := env.id(), env.id(), env.id()+"@c.us"
	raw := env.messageRaw(eventID, messageID, address, "Pertanyaan wali", map[string]any{"to": json.RawMessage("null")})
	if result := env.mustIngest(raw); result.Status != WebhookStatusAccepted {
		t.Fatalf("inbound ingest result: %+v", result)
	}

	runtime := completingWhatsAppRuntime("Halo dari agen")
	worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-null-to"))
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("processed=%d err=%v", processed, err)
	}

	var outbound struct {
		ID             uuid.UUID
		ConversationID uuid.UUID
		Payload        []byte
	}
	if err := env.client.DB.Raw(`
		SELECT m.id, m.conversation_id, o.payload
		FROM messages AS m
		JOIN message_outbox AS o ON o.message_id = m.id
		WHERE m.direction = 'outbound' AND m.conversation_id IN (
			SELECT c.id FROM conversations AS c
			JOIN contacts AS contact ON contact.id = c.contact_id
			WHERE contact.provider_address = ?
		)`, address).Scan(&outbound).Error; err != nil {
		t.Fatal(err)
	}
	if outbound.ID == uuid.Nil || outbound.ConversationID == uuid.Nil {
		t.Fatal("outbound reply was not queued for the sender conversation")
	}
	var payload map[string]string
	if err := json.Unmarshal(outbound.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["recipient"] != address || payload["text"] != "Halo dari agen" {
		t.Fatalf("unexpected outbound payload: %v", payload)
	}

	var sent struct {
		Session string
		ChatID  string
		Text    string
	}
	var mu sync.Mutex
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
		sent.Session, sent.ChatID, sent.Text = body.Session, body.ChatID, body.Text
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"waha-null-to-reply"}`)
	}))
	defer server.Close()
	client, err := NewWAHAClient(server.URL, "waha-secret-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(env.store, client, testOutboxConfig("worker-outbox-null-to"))
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := dispatcher.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("outbox processed=%d err=%v", processed, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent.Session != "default" || sent.ChatID != address || sent.Text != "Halo dari agen" {
		t.Fatalf("unexpected waha reply request: %+v", sent)
	}
}

func TestIntegrationInboundWorkerFIFOAndActiveRunBlocking(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	address := env.id() + "@c.us"
	_, message1, conversation1, job1, _ := env.inboundMessage(t, address, "Pertama")
	_, message2, _, job2, _ := env.inboundMessage(t, address, "Kedua")
	if err := env.client.DB.Exec(`UPDATE whatsapp_inbound_jobs SET created_at = now() - interval '2 minutes' WHERE id = ?`, job1).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.client.DB.Exec(`UPDATE whatsapp_inbound_jobs SET created_at = now() - interval '1 minute' WHERE id = ?`, job2).Error; err != nil {
		t.Fatal(err)
	}
	_, message3, conversation3, job3, _ := env.inboundMessage(t, "", "Ketiga")
	if err := env.client.DB.Exec(`
		INSERT INTO agent_runs (conversation_id, trigger_message_id, status, request_id, trace_id, tool_policy,
			lease_owner, lease_expires_at, heartbeat_at, runtime_deadline_at)
		VALUES (?, ?, 'running', ?, 'active-run-trace', '{"allowed_tools":["search_knowledge"]}'::jsonb,
			'active-owner', now() + interval '10 minutes', now(), now() + interval '10 minutes')`,
		conversation3, message3, "active-"+uuid.NewString()).Error; err != nil {
		t.Fatal(err)
	}
	runtime := completingWhatsAppRuntime("Jawaban")
	worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-fifo"))
	if err != nil {
		t.Fatal(err)
	}

	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("first scan processed=%d err=%v", processed, err)
	}
	requests := runtime.snapshot()
	if len(requests) != 1 || requests[0].UserMessage != "Pertama" {
		t.Fatalf("first scan runtime requests=%+v", requests)
	}
	jobStatus := func(jobID uuid.UUID) (status string, attempts int) {
		t.Helper()
		var row struct {
			Status   string
			Attempts int
		}
		if err := env.client.DB.Raw(`SELECT status, attempts FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.Status, row.Attempts
	}
	if status, attempts := jobStatus(job1); status != "succeeded" || attempts != 1 {
		t.Fatalf("job1 status=%s attempts=%d", status, attempts)
	}
	if status, attempts := jobStatus(job2); status != "queued" || attempts != 0 {
		t.Fatalf("job2 was claimed before earlier job finished: status=%s attempts=%d", status, attempts)
	}
	if status, attempts := jobStatus(job3); status != "queued" || attempts != 0 {
		t.Fatalf("job3 was claimed while active run exists: status=%s attempts=%d", status, attempts)
	}
	var activeStatus string
	if err := env.client.DB.Raw(`SELECT status FROM agent_runs WHERE conversation_id = ? AND request_id LIKE 'active-%'`, conversation3).Scan(&activeStatus).Error; err != nil || activeStatus != "running" {
		t.Fatalf("active run status=%q err=%v", activeStatus, err)
	}

	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("second scan processed=%d err=%v", processed, err)
	}
	requests = runtime.snapshot()
	if len(requests) != 2 || requests[1].UserMessage != "Kedua" {
		t.Fatalf("second scan runtime requests=%+v", requests)
	}
	if status, attempts := jobStatus(job2); status != "succeeded" || attempts != 1 {
		t.Fatalf("job2 status=%s attempts=%d", status, attempts)
	}
	if status, attempts := jobStatus(job3); status != "queued" || attempts != 0 {
		t.Fatalf("job3 was claimed while active run exists: status=%s attempts=%d", status, attempts)
	}
	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("blocked scan processed=%d err=%v", processed, err)
	}

	if err := env.client.DB.Exec(`
		UPDATE agent_runs
		SET status = 'completed', completed_at = now(), dispatch_state = 'closed',
			lease_owner = NULL, lease_expires_at = NULL, heartbeat_at = NULL
		WHERE conversation_id = ? AND request_id LIKE 'active-%'`, conversation3).Error; err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 1 {
		t.Fatalf("third scan processed=%d err=%v", processed, err)
	}
	requests = runtime.snapshot()
	if len(requests) != 3 || requests[2].UserMessage != "Ketiga" {
		t.Fatalf("third scan runtime requests=%+v", requests)
	}
	if status, attempts := jobStatus(job3); status != "succeeded" || attempts != 1 {
		t.Fatalf("job3 status=%s attempts=%d", status, attempts)
	}
	var outboundCount int64
	if err := env.client.DB.Raw(`SELECT count(*) FROM messages WHERE conversation_id = ? AND direction = 'outbound'`, conversation1).Scan(&outboundCount).Error; err != nil || outboundCount != 2 {
		t.Fatalf("conversation1 outbound count=%d err=%v", outboundCount, err)
	}
	_ = message1
	_ = message2
}

func TestIntegrationInboundWorkerRetryAndDeadLetter(t *testing.T) {
	env := newWhatsappIntegrationEnv(t)
	_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "Akan gagal")
	runtime := &scriptedWhatsAppRuntime{handler: func(context.Context, agent_gateway.ExecutionRequest, func(agent_gateway.Event) error) error {
		return errors.New("provider secret failure")
	}}
	config := testInboundConfig("worker-retry")
	config.RetryInterval = 10 * time.Second
	config.MaxAttempts = 2
	worker, err := NewInboundWorker(env.store, runtime, config)
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOnce(context.Background())
	if err == nil || processed != 1 {
		t.Fatalf("first failing scan processed=%d err=%v", processed, err)
	}
	var job struct {
		Status        string
		Attempts      int
		AvailableFrom bool
		LastErrorCode *string
		AgentRunID    *uuid.UUID
		LeaseOwner    *string
	}
	readJob := func() {
		t.Helper()
		if err := env.client.DB.Raw(`
			SELECT status, attempts, available_at > now() + interval '5 seconds' AS available_from,
				last_error_code, agent_run_id, lease_owner
			FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			t.Fatal(err)
		}
	}
	readJob()
	if job.Status != "queued" || job.Attempts != 1 || !job.AvailableFrom ||
		job.LastErrorCode == nil || *job.LastErrorCode != "RUNTIME_FAILED" ||
		job.AgentRunID != nil || job.LeaseOwner != nil {
		t.Fatalf("after first failure: %+v", job)
	}
	var messageStatus string
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "queued" {
		t.Fatalf("message after retryable failure=%q err=%v", messageStatus, err)
	}
	var failedRun struct {
		Status      string
		FailureCode *string
	}
	if err := env.client.DB.Raw(`
		SELECT status, failure_code FROM agent_runs
		WHERE conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, conversationID).Scan(&failedRun).Error; err != nil {
		t.Fatal(err)
	}
	if failedRun.Status != "failed" || failedRun.FailureCode == nil || *failedRun.FailureCode != "RUNTIME_FAILED" {
		t.Fatalf("failed run: %+v", failedRun)
	}
	if err := env.client.DB.Exec(`UPDATE whatsapp_inbound_jobs SET available_at = now() WHERE id = ?`, jobID).Error; err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOnce(context.Background()); err == nil || processed != 1 {
		t.Fatalf("second failing scan processed=%d err=%v", processed, err)
	}
	readJob()
	if job.Status != "dead_lettered" || job.Attempts != 2 ||
		job.LastErrorCode == nil || *job.LastErrorCode != "RUNTIME_FAILED" {
		t.Fatalf("after exhaustion: %+v", job)
	}
	if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
		t.Fatalf("message after dead-letter=%q err=%v", messageStatus, err)
	}
	if env.count(`SELECT count(*) FROM agent_runs WHERE conversation_id = ?`, conversationID) != 2 {
		t.Fatal("expected two failed runtime attempts")
	}
	if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 0 {
		t.Fatalf("dead-letter rescan processed=%d err=%v", processed, err)
	}
	if len(runtime.snapshot()) != 2 {
		t.Fatal("dead-lettered inbound job invoked runtime again")
	}
}

func TestIntegrationInboundWorkerFailureCodesAndTimeout(t *testing.T) {
	t.Run("empty response", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		_, _, conversationID, _, _ := env.inboundMessage(t, "", "Kosong")
		runtime := &scriptedWhatsAppRuntime{handler: func(_ context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
			return receive(agent_gateway.Event{ContractVersion: agent_gateway.ContractVersion, RunID: "empty", EventType: "run.completed", Status: "completed"})
		}}
		worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-empty"))
		if err != nil {
			t.Fatal(err)
		}
		if processed, err := worker.ProcessOnce(context.Background()); err == nil || processed != 1 {
			t.Fatalf("empty response processed=%d err=%v", processed, err)
		}
		var row struct {
			Status      string
			FailureCode *string
		}
		if err := env.client.DB.Raw(`
			SELECT status, failure_code FROM agent_runs
			WHERE conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, conversationID).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != "failed" || row.FailureCode == nil || *row.FailureCode != "EMPTY_RESPONSE" {
			t.Fatalf("empty response run: %+v", row)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		_, _, conversationID, jobID, _ := env.inboundMessage(t, "", "Lambat")
		runtime := &scriptedWhatsAppRuntime{handler: func(ctx context.Context, _ agent_gateway.ExecutionRequest, _ func(agent_gateway.Event) error) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		config := testInboundConfig("worker-timeout")
		config.RuntimeTimeout = 80 * time.Millisecond
		worker, err := NewInboundWorker(env.store, runtime, config)
		if err != nil {
			t.Fatal(err)
		}
		if processed, err := worker.ProcessOnce(context.Background()); err == nil || processed != 1 {
			t.Fatalf("timeout processed=%d err=%v", processed, err)
		}
		var row struct {
			Status      string
			FailureCode *string
		}
		if err := env.client.DB.Raw(`
			SELECT status, failure_code FROM agent_runs
			WHERE conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, conversationID).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != "timed_out" || row.FailureCode == nil || *row.FailureCode != "TIMEOUT" {
			t.Fatalf("timeout run: %+v", row)
		}
		var code *string
		if err := env.client.DB.Raw(`SELECT last_error_code FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&code).Error; err != nil || code == nil || *code != "TIMEOUT" {
			t.Fatalf("timeout job code=%v err=%v", code, err)
		}
	})
}

func TestIntegrationInboundLeaseExpirySweepAndReconciliation(t *testing.T) {
	setupLeased := func(t *testing.T, env *whatsappIntegrationEnv, attempts int, runStatus string) (messageID, jobID, runID uuid.UUID) {
		t.Helper()
		_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "Lease test")
		runID = uuid.New()
		requestID := "lease-" + runID.String()
		if runStatus == "running" {
			if err := env.client.DB.Exec(`
				INSERT INTO agent_runs (id, conversation_id, trigger_message_id, status, request_id, trace_id,
					tool_policy, lease_owner, lease_expires_at, heartbeat_at, runtime_deadline_at, fencing_generation)
				VALUES (?, ?, ?, 'running', ?, 'lease-trace', '{"allowed_tools":["search_knowledge"]}'::jsonb,
					'old-owner', now() - interval '1 minute', now() - interval '2 minutes', now() + interval '5 minutes', 2)`,
				runID, conversationID, messageID, requestID).Error; err != nil {
				t.Fatal(err)
			}
		} else {
			if err := env.client.DB.Exec(`
				INSERT INTO agent_runs (id, conversation_id, trigger_message_id, status, request_id, trace_id,
					tool_policy, completed_at, dispatch_state, fencing_generation)
				VALUES (?, ?, ?, 'completed', ?, 'lease-trace', '{"allowed_tools":["search_knowledge"]}'::jsonb,
					now(), 'closed', 2)`, runID, conversationID, messageID, requestID).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := env.client.DB.Exec(`
			UPDATE whatsapp_inbound_jobs
			SET status = 'leased', lease_owner = 'old-owner', lease_expires_at = now() - interval '1 minute',
				fencing_generation = 2, attempts = ?, agent_run_id = ?
			WHERE id = ?`, attempts, runID, jobID).Error; err != nil {
			t.Fatal(err)
		}
		if err := env.client.DB.Exec(`UPDATE messages SET status = 'processing' WHERE id = ?`, messageID).Error; err != nil {
			t.Fatal(err)
		}
		return messageID, jobID, runID
	}

	t.Run("expired lease requeues and times out run", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		messageID, jobID, runID := setupLeased(t, env, 1, "running")
		worker, err := NewInboundWorker(env.store, completingWhatsAppRuntime("x"), testInboundConfig("worker-sweep"))
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.SweepExpired(context.Background()); err != nil {
			t.Fatal(err)
		}
		var job struct {
			Status        string
			LastErrorCode *string
			AgentRunID    *uuid.UUID
			LeaseOwner    *string
		}
		if err := env.client.DB.Raw(`SELECT status, last_error_code, agent_run_id, lease_owner FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			t.Fatal(err)
		}
		if job.Status != "queued" || job.LastErrorCode == nil || *job.LastErrorCode != "WORKER_LEASE_EXPIRED" ||
			job.AgentRunID != nil || job.LeaseOwner != nil {
			t.Fatalf("requeued job: %+v", job)
		}
		var run struct {
			Status      string
			FailureCode *string
			CompletedAt *time.Time
		}
		if err := env.client.DB.Raw(`SELECT status, failure_code, completed_at FROM agent_runs WHERE id = ?`, runID).Scan(&run).Error; err != nil {
			t.Fatal(err)
		}
		if run.Status != "timed_out" || run.FailureCode == nil || *run.FailureCode != "WORKER_LEASE_EXPIRED" || run.CompletedAt == nil {
			t.Fatalf("expired run: %+v", run)
		}
		var messageStatus string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "queued" {
			t.Fatalf("requeued message status=%q err=%v", messageStatus, err)
		}
	})

	t.Run("exhausted expired lease dead-letters", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		messageID, jobID, runID := setupLeased(t, env, 5, "running")
		worker, err := NewInboundWorker(env.store, completingWhatsAppRuntime("x"), testInboundConfig("worker-sweep"))
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.SweepExpired(context.Background()); err != nil {
			t.Fatal(err)
		}
		var job struct {
			Status        string
			LastErrorCode *string
		}
		if err := env.client.DB.Raw(`SELECT status, last_error_code FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			t.Fatal(err)
		}
		if job.Status != "dead_lettered" || job.LastErrorCode == nil || *job.LastErrorCode != "WORKER_LEASE_EXPIRED" {
			t.Fatalf("dead-lettered job: %+v", job)
		}
		var messageStatus string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
			t.Fatalf("dead-lettered message status=%q err=%v", messageStatus, err)
		}
		var runStatus string
		if err := env.client.DB.Raw(`SELECT status FROM agent_runs WHERE id = ?`, runID).Scan(&runStatus).Error; err != nil || runStatus != "timed_out" {
			t.Fatalf("expired run status=%q err=%v", runStatus, err)
		}
	})

	t.Run("completed run is reconciled to succeeded", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		messageID, jobID, runID := setupLeased(t, env, 1, "completed")
		worker, err := NewInboundWorker(env.store, completingWhatsAppRuntime("x"), testInboundConfig("worker-sweep"))
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.SweepExpired(context.Background()); err != nil {
			t.Fatal(err)
		}
		var job struct {
			Status        string
			LastErrorCode *string
		}
		if err := env.client.DB.Raw(`SELECT status, last_error_code FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			t.Fatal(err)
		}
		if job.Status != "succeeded" || job.LastErrorCode != nil {
			t.Fatalf("reconciled job: %+v", job)
		}
		var messageStatus string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "completed" {
			t.Fatalf("reconciled message status=%q err=%v", messageStatus, err)
		}
		var runStatus string
		if err := env.client.DB.Raw(`SELECT status FROM agent_runs WHERE id = ?`, runID).Scan(&runStatus).Error; err != nil || runStatus != "completed" {
			t.Fatalf("completed run changed status=%q err=%v", runStatus, err)
		}
	})
}

func TestIntegrationInboundLeaseFencingAndShutdownRelease(t *testing.T) {
	t.Run("lease loss prevents completion", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "Fencing")
		runtime := &scriptedWhatsAppRuntime{handler: func(_ context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
			if err := env.client.DB.Exec(`
				UPDATE agent_runs SET lease_owner = 'intruder', fencing_generation = fencing_generation + 1
				WHERE request_id = ?`, request.RequestID).Error; err != nil {
				return err
			}
			return receive(agent_gateway.Event{ContractVersion: agent_gateway.ContractVersion, RunID: "intruder", EventType: "run.started", Status: "running"})
		}}
		worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-fence"))
		if err != nil {
			t.Fatal(err)
		}
		if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 1 {
			t.Fatalf("fenced scan processed=%d err=%v", processed, err)
		}
		var jobStatus string
		if err := env.client.DB.Raw(`SELECT status FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&jobStatus).Error; err != nil || jobStatus != "leased" {
			t.Fatalf("fenced job status=%q err=%v", jobStatus, err)
		}
		var messageStatus string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "processing" {
			t.Fatalf("fenced message status=%q err=%v", messageStatus, err)
		}
		if env.count(`SELECT count(*) FROM messages WHERE conversation_id = ? AND direction = 'outbound'`, conversationID) != 0 ||
			env.count(`SELECT count(*) FROM message_outbox WHERE message_id IN (SELECT id FROM messages WHERE conversation_id = ?)`, conversationID) != 0 {
			t.Fatal("lease-lost worker completed execution")
		}
	})

	t.Run("shutdown releases queued job", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "Shutdown")
		started := make(chan struct{}, 1)
		runtime := &scriptedWhatsAppRuntime{handler: func(ctx context.Context, _ agent_gateway.ExecutionRequest, _ func(agent_gateway.Event) error) error {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}}
		worker, err := NewInboundWorker(env.store, runtime, testInboundConfig("worker-shutdown"))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := worker.ProcessOnce(ctx)
			done <- err
		}()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("runtime did not start")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("shutdown scan error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown did not finish")
		}
		var job struct {
			Status        string
			LastErrorCode *string
			AgentRunID    *uuid.UUID
			LeaseOwner    *string
		}
		if err := env.client.DB.Raw(`
			SELECT status, last_error_code, agent_run_id, lease_owner
			FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
			t.Fatal(err)
		}
		if job.Status != "queued" || job.LastErrorCode == nil || *job.LastErrorCode != "GO_API_SHUTDOWN" ||
			job.AgentRunID != nil || job.LeaseOwner != nil {
			t.Fatalf("shutdown job: %+v", job)
		}
		var messageStatus string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "queued" {
			t.Fatalf("shutdown message status=%q err=%v", messageStatus, err)
		}
		var run struct {
			Status      string
			FailureCode *string
		}
		if err := env.client.DB.Raw(`
			SELECT status, failure_code FROM agent_runs
			WHERE conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, conversationID).Scan(&run).Error; err != nil {
			t.Fatal(err)
		}
		if run.Status != "cancelled" || run.FailureCode == nil || *run.FailureCode != "GO_API_SHUTDOWN" {
			t.Fatalf("shutdown run: %+v", run)
		}
		if env.count(`SELECT count(*) FROM messages WHERE conversation_id = ? AND direction = 'outbound'`, conversationID) != 0 {
			t.Fatal("shutdown persisted outbound message")
		}
	})

	t.Run("shutdown on final attempt is attempt-neutral and respects ceiling", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		_, messageID, conversationID, jobID, _ := env.inboundMessage(t, "", "Shutdown final attempt")
		started := make(chan struct{}, 1)
		calls := 0
		runtime := &scriptedWhatsAppRuntime{handler: func(ctx context.Context, request agent_gateway.ExecutionRequest, receive func(agent_gateway.Event) error) error {
			calls++
			if calls == 1 {
				started <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			}
			return completingWhatsAppRuntime("Berhasil setelah shutdown").handler(ctx, request, receive)
		}}
		config := testInboundConfig("worker-shutdown-final")
		config.MaxAttempts = 1
		worker, err := NewInboundWorker(env.store, runtime, config)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := worker.ProcessOnce(ctx)
			done <- err
		}()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatal("runtime did not start")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("final-attempt shutdown error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("final-attempt shutdown did not finish")
		}
		var job struct {
			Status        string
			Attempts      int
			MaxAttempts   int
			LastErrorCode *string
			AgentRunID    *uuid.UUID
			LeaseOwner    *string
		}
		readJob := func() {
			t.Helper()
			if err := env.client.DB.Raw(`
				SELECT status, attempts, max_attempts, last_error_code, agent_run_id, lease_owner
				FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
				t.Fatal(err)
			}
		}
		readJob()
		if job.Status != "queued" || job.Attempts != 0 || job.MaxAttempts != 1 ||
			job.LastErrorCode == nil || *job.LastErrorCode != "GO_API_SHUTDOWN" ||
			job.AgentRunID != nil || job.LeaseOwner != nil {
			t.Fatalf("final-attempt shutdown job: %+v", job)
		}
		if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 1 {
			t.Fatalf("post-shutdown retry processed=%d err=%v", processed, err)
		}
		readJob()
		if job.Status != "succeeded" || job.Attempts != 1 || job.MaxAttempts != 1 ||
			job.LastErrorCode != nil || job.LeaseOwner != nil {
			t.Fatalf("final-attempt retried job: %+v", job)
		}
		if len(runtime.snapshot()) != 2 {
			t.Fatalf("runtime calls=%d want 2", len(runtime.snapshot()))
		}
		if env.count(`SELECT count(*) FROM whatsapp_inbound_jobs WHERE id = ? AND attempts > max_attempts`, jobID) != 0 {
			t.Fatal("inbound attempts exceeded max_attempts")
		}
		var messageStatus string
		if err := env.client.DB.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "completed" {
			t.Fatalf("final-attempt message status=%q err=%v", messageStatus, err)
		}
		var outboundCount int64
		if err := env.client.DB.Raw(`SELECT count(*) FROM messages WHERE conversation_id = ? AND direction = 'outbound'`, conversationID).Scan(&outboundCount).Error; err != nil || outboundCount != 1 {
			t.Fatalf("final-attempt outbound count=%d err=%v", outboundCount, err)
		}
	})

	t.Run("claim filters exhausted queued jobs", func(t *testing.T) {
		env := newWhatsappIntegrationEnv(t)
		_, _, _, jobID, _ := env.inboundMessage(t, "", "Exhausted queued")
		if err := env.client.DB.Exec(`
			UPDATE whatsapp_inbound_jobs
			SET status = 'queued', available_at = now(), attempts = 2, max_attempts = 2
			WHERE id = ?`, jobID).Error; err != nil {
			t.Fatal(err)
		}
		runtime := completingWhatsAppRuntime("Tidak boleh jalan")
		config := testInboundConfig("worker-exhausted")
		config.MaxAttempts = 2
		worker, err := NewInboundWorker(env.store, runtime, config)
		if err != nil {
			t.Fatal(err)
		}
		if processed, err := worker.ProcessOnce(context.Background()); err != nil || processed != 0 {
			t.Fatalf("exhausted queued scan processed=%d err=%v", processed, err)
		}
		if len(runtime.snapshot()) != 0 {
			t.Fatal("exhausted queued job invoked runtime")
		}
		var row struct {
			Status   string
			Attempts int
		}
		if err := env.client.DB.Raw(`SELECT status, attempts FROM whatsapp_inbound_jobs WHERE id = ?`, jobID).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != "queued" || row.Attempts != 2 {
			t.Fatalf("exhausted queued job changed: %+v", row)
		}
	})
}
