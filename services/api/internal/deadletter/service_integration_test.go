package deadletter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
)

type integrationEnv struct {
	t         *testing.T
	client    *database.Client
	service   *Service
	channelID uuid.UUID
	prefix    string
}

func newIntegrationEnv(t *testing.T) *integrationEnv {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schemaName := fmt.Sprintf("deadletter_%d", time.Now().UnixNano())
	if _, err := admin.SQL.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		_ = admin.Close()
		t.Fatal(err)
	}
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		_, _ = admin.SQL.ExecContext(ctx, "DROP SCHEMA "+schemaName+" CASCADE")
		_ = admin.Close()
		t.Fatal(err)
	}
	client.SQL.SetMaxOpenConns(1)
	client.SQL.SetMaxIdleConns(1)
	if _, err := client.SQL.ExecContext(ctx, "SET search_path TO "+schemaName+", public"); err != nil {
		_ = client.Close()
		_, _ = admin.SQL.ExecContext(ctx, "DROP SCHEMA "+schemaName+" CASCADE")
		_ = admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_, _ = admin.SQL.ExecContext(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE")
		_ = admin.Close()
	})
	applyDeadLetterMigrations(t, client.SQL)
	var channel struct {
		ID uuid.UUID
	}
	if err := client.DB.Raw(`
		SELECT id FROM channels
		WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`).Scan(&channel).Error; err != nil {
		t.Fatal(err)
	}
	if channel.ID == uuid.Nil {
		t.Fatal("whatsapp waha channel was not seeded")
	}
	prefix := "ws6-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12] + "-"
	env := &integrationEnv{
		t: t, client: client, service: NewService(client.DB),
		channelID: channel.ID, prefix: prefix,
	}
	env.cleanup()
	t.Cleanup(env.cleanup)
	return env
}

func applyDeadLetterMigrations(t *testing.T, db *sql.DB) {
	t.Helper()
	latest, err := migrations.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	for version := int64(1); version <= latest; version++ {
		matches, err := fs.Glob(migrations.Files, fmt.Sprintf("%06d_*.up.sql", version))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) != 1 {
			t.Fatalf("found %d up migration files for version %d", len(matches), version)
		}
		body, err := fs.ReadFile(migrations.Files, matches[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(context.Background(), string(body)); err != nil {
			t.Fatalf("apply migration %d: %v", version, err)
		}
	}
}

func (e *integrationEnv) cleanup() {
	db := e.client.DB
	_ = db.Exec(`DELETE FROM audit_logs WHERE action = ? AND metadata->>'actor' LIKE ?`, AuditAction, e.prefix+"%")
	_ = db.Exec(`DELETE FROM webhook_events WHERE provider_event_id LIKE ?`, e.prefix+"%")
	_ = db.Exec(`DELETE FROM conversations WHERE contact_id IN (SELECT id FROM contacts WHERE provider_address LIKE ?)`, e.prefix+"%")
	_ = db.Exec(`DELETE FROM contacts WHERE provider_address LIKE ?`, e.prefix+"%")
}

func (e *integrationEnv) returningID(query string, args ...any) uuid.UUID {
	e.t.Helper()
	var raw string
	if err := e.client.DB.Raw(query, args...).Scan(&raw).Error; err != nil {
		e.t.Fatal(err)
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *integrationEnv) actor(label string) string {
	return e.prefix + label
}

func (e *integrationEnv) newConversation() uuid.UUID {
	return e.newConversationWithMode("ai")
}

func (e *integrationEnv) newConversationWithMode(handlingMode string) uuid.UUID {
	e.t.Helper()
	contactID := e.returningID(`
		INSERT INTO contacts (channel_id, provider_address)
		VALUES (?, ?) RETURNING id`, e.channelID, e.prefix+uuid.NewString()+"@c.us")
	return e.returningID(`
		INSERT INTO conversations (channel_id, contact_id, status, handling_mode)
		VALUES (?, ?, 'active', ?) RETURNING id`, e.channelID, contactID, handlingMode)
}

func (e *integrationEnv) insertMessage(conversationID uuid.UUID, direction, sender, content, status string) uuid.UUID {
	e.t.Helper()
	contentType := "text"
	return e.returningID(`
		INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content_type, content, status)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		conversationID, e.channelID, direction, sender, contentType, content, status)
}

func (e *integrationEnv) insertInbound(status string, lastError, skipReason *string) (uuid.UUID, uuid.UUID, uuid.UUID) {
	return e.insertInboundInConversation(e.newConversation(), status, lastError, skipReason)
}

func (e *integrationEnv) insertInboundInConversation(conversationID uuid.UUID, status string, lastError, skipReason *string) (uuid.UUID, uuid.UUID, uuid.UUID) {
	e.t.Helper()
	messageID := e.insertMessage(conversationID, "inbound", "contact", "SECRET INBOUND CONTENT", "failed")
	eventID := e.returningID(`
		INSERT INTO webhook_events (provider, provider_event_id, signature_valid, status)
		VALUES ('waha', ?, true, 'processed') RETURNING id`, e.prefix+uuid.NewString())
	attempts := 0
	if status == StatusDeadLettered {
		attempts = 5
	}
	jobID := e.returningID(`
		INSERT INTO whatsapp_inbound_jobs (
			webhook_event_id, message_id, conversation_id, status, attempts, max_attempts,
			last_error_code, skip_reason
		) VALUES (?, ?, ?, ?, ?, 5, ?, ?) RETURNING id`,
		eventID, messageID, conversationID, status, attempts, lastError, skipReason)
	return jobID, messageID, conversationID
}

type outboxFixtureOptions struct {
	handlingMode string
	senderType   string
	linkRun      bool
	runRevision  int64
}

func (e *integrationEnv) insertOutbox(status string, lastError *string) (uuid.UUID, uuid.UUID, uuid.UUID) {
	return e.insertOutboxWithOptions(status, lastError, outboxFixtureOptions{
		handlingMode: "ai", senderType: "agent", linkRun: true, runRevision: 1,
	})
}

func (e *integrationEnv) insertOutboxWithOptions(status string, lastError *string, opts outboxFixtureOptions) (uuid.UUID, uuid.UUID, uuid.UUID) {
	e.t.Helper()
	conversationID := e.newConversationWithMode(opts.handlingMode)
	messageID := e.insertMessage(conversationID, "outbound", opts.senderType, "SECRET OUTBOX CONTENT", "failed")
	if opts.linkRun {
		runID := e.returningID(`
			INSERT INTO agent_runs (
				conversation_id, status, request_id, trace_id, dispatch_state,
				recovery_state, handling_revision
			) VALUES (?, 'completed', ?, ?, 'closed', 'normal', ?) RETURNING id`,
			conversationID, e.prefix+uuid.NewString(), e.prefix+uuid.NewString(), opts.runRevision)
		if err := e.client.DB.Exec(`UPDATE messages SET agent_run_id = ? WHERE id = ?`, runID, messageID).Error; err != nil {
			e.t.Fatal(err)
		}
	}
	payload := `{"recipient":"secret-recipient@c.us","text":"SECRET PAYLOAD CONTENT"}`
	attempts := 0
	if status == StatusDeadLettered {
		attempts = 5
	}
	outboxID := e.returningID(`
		INSERT INTO message_outbox (message_id, idempotency_key, payload, status, attempts, last_error)
		VALUES (?, ?, ?::jsonb, ?, ?, ?) RETURNING id`,
		messageID, e.prefix+uuid.NewString(), payload, status, attempts, lastError)
	return outboxID, messageID, conversationID
}

func strPtr(value string) *string { return &value }

func (e *integrationEnv) auditCount(resourceID uuid.UUID) int64 {
	e.t.Helper()
	var count int64
	if err := e.client.DB.Raw(`
		SELECT count(*) FROM audit_logs
		WHERE action = ? AND resource_id = ?`, AuditAction, resourceID.String()).Scan(&count).Error; err != nil {
		e.t.Fatal(err)
	}
	return count
}

func (e *integrationEnv) inboundState(id uuid.UUID) (status string, attempts int, fencing int64, lastError *string, skipReason *string, messageStatus string) {
	e.t.Helper()
	var row struct {
		Status          string
		Attempts        int
		Fencing         int64
		LastError       *string
		SkipReason      *string
		LeaseOwner      *string
		LeaseExpires    *string
		AgentRunPresent bool
		MessageStatus   string
	}
	if err := e.client.DB.Raw(`
		SELECT job.status, job.attempts, job.fencing_generation AS fencing,
			job.last_error_code AS last_error, job.skip_reason,
			job.lease_owner, job.lease_expires_at::text AS lease_expires,
			(job.agent_run_id IS NOT NULL) AS agent_run_present,
			message.status AS message_status
		FROM whatsapp_inbound_jobs AS job
		JOIN messages AS message ON message.id = job.message_id
		WHERE job.id = ?`, id).Scan(&row).Error; err != nil {
		e.t.Fatal(err)
	}
	if row.LeaseOwner != nil || row.LeaseExpires != nil || row.AgentRunPresent {
		e.t.Fatalf("inbound lease/run fields not cleared: %+v", row)
	}
	return row.Status, row.Attempts, row.Fencing, row.LastError, row.SkipReason, row.MessageStatus
}

func (e *integrationEnv) outboxState(id uuid.UUID) (status string, attempts int, fencing int64, lastError *string, messageStatus string) {
	e.t.Helper()
	var row struct {
		Status        string
		Attempts      int
		Fencing       int64
		LastError     *string
		LeaseOwner    *string
		LeaseExpires  *string
		MessageStatus string
	}
	if err := e.client.DB.Raw(`
		SELECT outbox.status, outbox.attempts, outbox.fencing_generation AS fencing,
			outbox.last_error, outbox.lease_owner, outbox.lease_expires_at::text AS lease_expires,
			message.status AS message_status
		FROM message_outbox AS outbox
		JOIN messages AS message ON message.id = outbox.message_id
		WHERE outbox.id = ?`, id).Scan(&row).Error; err != nil {
		e.t.Fatal(err)
	}
	if row.LeaseOwner != nil || row.LeaseExpires != nil {
		e.t.Fatalf("outbox lease fields not cleared: %+v", row)
	}
	return row.Status, row.Attempts, row.Fencing, row.LastError, row.MessageStatus
}

func TestDeadLetterListInspectAndRedaction(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	inboundID, _, _ := env.insertInbound(StatusDeadLettered, strPtr("WORKER_LEASE_EXPIRED"), nil)
	skippedID, _, _ := env.insertInbound("skipped", nil, strPtr("HUMAN_MODE"))
	outboxID, _, _ := env.insertOutbox(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted))
	ambiguousID, _, _ := env.insertOutbox(StatusDeadLettered, strPtr(OutboxErrorAmbiguous))

	result, err := env.service.List(ctx, ListParams{Queue: QueueAll, Status: StatusDeadLettered, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRET INBOUND CONTENT", "SECRET OUTBOX CONTENT", "SECRET PAYLOAD CONTENT", "secret-recipient@c.us"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("list output leaked %q: %s", secret, encoded)
		}
	}
	foundInbound, foundOutbox, foundSkipped := false, false, false
	for _, item := range result.Inbound {
		if item.ID == inboundID {
			foundInbound = true
			if item.LastErrorCode == nil || *item.LastErrorCode != "WORKER_LEASE_EXPIRED" {
				t.Fatalf("inbound item = %+v", item)
			}
		}
		if item.ID == skippedID {
			foundSkipped = true
		}
	}
	for _, item := range result.Outbox {
		if item.ID == outboxID {
			foundOutbox = true
			if item.LastErrorCode == nil || *item.LastErrorCode != OutboxErrorRetryExhausted {
				t.Fatalf("outbox item = %+v", item)
			}
		}
	}
	if !foundInbound || !foundOutbox || foundSkipped {
		t.Fatalf("dead_lettered list inbound=%t outbox=%t skipped=%t", foundInbound, foundOutbox, foundSkipped)
	}

	skipped, err := env.service.List(ctx, ListParams{Queue: QueueInbound, Status: "skipped", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped.Inbound) != 1 || skipped.Inbound[0].ID != skippedID || skipped.Inbound[0].SkipReason == nil || *skipped.Inbound[0].SkipReason != "HUMAN_MODE" {
		t.Fatalf("skipped list = %+v", skipped)
	}
	ambiguous, err := env.service.List(ctx, ListParams{Queue: QueueOutbox, Status: StatusDeadLettered, ErrorCode: OutboxErrorAmbiguous, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(ambiguous.Outbox) != 1 || ambiguous.Outbox[0].ID != ambiguousID {
		t.Fatalf("ambiguous list = %+v", ambiguous)
	}

	inspection, err := env.service.Inspect(ctx, QueueInbound, inboundID)
	if err != nil {
		t.Fatal(err)
	}
	if !inspection.RequeuePolicy.Allowed || inspection.RequeuePolicy.Code != PolicyAllowed {
		t.Fatalf("inbound inspection = %+v", inspection)
	}
	if inspection.PolicyContext.HandlingMode != "ai" || inspection.PolicyContext.HandlingRevision != 1 || inspection.PolicyContext.SenderType != nil {
		t.Fatalf("inbound policy context = %+v", inspection.PolicyContext)
	}
	inspectJSON, err := json.Marshal(inspection)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(inspectJSON), "SECRET INBOUND CONTENT") {
		t.Fatalf("inspect leaked content: %s", inspectJSON)
	}
	ambiguousInspection, err := env.service.Inspect(ctx, QueueOutbox, ambiguousID)
	if err != nil {
		t.Fatal(err)
	}
	if ambiguousInspection.RequeuePolicy.Allowed || ambiguousInspection.RequeuePolicy.Code != "AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL" {
		t.Fatalf("ambiguous inspection = %+v", ambiguousInspection)
	}
	if ambiguousInspection.PolicyContext.HandlingMode != "ai" || ambiguousInspection.PolicyContext.HandlingRevision != 1 ||
		ambiguousInspection.PolicyContext.SenderType == nil || *ambiguousInspection.PolicyContext.SenderType != "agent" ||
		ambiguousInspection.PolicyContext.AgentRunHandlingRevision == nil || *ambiguousInspection.PolicyContext.AgentRunHandlingRevision != 1 {
		t.Fatalf("outbox policy context = %+v", ambiguousInspection.PolicyContext)
	}
	if _, err := env.service.Inspect(ctx, QueueInbound, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing inspect err = %v", err)
	}
	if _, err := env.service.List(ctx, ListParams{Limit: 201}); err == nil {
		t.Fatal("limit above maximum accepted")
	}
}

func TestDeadLetterRequeueInboundDryRunAndAudit(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	jobID, _, _ := env.insertInbound(StatusDeadLettered, strPtr("WORKER_LEASE_EXPIRED"), nil)
	actor := env.actor("operator-inbound")
	params := RequeueParams{Queue: QueueInbound, ID: jobID, Actor: actor, Reason: "runtime recovered", DryRun: true}

	dry, err := env.service.Requeue(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.Requeued || dry.AuditLogID != nil || dry.StatusBefore != StatusDeadLettered {
		t.Fatalf("dry-run result = %+v", dry)
	}
	if env.auditCount(jobID) != 0 {
		t.Fatal("dry-run wrote audit")
	}
	status, attempts, fencing, lastError, skipReason, messageStatus := env.inboundState(jobID)
	if status != StatusDeadLettered || attempts != 5 || fencing != 1 || lastError == nil || *lastError != "WORKER_LEASE_EXPIRED" || messageStatus != "failed" {
		t.Fatalf("dry-run mutated state: status=%s attempts=%d fencing=%d error=%v message=%s", status, attempts, fencing, lastError, messageStatus)
	}

	params.DryRun = false
	done, err := env.service.Requeue(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if done.DryRun || !done.Requeued || done.AuditLogID == nil || done.StatusBefore != StatusDeadLettered || done.StatusAfter != "queued" || done.AttemptsBefore != 5 || done.AttemptsAfter != 0 || done.ErrorCodeAfter != nil {
		t.Fatalf("requeue result = %+v", done)
	}
	status, attempts, fencing, lastError, skipReason, messageStatus = env.inboundState(jobID)
	if status != "queued" || attempts != 0 || fencing != 2 || lastError != nil || skipReason != nil || messageStatus != "queued" {
		t.Fatalf("requeued inbound state: status=%s attempts=%d fencing=%d error=%v skip=%v message=%s", status, attempts, fencing, lastError, skipReason, messageStatus)
	}
	staleUpdate := env.client.DB.Exec(`
		UPDATE whatsapp_inbound_jobs
		SET status = 'dead_lettered', last_error_code = 'STALE_WORKER'
		WHERE id = ? AND status = 'queued' AND fencing_generation = 1`, jobID)
	if staleUpdate.Error != nil {
		t.Fatal(staleUpdate.Error)
	}
	if staleUpdate.RowsAffected != 0 {
		t.Fatalf("stale fencing generation updated %d rows", staleUpdate.RowsAffected)
	}
	var audit struct {
		Action       string
		ResourceType string
		ResourceID   string
		Metadata     []byte
	}
	if err := env.client.DB.Raw(`
		SELECT action, resource_type, resource_id, metadata
		FROM audit_logs WHERE id = ?`, *done.AuditLogID).Scan(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.Action != AuditAction || audit.ResourceType != "whatsapp_inbound_job" || audit.ResourceID != jobID.String() {
		t.Fatalf("audit = %+v", audit)
	}
	var metadata map[string]any
	if err := json.Unmarshal(audit.Metadata, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata["actor"] != actor || metadata["reason"] != "runtime recovered" || metadata["queue"] != QueueInbound ||
		metadata["prior_status"] != StatusDeadLettered || metadata["prior_error_code"] != "WORKER_LEASE_EXPIRED" || metadata["prior_attempts"] != float64(5) {
		t.Fatalf("audit metadata = %+v", metadata)
	}
	if strings.Contains(string(audit.Metadata), "SECRET") {
		t.Fatalf("audit metadata leaked content: %s", audit.Metadata)
	}

	if _, err := env.service.Requeue(ctx, params); err == nil {
		t.Fatal("second requeue succeeded")
	} else {
		var policyErr *PolicyError
		if !errors.As(err, &policyErr) || policyErr.Code != "NOT_DEAD_LETTERED" {
			t.Fatalf("second requeue err = %v", err)
		}
	}
	if env.auditCount(jobID) != 1 {
		t.Fatalf("audit count after duplicate = %d", env.auditCount(jobID))
	}
}

func TestDeadLetterRequeueOutboxRetryAndAmbiguousPolicy(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	outboxID, _, _ := env.insertOutbox(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted))
	actor := env.actor("operator-outbox")
	params := RequeueParams{Queue: QueueOutbox, ID: outboxID, Actor: actor, Reason: "provider quota restored", DryRun: true}

	dry, err := env.service.Requeue(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.Requeued || dry.AuditLogID != nil {
		t.Fatalf("dry-run result = %+v", dry)
	}
	status, attempts, fencing, lastError, messageStatus := env.outboxState(outboxID)
	if status != StatusDeadLettered || attempts != 5 || fencing != 1 || lastError == nil || *lastError != OutboxErrorRetryExhausted || messageStatus != "failed" {
		t.Fatalf("dry-run mutated outbox: status=%s attempts=%d fencing=%d error=%v message=%s", status, attempts, fencing, lastError, messageStatus)
	}

	params.DryRun = false
	done, err := env.service.Requeue(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if !done.Requeued || done.AuditLogID == nil || done.StatusAfter != "pending" || done.ErrorCodeAfter != nil {
		t.Fatalf("requeue result = %+v", done)
	}
	encoded, _ := json.Marshal(done)
	if strings.Contains(string(encoded), "SECRET") || strings.Contains(string(encoded), "secret-recipient@c.us") {
		t.Fatalf("result leaked outbox content: %s", encoded)
	}
	status, attempts, fencing, lastError, messageStatus = env.outboxState(outboxID)
	if status != "pending" || attempts != 0 || fencing != 2 || lastError != nil || messageStatus != "queued" {
		t.Fatalf("requeued outbox state: status=%s attempts=%d fencing=%d error=%v message=%s", status, attempts, fencing, lastError, messageStatus)
	}
	var rawPayload string
	if err := env.client.DB.Raw(`SELECT payload::text FROM message_outbox WHERE id = ?`, outboxID).Scan(&rawPayload).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rawPayload, "SECRET PAYLOAD CONTENT") {
		t.Fatalf("requeue altered payload: %s", rawPayload)
	}
	var metadataText string
	if err := env.client.DB.Raw(`SELECT metadata::text FROM audit_logs WHERE id = ?`, *done.AuditLogID).Scan(&metadataText).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(metadataText, "SECRET") {
		t.Fatalf("audit leaked payload: %s", metadataText)
	}
	if env.auditCount(outboxID) != 1 {
		t.Fatalf("audit count = %d", env.auditCount(outboxID))
	}

	ambiguousID, ambiguousMessageID, _ := env.insertOutbox(StatusDeadLettered, strPtr(OutboxErrorAmbiguous))
	for _, dryRun := range []bool{true, false} {
		_, err := env.service.Requeue(ctx, RequeueParams{
			Queue: QueueOutbox, ID: ambiguousID, Actor: env.actor("operator-ambiguous"),
			Reason: "try resend", DryRun: dryRun,
		})
		var policyErr *PolicyError
		if !errors.As(err, &policyErr) || policyErr.Code != "AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL" {
			t.Fatalf("ambiguous dry_run=%t err = %v", dryRun, err)
		}
	}
	status, attempts, _, lastError, messageStatus = env.outboxState(ambiguousID)
	if status != StatusDeadLettered || attempts != 5 || lastError == nil || *lastError != OutboxErrorAmbiguous || messageStatus != "failed" {
		t.Fatalf("ambiguous outbox mutated: status=%s attempts=%d error=%v message=%s", status, attempts, lastError, messageStatus)
	}
	if env.auditCount(ambiguousID) != 0 || env.auditCount(ambiguousMessageID) != 0 {
		t.Fatal("ambiguous refusal wrote audit")
	}
}

func TestDeadLetterRefusesCancelledAndSkippedRows(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	skippedID, _, _ := env.insertInbound("skipped", nil, strPtr("HUMAN_MODE"))
	cancelledInboundID, _, _ := env.insertInbound("cancelled", strPtr("HANDLING_TAKEOVER"), nil)
	cancelledOutboxID, _, _ := env.insertOutbox("cancelled", nil)

	cases := []struct {
		queue string
		id    uuid.UUID
		code  string
	}{
		{QueueInbound, skippedID, "SKIPPED_REQUIRES_OWNER_RESOLUTION"},
		{QueueInbound, cancelledInboundID, "CANCELLED_REQUIRES_OWNER_RESOLUTION"},
		{QueueOutbox, cancelledOutboxID, "CANCELLED_REQUIRES_OWNER_RESOLUTION"},
	}
	for _, tc := range cases {
		for _, dryRun := range []bool{true, false} {
			_, err := env.service.Requeue(ctx, RequeueParams{
				Queue: tc.queue, ID: tc.id, Actor: env.actor("operator-refusal"),
				Reason: "attempt resolution", DryRun: dryRun,
			})
			var policyErr *PolicyError
			if !errors.As(err, &policyErr) || policyErr.Code != tc.code {
				t.Fatalf("%s id=%s dry_run=%t err = %v", tc.queue, tc.id, dryRun, err)
			}
		}
		if env.auditCount(tc.id) != 0 {
			t.Fatalf("refused row %s wrote audit", tc.id)
		}
	}
	status, _, _, _, skipReason, messageStatus := env.inboundState(skippedID)
	if status != "skipped" || skipReason == nil || *skipReason != "HUMAN_MODE" || messageStatus != "failed" {
		t.Fatalf("skipped row mutated: status=%s skip=%v message=%s", status, skipReason, messageStatus)
	}
	status, _, _, lastError, messageStatus := env.outboxState(cancelledOutboxID)
	if status != "cancelled" || lastError != nil || messageStatus != "failed" {
		t.Fatalf("cancelled outbox mutated: status=%s error=%v message=%s", status, lastError, messageStatus)
	}
}

func TestDeadLetterAuditFailureRollsBackRequeue(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	jobID, _, _ := env.insertInbound(StatusDeadLettered, strPtr("TIMEOUT"), nil)
	actor := env.actor("rollback-operator")
	suffix := strings.ReplaceAll(env.prefix, "-", "_")
	triggerName := "reject_dead_letter_audit_" + suffix
	functionName := "reject_dead_letter_audit_fn_" + suffix
	if err := env.client.DB.Exec(fmt.Sprintf(`
		CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.action = '%s' AND NEW.metadata->>'actor' = '%s' THEN
				RAISE EXCEPTION 'forced audit failure';
			END IF;
			RETURN NEW;
		END $$`, functionName, AuditAction, actor)).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.client.DB.Exec(fmt.Sprintf(`
		CREATE TRIGGER %s BEFORE INSERT ON audit_logs
		FOR EACH ROW EXECUTE FUNCTION %s()`, triggerName, functionName)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.client.DB.Exec(fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON audit_logs`, triggerName))
		_ = env.client.DB.Exec(fmt.Sprintf(`DROP FUNCTION IF EXISTS %s()`, functionName))
	})

	_, err := env.service.Requeue(ctx, RequeueParams{
		Queue: QueueInbound, ID: jobID, Actor: actor, Reason: "must roll back",
	})
	if err == nil || !strings.Contains(err.Error(), "record dead-letter audit") {
		t.Fatalf("requeue err = %v", err)
	}
	status, attempts, fencing, lastError, _, messageStatus := env.inboundState(jobID)
	if status != StatusDeadLettered || attempts != 5 || fencing != 1 || lastError == nil || *lastError != "TIMEOUT" || messageStatus != "failed" {
		t.Fatalf("audit failure left partial mutation: status=%s attempts=%d fencing=%d error=%v message=%s", status, attempts, fencing, lastError, messageStatus)
	}
}

func TestDeadLetterConcurrentRequeueAllowsOneWinner(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	outboxID, _, _ := env.insertOutbox(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted))
	params := RequeueParams{
		Queue: QueueOutbox, ID: outboxID,
		Actor: env.actor("concurrent-operator"), Reason: "single winner",
	}
	start := make(chan struct{})
	type outcome struct {
		result RequeueResult
		err    error
	}
	outcomes := make(chan outcome, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := env.service.Requeue(ctx, params)
			outcomes <- outcome{result: result, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(outcomes)

	var winners, refusals int
	for outcome := range outcomes {
		if outcome.err == nil {
			if !outcome.result.Requeued {
				t.Fatalf("success without requeue: %+v", outcome.result)
			}
			winners++
			continue
		}
		var policyErr *PolicyError
		if !errors.As(outcome.err, &policyErr) || policyErr.Code != "NOT_DEAD_LETTERED" {
			t.Fatalf("unexpected concurrent error: %v", outcome.err)
		}
		refusals++
	}
	if winners != 1 || refusals != 1 {
		t.Fatalf("winners=%d refusals=%d", winners, refusals)
	}
	if env.auditCount(outboxID) != 1 {
		t.Fatalf("audit count = %d", env.auditCount(outboxID))
	}
}

func TestDeadLetterRefusesFencedHandlingRows(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	humanConversation := env.newConversationWithMode("human")
	humanInboundID, _, _ := env.insertInboundInConversation(humanConversation, StatusDeadLettered, strPtr("WORKER_LEASE_EXPIRED"), nil)
	humanAgentOutboxID, _, _ := env.insertOutboxWithOptions(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted), outboxFixtureOptions{
		handlingMode: "human", senderType: "agent", linkRun: true, runRevision: 1,
	})
	missingRunOutboxID, _, _ := env.insertOutboxWithOptions(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted), outboxFixtureOptions{
		handlingMode: "ai", senderType: "agent", linkRun: false,
	})
	staleOutboxID, _, staleConversationID := env.insertOutbox(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted))
	if err := env.client.DB.Exec(`UPDATE conversations SET handling_revision = 2 WHERE id = ?`, staleConversationID).Error; err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name           string
		queue          string
		id             uuid.UUID
		code           string
		handlingMode   string
		senderType     string
		runRevisionNil bool
	}{
		{"inbound human mode", QueueInbound, humanInboundID, "INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION", "human", "", true},
		{"outbox human mode", QueueOutbox, humanAgentOutboxID, "OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION", "human", "agent", false},
		{"outbox missing agent run", QueueOutbox, missingRunOutboxID, "OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION", "ai", "agent", true},
		{"outbox stale agent run revision", QueueOutbox, staleOutboxID, "OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION", "ai", "agent", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inspection, err := env.service.Inspect(ctx, tc.queue, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if inspection.RequeuePolicy.Allowed || inspection.RequeuePolicy.Code != tc.code {
				t.Fatalf("inspection policy = %+v", inspection.RequeuePolicy)
			}
			if inspection.PolicyContext.HandlingMode != tc.handlingMode {
				t.Fatalf("policy context = %+v", inspection.PolicyContext)
			}
			if tc.queue == QueueOutbox {
				if inspection.PolicyContext.SenderType == nil || *inspection.PolicyContext.SenderType != tc.senderType {
					t.Fatalf("outbox policy context = %+v", inspection.PolicyContext)
				}
				if (inspection.PolicyContext.AgentRunHandlingRevision == nil) != tc.runRevisionNil {
					t.Fatalf("outbox run revision context = %+v", inspection.PolicyContext)
				}
			}
			encoded, err := json.Marshal(inspection)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "SECRET") {
				t.Fatalf("inspection leaked content: %s", encoded)
			}
			for _, dryRun := range []bool{true, false} {
				_, err := env.service.Requeue(ctx, RequeueParams{
					Queue: tc.queue, ID: tc.id, Actor: env.actor("fenced-refusal"),
					Reason: "operator requested retry", DryRun: dryRun,
				})
				var policyErr *PolicyError
				if !errors.As(err, &policyErr) || policyErr.Code != tc.code {
					t.Fatalf("dry_run=%t err = %v", dryRun, err)
				}
			}
			if env.auditCount(tc.id) != 0 {
				t.Fatal("fenced refusal wrote audit")
			}
		})
	}
	status, attempts, fencing, lastError, _, messageStatus := env.inboundState(humanInboundID)
	if status != StatusDeadLettered || attempts != 5 || fencing != 1 || lastError == nil || *lastError != "WORKER_LEASE_EXPIRED" || messageStatus != "failed" {
		t.Fatalf("human inbound mutated: status=%s attempts=%d fencing=%d error=%v message=%s", status, attempts, fencing, lastError, messageStatus)
	}
	status, attempts, fencing, lastError, messageStatus = env.outboxState(staleOutboxID)
	if status != StatusDeadLettered || attempts != 5 || fencing != 1 || lastError == nil || *lastError != OutboxErrorRetryExhausted || messageStatus != "failed" {
		t.Fatalf("stale outbox mutated: status=%s attempts=%d fencing=%d error=%v message=%s", status, attempts, fencing, lastError, messageStatus)
	}

	// Non-agent outbox rows are not dispatcher-fenced and keep the existing retry policy.
	nonAgentID, _, _ := env.insertOutboxWithOptions(StatusDeadLettered, strPtr(OutboxErrorRetryExhausted), outboxFixtureOptions{
		handlingMode: "human", senderType: "system", linkRun: false,
	})
	nonAgentInspection, err := env.service.Inspect(ctx, QueueOutbox, nonAgentID)
	if err != nil {
		t.Fatal(err)
	}
	if !nonAgentInspection.RequeuePolicy.Allowed || nonAgentInspection.RequeuePolicy.Code != PolicyAllowed {
		t.Fatalf("non-agent inspection = %+v", nonAgentInspection)
	}
	result, err := env.service.Requeue(ctx, RequeueParams{
		Queue: QueueOutbox, ID: nonAgentID, Actor: env.actor("non-agent-operator"), Reason: "provider recovered",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Requeued || result.AuditLogID == nil {
		t.Fatalf("non-agent requeue = %+v", result)
	}
	status, _, _, lastError, messageStatus = env.outboxState(nonAgentID)
	if status != "pending" || lastError != nil || messageStatus != "queued" {
		t.Fatalf("non-agent outbox state: status=%s error=%v message=%s", status, lastError, messageStatus)
	}
}

func TestDeadLetterValidationDoesNotTouchDatabase(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()
	jobID, _, _ := env.insertInbound(StatusDeadLettered, strPtr("TIMEOUT"), nil)
	if _, err := env.service.Requeue(ctx, RequeueParams{Queue: QueueInbound, ID: jobID, Reason: "missing actor"}); err == nil {
		t.Fatal("missing actor accepted")
	}
	if _, err := env.service.Requeue(ctx, RequeueParams{Queue: QueueInbound, ID: jobID, Actor: "op"}); err == nil {
		t.Fatal("missing reason accepted")
	}
	if _, err := env.service.Requeue(ctx, RequeueParams{Queue: "bogus", ID: jobID, Actor: "op", Reason: "why"}); err == nil {
		t.Fatal("invalid queue accepted")
	}
	if _, err := env.service.Requeue(ctx, RequeueParams{Queue: QueueInbound, ID: uuid.Nil, Actor: "op", Reason: "why"}); err == nil {
		t.Fatal("nil id accepted")
	}
	if env.auditCount(jobID) != 0 {
		t.Fatal("validation wrote audit")
	}
}
