package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	platformredis "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/redis"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
	"gorm.io/gorm"
)

func monitoringIntegrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	schemaName := fmt.Sprintf("monitoring_%d", time.Now().UnixNano())
	if _, err := admin.SQL.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		_ = admin.Close()
		t.Fatal(err)
	}
	client, err := database.Open(ctx, url)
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
	applyMonitoringMigrations(t, client.SQL)
	return client.DB
}

func applyMonitoringMigrations(t *testing.T, db *sql.DB) {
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

func mustExec(t *testing.T, db *gorm.DB, query string, args ...any) {
	t.Helper()
	if err := db.Exec(query, args...).Error; err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

// seedMonitoringFixture inserts one isolated set of rows for every aggregate
// the snapshot reads. Counts are asserted as deltas against a baseline snapshot
// so the test also runs against a shared scratch database.
func seedMonitoringFixture(t *testing.T, db *gorm.DB) (provider, model, channelKey string) {
	t.Helper()
	orgID := uuid.New()
	mustExec(t, db, `INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Monitoring Test Org')`, orgID, "mon-"+orgID.String())
	unitID := uuid.New()
	mustExec(t, db, `INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Monitoring Unit', ?, ?)`,
		unitID, unitID.String()[:8], unitID.String(), orgID)
	userID := uuid.New()
	mustExec(t, db, `INSERT INTO users (id, email, display_name, organization_id, status) VALUES (?, ?, 'Monitoring User', ?, 'active')`,
		userID, "mon-"+userID.String()+"@example.test", orgID)

	channelID := uuid.New()
	channelKey = "anvilmon-" + channelID.String()
	mustExec(t, db, `INSERT INTO channels (id, key, type, provider, status) VALUES (?, ?, 'web', 'test', 'active')`, channelID, channelKey)
	contactID := uuid.New()
	mustExec(t, db, `INSERT INTO contacts (id, channel_id, provider_address, display_name) VALUES (?, ?, ?, 'Monitoring Contact')`,
		contactID, channelID, "mon-"+contactID.String()+"@example.test")

	mkConversation := func(title string) uuid.UUID {
		id := uuid.New()
		mustExec(t, db, `INSERT INTO conversations (id, channel_id, contact_id, status, education_unit_id, owner_user_id, title, handling_mode)
			VALUES (?, ?, ?, 'active', ?, ?, ?, 'ai')`, id, channelID, contactID, unitID, userID, title)
		return id
	}
	conv := mkConversation("Monitoring Conversation")
	convActiveQueued := mkConversation("Monitoring Active Queued")
	convActiveRunning := mkConversation("Monitoring Active Running")

	mkMessage := func(conversationID uuid.UUID, direction string) uuid.UUID {
		id := uuid.New()
		mustExec(t, db, `INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content_type, content, status)
			VALUES (?, ?, ?, ?, 'contact', 'text', 'fixture', 'received')`, id, conversationID, channelID, direction)
		return id
	}

	// Inbound queue: one row per status, plus an expired lease and an old queued row.
	webhookIDs := make([]uuid.UUID, 0, 7)
	inboundStatuses := []string{"queued", "leased", "succeeded", "failed", "dead_lettered", "skipped", "cancelled"}
	for _, status := range inboundStatuses {
		webhookID := uuid.New()
		webhookIDs = append(webhookIDs, webhookID)
		mustExec(t, db, `INSERT INTO webhook_events (id, provider, provider_event_id, status) VALUES (?, 'waha', ?, 'processed')`,
			webhookID, "evt-"+webhookID.String())
		messageID := mkMessage(conv, "inbound")
		createdAt := time.Now().UTC()
		if status == "queued" {
			createdAt = createdAt.Add(-10 * time.Minute)
		}
		var leaseOwner any
		var leaseExpires any
		if status == "leased" {
			leaseOwner = "worker-1"
			leaseExpires = time.Now().UTC().Add(-time.Minute)
		}
		mustExec(t, db, `INSERT INTO whatsapp_inbound_jobs (webhook_event_id, message_id, conversation_id, status, lease_owner, lease_expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`, webhookID, messageID, conv, status, leaseOwner, leaseExpires)
		if status == "queued" {
			mustExec(t, db, `UPDATE whatsapp_inbound_jobs SET created_at = ? WHERE message_id = ?`, createdAt, messageID)
		}
	}

	oldDeadLetterAt := time.Now().UTC().Add(-48 * time.Hour)
	oldWebhookID := uuid.New()
	webhookIDs = append(webhookIDs, oldWebhookID)
	mustExec(t, db, `INSERT INTO webhook_events (id, provider, provider_event_id, status) VALUES (?, 'waha', ?, 'processed')`,
		oldWebhookID, "evt-"+oldWebhookID.String())
	oldInboundMessageID := mkMessage(conv, "inbound")
	mustExec(t, db, `INSERT INTO whatsapp_inbound_jobs (webhook_event_id, message_id, conversation_id, status, created_at, updated_at)
		VALUES (?, ?, ?, 'dead_lettered', ?, ?)`, oldWebhookID, oldInboundMessageID, conv, oldDeadLetterAt, oldDeadLetterAt)

	// Outbox: one row per status, plus an expired processing lease and an old pending row.
	outboxStatuses := []string{"pending", "processing", "sent", "failed", "dead_lettered", "cancelled"}
	for _, status := range outboxStatuses {
		messageID := mkMessage(conv, "outbound")
		createdAt := time.Now().UTC()
		if status == "pending" {
			createdAt = createdAt.Add(-20 * time.Minute)
		}
		var leaseOwner any
		var leaseExpires any
		if status == "processing" {
			leaseOwner = "dispatcher-1"
			leaseExpires = time.Now().UTC().Add(-time.Minute)
		}
		outboxID := uuid.New()
		mustExec(t, db, `INSERT INTO message_outbox (id, message_id, idempotency_key, payload, status, lease_owner, lease_expires_at)
			VALUES (?, ?, ?, '{}'::jsonb, ?, ?, ?)`, outboxID, messageID, "outbox-"+outboxID.String(), status, leaseOwner, leaseExpires)
		if status == "pending" {
			mustExec(t, db, `UPDATE message_outbox SET created_at = ? WHERE id = ?`, createdAt, outboxID)
		}
	}
	oldOutboxID := uuid.New()
	oldOutboxMessageID := mkMessage(conv, "outbound")
	mustExec(t, db, `INSERT INTO message_outbox (id, message_id, idempotency_key, payload, status, created_at, updated_at)
		VALUES (?, ?, ?, '{}'::jsonb, 'dead_lettered', ?, ?)`,
		oldOutboxID, oldOutboxMessageID, "old-outbox-"+oldOutboxID.String(), oldDeadLetterAt, oldDeadLetterAt)

	// Agent runs: active queued/running rows on separate conversations (one active
	// per conversation) and one terminal row per outcome.
	insertRun := func(conversationID uuid.UUID, status string, createdAt time.Time, completedAt *time.Time, failureCode any) {
		id := uuid.New()
		mustExec(t, db, `INSERT INTO agent_runs (id, conversation_id, status, request_id, trace_id, created_at, completed_at, failure_code)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, conversationID, status, "req-"+id.String(), "trace-"+id.String(), createdAt, completedAt, failureCode)
	}
	now := time.Now().UTC()
	insertRun(convActiveQueued, "queued", now.Add(-10*time.Minute), nil, nil)
	insertRun(convActiveRunning, "running", now.Add(-time.Minute), nil, nil)
	for _, status := range []string{"completed", "failed", "cancelled", "timed_out"} {
		completedAt := now
		var failureCode any
		if status == "failed" {
			completedAt = now.Add(time.Second)
			failureCode = "TEST_MONITOR_FAIL"
		}
		insertRun(conv, status, now.Add(-time.Hour), &completedAt, failureCode)
	}

	// Knowledge ingestion: failed, stale queued, expired leased, and a healthy
	// succeeded job that must not count as attention.
	insertKnowledgeJob := func(state string, createdAt time.Time, leaseOwner, leaseExpires any) {
		documentID := uuid.New()
		versionID := uuid.New()
		mustExec(t, db, `INSERT INTO knowledge_documents (id, title, education_unit_id, category, status, created_by)
			VALUES (?, 'Monitoring Doc', ?, 'general', 'draft', ?)`, documentID, unitID, userID)
		mustExec(t, db, `INSERT INTO knowledge_document_versions (id, document_id, version_number, status, source_object_key, original_filename, mime_type, created_by)
			VALUES (?, ?, 1, 'processing', ?, 'monitoring.pdf', 'application/pdf', ?)`,
			versionID, documentID, "mon/"+versionID.String()+".pdf", userID)
		jobID := uuid.New()
		mustExec(t, db, `INSERT INTO knowledge_ingestion_jobs (id, version_id, job_kind, state, lease_owner, lease_expires_at, created_at, updated_at)
			VALUES (?, ?, 'extract', ?, ?, ?, ?, ?)`, jobID, versionID, state, leaseOwner, leaseExpires, createdAt, createdAt)
	}
	insertKnowledgeJob("failed", now.Add(-time.Minute), nil, nil)
	insertKnowledgeJob("queued", now.Add(-11*time.Minute), nil, nil)
	insertKnowledgeJob("leased", now.Add(-2*time.Minute), "worker-1", now.Add(-time.Minute))
	insertKnowledgeJob("succeeded", now.Add(-time.Hour), nil, nil)

	providerID := uuid.New()
	provider = "anvilmon-" + providerID.String()[:8]
	model = "monitor-chat-model"
	mustExec(t, db, `INSERT INTO ai_provider_configs (id, provider, credential_ref, status) VALUES (?, ?, 'env:TEST_PROVIDER', 'active')`,
		providerID, provider)
	mustExec(t, db, `INSERT INTO ai_model_configs (provider_config_id, model, purpose, status) VALUES (?, ?, 'chat', 'active')`,
		providerID, model)

	t.Cleanup(func() {
		cleanup := func(query string, args ...any) {
			if err := db.Exec(query, args...).Error; err != nil {
				t.Logf("monitoring fixture cleanup %q: %v", query, err)
			}
		}
		cleanup(`DELETE FROM conversations WHERE channel_id = ?`, channelID)
		for _, webhookID := range webhookIDs {
			cleanup(`DELETE FROM webhook_events WHERE id = ?`, webhookID)
		}
		cleanup(`DELETE FROM contacts WHERE channel_id = ?`, channelID)
		cleanup(`DELETE FROM channels WHERE id = ?`, channelID)
		cleanup(`DELETE FROM knowledge_documents WHERE education_unit_id = ?`, unitID)
		cleanup(`DELETE FROM ai_provider_configs WHERE id = ?`, providerID)
		cleanup(`DELETE FROM users WHERE id = ?`, userID)
		cleanup(`DELETE FROM education_units WHERE id = ?`, unitID)
		cleanup(`DELETE FROM organizations WHERE id = ?`, orgID)
	})
	return provider, model, channelKey
}

func restoreWhatsAppChannel(t *testing.T, db *gorm.DB) {
	t.Helper()
	var original struct {
		Status string
	}
	if err := db.Raw(`
		SELECT status FROM channels
		WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`).Scan(&original).Error; err != nil {
		t.Fatal(err)
	}
	if original.Status == "" {
		t.Fatal("whatsapp waha channel was not seeded")
	}
	mustExec(t, db, `UPDATE channels SET status = 'active'
		WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`)
	t.Cleanup(func() {
		_ = db.Exec(`UPDATE channels SET status = ?
			WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`, original.Status).Error
	})
}

func TestMonitoringSnapshotPostgresAggregates(t *testing.T) {
	db := monitoringIntegrationDB(t)
	restoreWhatsAppChannel(t, db)
	okRedis := pingFunc(func(context.Context) error { return nil })
	service := NewService(db, okRedis, Config{
		WAHAConfigured:      true,
		AgentRuntimeEnabled: true,
		EmbeddingEnabled:    true,
	})

	ctx := context.Background()
	before, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatalf("baseline snapshot: %v", err)
	}
	if before.Components.Embedding.Status != "disabled" || before.Components.Embedding.Enabled || before.Components.Embedding.Mode != "fts_only" {
		t.Fatalf("embedding must stay disabled/fts_only: %+v", before.Components.Embedding)
	}

	provider, model, channelKey := seedMonitoringFixture(t, db)

	after, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if after.Components.Postgres.Status != "ok" || after.Components.Postgres.ErrorCode != nil {
		t.Fatalf("postgres component = %+v", after.Components.Postgres)
	}
	if after.Components.Redis.Status != "ok" || after.Components.Redis.ErrorCode != nil {
		t.Fatalf("redis component = %+v", after.Components.Redis)
	}
	if after.Components.WAHA.Status != "ok" || after.Components.WAHA.SessionStatus != "connected" ||
		after.Components.WAHA.ObservedAt == nil || after.Components.WAHA.ErrorCode != nil {
		t.Fatalf("waha component = %+v", after.Components.WAHA)
	}
	if after.Components.Embedding.Status != "disabled" || after.Components.Embedding.Enabled || after.Components.Embedding.Mode != "fts_only" {
		t.Fatalf("embedding must stay disabled/fts_only: %+v", after.Components.Embedding)
	}

	inboundBefore, inboundAfter := before.Components.Queues.Inbound, after.Components.Queues.Inbound
	// Other packages may write the same tables in parallel; every delta is a
	// lower bound that must include the fixture row for that field.
	if inboundAfter.Counts.Queued-inboundBefore.Counts.Queued < 1 ||
		inboundAfter.Counts.Leased-inboundBefore.Counts.Leased < 1 ||
		inboundAfter.Counts.DeadLettered-inboundBefore.Counts.DeadLettered < 2 ||
		inboundAfter.Last24h.Succeeded-inboundBefore.Last24h.Succeeded < 1 ||
		inboundAfter.Last24h.Failed-inboundBefore.Last24h.Failed < 1 ||
		inboundAfter.Last24h.DeadLettered-inboundBefore.Last24h.DeadLettered < 1 ||
		inboundAfter.Last24h.Skipped-inboundBefore.Last24h.Skipped < 1 ||
		inboundAfter.Last24h.Cancelled-inboundBefore.Last24h.Cancelled < 1 ||
		inboundAfter.ExpiredLeases-inboundBefore.ExpiredLeases < 1 {
		t.Fatalf("inbound queue delta mismatch: before=%+v after=%+v", inboundBefore, inboundAfter)
	}
	if inboundAfter.OldestQueuedAgeSeconds == nil || *inboundAfter.OldestQueuedAgeSeconds < 600 {
		t.Fatalf("oldest queued age = %v, want >= 600", inboundAfter.OldestQueuedAgeSeconds)
	}
	if inboundAfter.OldestDeadLetterAgeSeconds == nil || *inboundAfter.OldestDeadLetterAgeSeconds < 47*60*60 {
		t.Fatalf("oldest dead-letter age = %v, want >= 47h", inboundAfter.OldestDeadLetterAgeSeconds)
	}
	if inboundAfter.Status != "degraded" || inboundAfter.ErrorCode != nil {
		t.Fatalf("inbound queue status = %+v, want degraded", inboundAfter)
	}

	outboxBefore, outboxAfter := before.Components.Queues.Outbox, after.Components.Queues.Outbox
	if outboxAfter.Counts.Pending-outboxBefore.Counts.Pending < 1 ||
		outboxAfter.Counts.Processing-outboxBefore.Counts.Processing < 1 ||
		outboxAfter.Counts.DeadLettered-outboxBefore.Counts.DeadLettered < 2 ||
		outboxAfter.Last24h.Sent-outboxBefore.Last24h.Sent < 1 ||
		outboxAfter.Last24h.Failed-outboxBefore.Last24h.Failed < 1 ||
		outboxAfter.Last24h.DeadLettered-outboxBefore.Last24h.DeadLettered < 1 ||
		outboxAfter.Last24h.Cancelled-outboxBefore.Last24h.Cancelled < 1 ||
		outboxAfter.ExpiredLeases-outboxBefore.ExpiredLeases < 1 {
		t.Fatalf("outbox delta mismatch: before=%+v after=%+v", outboxBefore, outboxAfter)
	}
	if outboxAfter.OldestPendingAgeSeconds == nil || *outboxAfter.OldestPendingAgeSeconds < 1200 {
		t.Fatalf("oldest pending age = %v, want >= 1200", outboxAfter.OldestPendingAgeSeconds)
	}
	if outboxAfter.OldestDeadLetterAgeSeconds == nil || *outboxAfter.OldestDeadLetterAgeSeconds < 47*60*60 {
		t.Fatalf("oldest dead-letter age = %v, want >= 47h", outboxAfter.OldestDeadLetterAgeSeconds)
	}
	if outboxAfter.Status != "degraded" || outboxAfter.ErrorCode != nil {
		t.Fatalf("outbox status = %+v, want degraded", outboxAfter)
	}

	runsBefore, runsAfter := before.Components.AgentRuns, after.Components.AgentRuns
	if runsAfter.Queued-runsBefore.Queued < 1 ||
		runsAfter.Running-runsBefore.Running < 1 ||
		runsAfter.Last24h.Completed-runsBefore.Last24h.Completed < 1 ||
		runsAfter.Last24h.Failed-runsBefore.Last24h.Failed < 1 ||
		runsAfter.Last24h.Cancelled-runsBefore.Last24h.Cancelled < 1 ||
		runsAfter.Last24h.TimedOut-runsBefore.Last24h.TimedOut < 1 {
		t.Fatalf("agent runs delta mismatch: before=%+v after=%+v", runsBefore, runsAfter)
	}
	if runsAfter.OldestActiveAgeSeconds == nil || *runsAfter.OldestActiveAgeSeconds < 600 {
		t.Fatalf("oldest active run age = %v, want >= 600", runsAfter.OldestActiveAgeSeconds)
	}
	if runsAfter.Status != "degraded" || runsAfter.ErrorCode != nil {
		t.Fatalf("agent runs status = %+v, want degraded", runsAfter)
	}

	knowledgeBefore, knowledgeAfter := before.Components.KnowledgeAttention, after.Components.KnowledgeAttention
	if knowledgeAfter.AttentionCount-knowledgeBefore.AttentionCount < 3 {
		t.Fatalf("knowledge attention delta = %d, want at least 3 (before=%d after=%d)",
			knowledgeAfter.AttentionCount-knowledgeBefore.AttentionCount, knowledgeBefore.AttentionCount, knowledgeAfter.AttentionCount)
	}
	if knowledgeAfter.OldestAttentionAgeSeconds == nil || *knowledgeAfter.OldestAttentionAgeSeconds < 650 {
		t.Fatalf("oldest attention age = %v, want >= 650", knowledgeAfter.OldestAttentionAgeSeconds)
	}
	if knowledgeAfter.Status != "degraded" || knowledgeAfter.ErrorCode != nil {
		t.Fatalf("knowledge attention status = %+v, want degraded", knowledgeAfter)
	}

	providerComp := after.Components.Provider
	if providerComp.ErrorCode != nil {
		t.Fatalf("provider error = %v", *providerComp.ErrorCode)
	}
	if providerComp.AgentRuntime.Status != "degraded" {
		t.Fatalf("agent runtime status = %+v, want degraded", providerComp.AgentRuntime)
	}
	if providerComp.Chat.LastErrorCode == nil || *providerComp.Chat.LastErrorCode != "TEST_MONITOR_FAIL" {
		t.Fatalf("chat last error = %v, want TEST_MONITOR_FAIL", providerComp.Chat.LastErrorCode)
	}
	if before.Components.Provider.Chat.Provider == nil {
		if providerComp.Chat.Provider == nil || *providerComp.Chat.Provider != provider ||
			providerComp.Chat.Model == nil || *providerComp.Chat.Model != model {
			t.Fatalf("chat selection = %v/%v, want %s/%s", pointerValue(providerComp.Chat.Provider), pointerValue(providerComp.Chat.Model), provider, model)
		}
	} else if providerComp.Chat.Provider == nil || providerComp.Chat.Model == nil {
		t.Fatalf("chat provider/model must be reported: %+v", providerComp.Chat)
	}
	if providerComp.Status != "degraded" {
		t.Fatalf("provider status = %+v, want degraded", providerComp)
	}

	channelComp := after.Components.Channel
	if channelComp.ErrorCode != nil {
		t.Fatalf("channel error = %v", *channelComp.ErrorCode)
	}
	found := false
	for _, item := range channelComp.Items {
		if item.Key == channelKey {
			found = item.Type == "web" && item.Provider == "test" && item.Status == "active" && !item.UpdatedAt.IsZero()
		}
	}
	if !found {
		t.Fatalf("seeded channel %q missing or malformed in %+v", channelKey, channelComp.Items)
	}

	if after.Status != "degraded" {
		t.Fatalf("snapshot status = %q, want degraded; components=%+v", after.Status, after.Components)
	}
	if after.DurationMS < 0 || after.GeneratedAt.IsZero() {
		t.Fatalf("snapshot metadata = generated_at=%v duration_ms=%d", after.GeneratedAt, after.DurationMS)
	}

	// Resolve only the recent dead-letter rows. The 48-hour-old unresolved rows
	// remain in the current count and keep both queues degraded even though the
	// 24-hour flow counters drop back to zero.
	mustExec(t, db, `UPDATE whatsapp_inbound_jobs SET status = 'queued'
		WHERE status = 'dead_lettered' AND updated_at >= now() - interval '24 hours'`)
	mustExec(t, db, `UPDATE message_outbox SET status = 'pending'
		WHERE status = 'dead_lettered' AND updated_at >= now() - interval '24 hours'`)
	aged, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatalf("aged snapshot: %v", err)
	}
	agedInbound := aged.Components.Queues.Inbound
	if agedInbound.Counts.DeadLettered != 1 || agedInbound.Last24h.DeadLettered != 0 ||
		agedInbound.OldestDeadLetterAgeSeconds == nil || *agedInbound.OldestDeadLetterAgeSeconds < 47*60*60 ||
		agedInbound.Status != "degraded" {
		t.Fatalf("aged inbound dead-letter semantics = %+v", agedInbound)
	}
	agedOutbox := aged.Components.Queues.Outbox
	if agedOutbox.Counts.DeadLettered != 1 || agedOutbox.Last24h.DeadLettered != 0 ||
		agedOutbox.OldestDeadLetterAgeSeconds == nil || *agedOutbox.OldestDeadLetterAgeSeconds < 47*60*60 ||
		agedOutbox.Status != "degraded" {
		t.Fatalf("aged outbox dead-letter semantics = %+v", agedOutbox)
	}
}

func TestMonitoringWAHAObservedFromChannelStatus(t *testing.T) {
	db := monitoringIntegrationDB(t)
	restoreWhatsAppChannel(t, db)
	service := NewService(db, pingFunc(func(context.Context) error { return nil }), Config{WAHAConfigured: true})

	connected, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot active channel: %v", err)
	}
	if connected.Components.WAHA.Status != "ok" || connected.Components.WAHA.SessionStatus != "connected" ||
		connected.Components.WAHA.ObservedAt == nil || connected.Components.WAHA.ErrorCode != nil {
		t.Fatalf("active channel WAHA = %+v", connected.Components.WAHA)
	}

	mustExec(t, db, `UPDATE channels SET status = 'disconnected'
		WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'`)
	disconnected, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot disconnected channel: %v", err)
	}
	if disconnected.Components.WAHA.Status != "degraded" ||
		disconnected.Components.WAHA.SessionStatus != "disconnected" ||
		disconnected.Components.WAHA.ErrorCode != nil {
		t.Fatalf("disconnected channel WAHA = %+v", disconnected.Components.WAHA)
	}
	if disconnected.Components.Channel.Status != "degraded" {
		t.Fatalf("channel component = %+v, want degraded", disconnected.Components.Channel)
	}
}

func pointerValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func TestMonitoringSnapshotPartialWhenNonDatabaseProbeFails(t *testing.T) {
	db := monitoringIntegrationDB(t)
	service := NewService(db, pingFunc(func(context.Context) error { return errors.New("redis down") }), Config{})
	snapshot, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snapshot.Status != "partial" {
		t.Fatalf("status = %q, want partial", snapshot.Status)
	}
	if snapshot.Components.Redis.Status != "unavailable" || snapshot.Components.Redis.ErrorCode == nil ||
		*snapshot.Components.Redis.ErrorCode != "REDIS_UNAVAILABLE" {
		t.Fatalf("redis component = %+v", snapshot.Components.Redis)
	}
	if snapshot.Components.Postgres.Status != "ok" {
		t.Fatalf("postgres component = %+v, want ok", snapshot.Components.Postgres)
	}
}

func TestMonitoringSnapshotUnavailableWhenPostgresClosed(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client, err := database.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	service := NewService(client.DB, pingFunc(func(context.Context) error { return nil }), Config{})
	if _, err := service.Snapshot(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("snapshot with closed database = %v, want ErrUnavailable", err)
	}
}

func TestMonitoringRedisPingIntegration(t *testing.T) {
	redisURL := os.Getenv("TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("TEST_REDIS_URL is not set")
	}
	client, err := platformredis.Open(context.Background(), redisURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	service := NewService(nil, client, Config{})
	got := service.probeRedis(context.Background())
	if got.Status != "ok" || got.ErrorCode != nil {
		t.Fatalf("redis probe = %+v, want ok", got)
	}
}
