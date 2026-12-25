package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type adminConvFixture struct {
	db          *gorm.DB
	orgID       uuid.UUID
	unitA       uuid.UUID
	unitB       uuid.UUID
	foreignUnit uuid.UUID
	super       uuid.UUID
	unitAdmin   uuid.UUID
	staffA      uuid.UUID
	staffB      uuid.UUID
	owner       uuid.UUID
	webChannel  uuid.UUID
	waChannel   uuid.UUID
	webContact  uuid.UUID
	waContact   uuid.UUID
	aiWeb       uuid.UUID
	humanWeb    uuid.UUID
	humanWA     uuid.UUID
	aiWAUnitB   uuid.UUID
	unresolved  uuid.UUID
	service     *Service
	store       *PostgresStore
	audit       *audit.Service
	access      *access.Service
}

func newAdminConvFixture(t *testing.T) *adminConvFixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	f := &adminConvFixture{db: db}
	f.orgID = uuid.New()
	if err := db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Conv Admin Integration Org')`, f.orgID, "convadmin-"+f.orgID.String()).Error; err != nil {
		t.Fatal(err)
	}
	f.unitA, f.unitB = uuid.New(), uuid.New()
	for _, unit := range []uuid.UUID{f.unitA, f.unitB} {
		if err := db.Exec(`INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Conv Unit', ?, ?)`,
			unit, unit.String()[:8], unit.String(), f.orgID).Error; err != nil {
			t.Fatal(err)
		}
	}
	otherOrg := uuid.New()
	if err := db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Foreign Conv Org')`, otherOrg, "foreign-"+otherOrg.String()).Error; err != nil {
		t.Fatal(err)
	}
	f.foreignUnit = uuid.New()
	if err := db.Exec(`INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Foreign Unit', ?, ?)`,
		f.foreignUnit, f.foreignUnit.String()[:8], f.foreignUnit.String(), otherOrg).Error; err != nil {
		t.Fatal(err)
	}
	mkUser := func(label string) uuid.UUID {
		id := uuid.New()
		if err := db.Exec(`INSERT INTO users (id, email, display_name, organization_id, status) VALUES (?, ?, ?, ?, 'active')`,
			id, label+"-"+id.String()+"@example.test", "Conv "+label, f.orgID).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.super = mkUser("super")
	f.unitAdmin = mkUser("unitadmin")
	f.staffA = mkUser("staffa")
	f.staffB = mkUser("staffb")
	f.owner = mkUser("owner")
	assign := func(userID uuid.UUID, roleKey, scope string, units ...uuid.UUID) {
		assignmentID := uuid.New()
		if err := db.Exec(`INSERT INTO user_role_assignments (id, user_id, role_id, scope_type, status, organization_id)
			SELECT ?, ?, id, ?, 'active', ? FROM roles WHERE key = ?`, assignmentID, userID, scope, f.orgID, roleKey).Error; err != nil {
			t.Fatal(err)
		}
		for _, unit := range units {
			if err := db.Exec(`INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id) VALUES (?, ?)`, assignmentID, unit).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	assign(f.super, "super_admin", "system")
	assign(f.unitAdmin, "administrator", "unit", f.unitA)
	assign(f.staffA, "authorized_staff", "selected_units", f.unitA)
	assign(f.staffB, "authorized_staff", "selected_units", f.unitA)

	f.webChannel = uuid.New()
	f.waChannel = uuid.New()
	if err := db.Exec(`INSERT INTO channels (id, key, type, provider, status) VALUES (?, ?, 'web', 'alulum', 'active')`,
		f.webChannel, "admin-web-"+f.webChannel.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO channels (id, key, type, provider, status) VALUES (?, ?, 'whatsapp', 'waha', 'active')`,
		f.waChannel, "admin-wa-"+f.waChannel.String()).Error; err != nil {
		t.Fatal(err)
	}
	f.webContact, f.waContact = uuid.New(), uuid.New()
	if err := db.Exec(`INSERT INTO contacts (id, channel_id, provider_address, display_name) VALUES (?, ?, ?, 'Web Owner')`,
		f.webContact, f.webChannel, "web-"+f.webContact.String()+"@example.test").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO contacts (id, channel_id, provider_address, display_name) VALUES (?, ?, ?, 'WA Contact')`,
		f.waContact, f.waChannel, "62812"+f.waContact.String()[0:8]).Error; err != nil {
		t.Fatal(err)
	}
	mkConversation := func(channelID, contactID uuid.UUID, unit *uuid.UUID, owner *uuid.UUID, mode string, assignee *uuid.UUID, title string) uuid.UUID {
		id := uuid.New()
		if err := db.Exec(`INSERT INTO conversations (id, channel_id, contact_id, status, education_unit_id, owner_user_id, title, handling_mode, assigned_user_id)
			VALUES (?, ?, ?, 'active', ?, ?, ?, ?, ?)`,
			id, channelID, contactID, unit, owner, title, mode, assignee).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.aiWeb = mkConversation(f.webChannel, f.webContact, &f.unitA, &f.owner, "ai", nil, "AI Web")
	f.humanWeb = mkConversation(f.webChannel, f.webContact, &f.unitA, &f.owner, "human", &f.staffA, "Human Web")
	f.humanWA = mkConversation(f.waChannel, f.waContact, &f.unitA, &f.owner, "human", &f.staffA, "Human WA")
	f.aiWAUnitB = mkConversation(f.waChannel, f.waContact, &f.unitB, &f.owner, "ai", nil, "AI WA B")
	f.unresolved = mkConversation(f.waChannel, f.waContact, nil, nil, "ai", nil, "Unresolved WA")

	if err := db.Exec(`INSERT INTO messages (conversation_id, channel_id, direction, sender_type, content_type, content, status)
		VALUES (?, ?, 'inbound', 'contact', 'text', 'owner question', 'received')`, f.humanWeb, f.webChannel).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO messages (conversation_id, channel_id, direction, sender_type, sender_user_id, content_type, content, status)
		VALUES (?, ?, 'outbound', 'admin', ?, 'text', 'staff seeded reply', 'sent')`, f.humanWeb, f.webChannel, f.staffA).Error; err != nil {
		t.Fatal(err)
	}

	f.store = NewPostgresStore(db)
	f.service = NewService(f.store, nil, time.Second)
	f.audit = audit.NewService(db)
	f.service.SetAuditRecorder(f.audit)
	f.access = access.NewService(access.NewPostgresRepository(db))
	t.Cleanup(func() {
		for _, channelID := range []uuid.UUID{f.webChannel, f.waChannel} {
			_ = f.db.Exec(`DELETE FROM conversations WHERE channel_id = ?`, channelID).Error
			_ = f.db.Exec(`DELETE FROM contacts WHERE channel_id = ?`, channelID).Error
			_ = f.db.Exec(`DELETE FROM channels WHERE id = ?`, channelID).Error
		}
	})
	return f
}

func (f *adminConvFixture) principal(t *testing.T, userID uuid.UUID) access.Principal {
	t.Helper()
	principal, err := f.access.Principal(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return principal
}

func (f *adminConvFixture) auditActions(t *testing.T, conversationID uuid.UUID) []audit.ReadEvent {
	t.Helper()
	events, _, err := f.audit.Query(t.Context(), audit.ReadQuery{
		OrganizationID: f.orgID, AllUnits: true, IncludeSystemUnits: true,
		ResourceType: "conversation", ResourceID: conversationID.String(), Limit: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestAdminConversationsPostgresVisibilityAndMessages(t *testing.T) {
	f := newAdminConvFixture(t)
	ctx := t.Context()
	super := f.principal(t, f.super)
	unitAdmin := f.principal(t, f.unitAdmin)

	items, total, err := f.service.ListAdmin(ctx, super, AdminListParams{}, 100, 0)
	if err != nil || int(total) != len(items) || total < 5 {
		t.Fatalf("super list total=%d len=%d err=%v", total, len(items), err)
	}
	byID := map[uuid.UUID]AdminConversationSummary{}
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, id := range []uuid.UUID{f.aiWeb, f.humanWeb, f.humanWA, f.aiWAUnitB, f.unresolved} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("super list missing fixture conversation %s", id)
		}
	}
	unitItemsA, unitTotalA, err := f.service.ListAdmin(ctx, super, AdminListParams{Unit: &f.unitA}, 50, 0)
	if err != nil || unitTotalA != 3 || len(unitItemsA) != 3 {
		t.Fatalf("super unitA list total=%d len=%d err=%v", unitTotalA, len(unitItemsA), err)
	}
	if got := byID[f.unresolved]; got.UnitState != "unresolved" || got.EducationUnitID != nil || got.HandlingMode != "ai" {
		t.Fatalf("unresolved summary mismatch: %+v", got)
	}
	if got := byID[f.humanWeb]; got.Assignee == nil || got.Assignee.ID != f.staffA || got.UnitState != "resolved" || got.Contact == nil || strings.Contains(got.Contact.AddressMasked, "web-") {
		t.Fatalf("human web summary mismatch: %+v", got)
	}
	if got := byID[f.aiWeb]; got.ActiveRun != nil {
		t.Fatalf("unexpected active run: %+v", got.ActiveRun)
	}

	unitItems, unitTotal, err := f.service.ListAdmin(ctx, unitAdmin, AdminListParams{}, 50, 0)
	if err != nil || unitTotal != 3 || len(unitItems) != 3 {
		t.Fatalf("unit admin list total=%d len=%d err=%v", unitTotal, len(unitItems), err)
	}
	for _, item := range unitItems {
		if item.EducationUnitID == nil || *item.EducationUnitID != f.unitA {
			t.Fatalf("unit admin saw out-of-scope row: %+v", item)
		}
	}
	if _, _, err := f.service.ListAdmin(ctx, unitAdmin, AdminListParams{Unit: &f.unitB}, 50, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("out-of-scope unit filter err=%v", err)
	}
	if items, total, err := f.service.ListAdmin(ctx, super, AdminListParams{Mode: "human", Unit: &f.unitA}, 50, 0); err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("mode filter total=%d len=%d err=%v", total, len(items), err)
	}
	if items, total, err := f.service.ListAdmin(ctx, super, AdminListParams{Unassigned: true, Mode: "human", Unit: &f.unitA}, 50, 0); err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("unassigned filter total=%d len=%d err=%v", total, len(items), err)
	}
	if items, total, err := f.service.ListAdmin(ctx, super, AdminListParams{AssigneeID: &f.staffA}, 50, 0); err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("assignee filter total=%d len=%d err=%v", total, len(items), err)
	}
	if items, total, err := f.service.ListAdmin(ctx, super, AdminListParams{Unit: &f.unitB}, 50, 0); err != nil || total != 1 || len(items) != 1 || items[0].ID != f.aiWAUnitB {
		t.Fatalf("super unit filter total=%d len=%d err=%v", total, len(items), err)
	}

	detail, err := f.service.GetAdmin(ctx, unitAdmin, f.aiWeb)
	if err != nil || detail.Owner == nil || detail.Owner.ID != f.owner || detail.Contact == nil || !strings.HasSuffix(detail.Contact.AddressMasked, "@example.test") {
		t.Fatalf("detail mismatch: %+v err=%v", detail, err)
	}
	if _, err := f.service.GetAdmin(ctx, unitAdmin, f.aiWAUnitB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope detail err=%v", err)
	}
	if _, err := f.service.GetAdmin(ctx, unitAdmin, f.unresolved); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unit-scoped unresolved detail err=%v", err)
	}
	if _, err := f.service.GetAdmin(ctx, super, f.unresolved); err != nil {
		t.Fatalf("super unresolved detail err=%v", err)
	}
	if _, _, err := f.service.AdminMessages(ctx, unitAdmin, f.aiWAUnitB, 50, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope messages err=%v", err)
	}
	messages, total, err := f.service.AdminMessages(ctx, unitAdmin, f.humanWeb, 50, 0)
	if err != nil || total != 2 || len(messages) != 2 {
		t.Fatalf("messages total=%d len=%d err=%v", total, len(messages), err)
	}
	adminMessage := messages[1]
	if adminMessage.SenderType != "admin" || adminMessage.SenderUser == nil || adminMessage.SenderUser.ID != f.staffA || adminMessage.Delivery != nil || string(adminMessage.Metadata) != "{}" {
		t.Fatalf("admin message mismatch: %+v", adminMessage)
	}
}

func TestAdminConversationsPostgresTransitionsReplayAndFencing(t *testing.T) {
	f := newAdminConvFixture(t)
	ctx := t.Context()
	super := f.principal(t, f.super)
	staffA := f.principal(t, f.staffA)
	staffB := f.principal(t, f.staffB)
	unitAdmin := f.principal(t, f.unitAdmin)

	// Seed an active running run and pending agent outbox on AI Web.
	running := uuid.New()
	queued := uuid.New()
	agentMessage := uuid.New()
	processingAgentMessage := uuid.New()
	if err := f.db.Exec(`INSERT INTO agent_runs (id, conversation_id, request_id, trace_id, status)
		VALUES (?, ?, ?, 'trace-run', 'running')`,
		running, f.aiWeb, running.String()).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, content, status string
	}{
		{agentMessage.String(), "pending ai reply", "pending"},
		{processingAgentMessage.String(), "processing ai reply", "processing"},
	} {
		if err := f.db.Exec(`INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content_type, content, status)
			VALUES (?, ?, ?, 'outbound', 'agent', 'text', ?, 'queued')`, row.id, f.aiWeb, f.webChannel, row.content).Error; err != nil {
			t.Fatal(err)
		}
		if row.status == "pending" {
			if err := f.db.Exec(`INSERT INTO message_outbox (message_id, idempotency_key, payload, status)
				VALUES (?, ?, ?::jsonb, 'pending')`, row.id, "ai-reply-"+row.id, `{"text":"pending ai reply"}`).Error; err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := f.db.Exec(`INSERT INTO message_outbox (message_id, idempotency_key, payload, status, lease_owner, lease_expires_at, fencing_generation)
			VALUES (?, ?, ?::jsonb, 'processing', 'worker-reserved', now() + interval '1 minute', 1)`,
			row.id, "ai-reply-"+row.id, `{"text":"processing ai reply"}`).Error; err != nil {
			t.Fatal(err)
		}
	}

	takeover, err := f.service.Takeover(ctx, staffA, f.aiWeb, 1, nil, "tk-1")
	if err != nil || !takeover.Changed || takeover.HandlingMode != "human" || takeover.HandlingRevision != 2 || takeover.AssignedUserID == nil || *takeover.AssignedUserID != f.staffA || takeover.FencedRunID == nil || *takeover.FencedRunID != running || takeover.Assignee == nil {
		t.Fatalf("takeover=%+v err=%v", takeover, err)
	}
	var runState struct {
		Status      string
		FailureCode *string
	}
	if err := f.db.Raw(`SELECT status, failure_code FROM agent_runs WHERE id = ?`, running).Scan(&runState).Error; err != nil {
		t.Fatal(err)
	}
	if runState.Status != "running" {
		t.Fatalf("running run should await completion fence: %+v", runState)
	}
	for _, messageID := range []uuid.UUID{agentMessage, processingAgentMessage} {
		var outboxStatus string
		if err := f.db.Raw(`SELECT o.status FROM message_outbox o JOIN messages m ON m.id = o.message_id WHERE m.id = ?`, messageID).Scan(&outboxStatus).Error; err != nil || outboxStatus != "cancelled" {
			t.Fatalf("message %s outbox status=%q err=%v", messageID, outboxStatus, err)
		}
		var messageStatus string
		if err := f.db.Raw(`SELECT status FROM messages WHERE id = ?`, messageID).Scan(&messageStatus).Error; err != nil || messageStatus != "failed" {
			t.Fatalf("cancelled outbox message %s status=%q err=%v", messageID, messageStatus, err)
		}
	}
	events := f.auditActions(t, f.aiWeb)
	if len(events) != 1 || events[0].Action != "conversation.taken_over" || events[0].EducationUnitID == nil || *events[0].EducationUnitID != f.unitA {
		t.Fatalf("takeover audit mismatch: %+v", events)
	}
	if _, ok := events[0].Metadata["fenced_run_id"]; !ok {
		t.Fatalf("takeover audit missing fenced_run_id: %+v", events[0].Metadata)
	}

	replay, err := f.service.Takeover(ctx, staffA, f.aiWeb, 1, nil, "tk-1")
	if err != nil || !replay.Replayed || replay.HandlingRevision != 2 || replay.Changed != true {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	if _, err := f.service.Takeover(ctx, staffA, f.aiWeb, 2, nil, "tk-1"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("reused key err=%v", err)
	}
	var conflict *HandlingConflictError
	if _, err := f.service.Takeover(ctx, staffA, f.aiWeb, 1, nil, "tk-stale"); !errors.As(err, &conflict) || conflict.Expected != 1 || conflict.Current != 2 || conflict.Mode != "human" || conflict.Assignee == nil || *conflict.Assignee != f.staffA {
		t.Fatalf("stale conflict err=%v", err)
	}
	if _, err := f.service.Takeover(ctx, staffB, f.aiWeb, 2, nil, "tk-other"); !errors.Is(err, ErrConversationAlreadyAssigned) {
		t.Fatalf("already assigned err=%v", err)
	}
	noop, err := f.service.Takeover(ctx, staffA, f.aiWeb, 2, nil, "tk-noop")
	if err != nil || noop.Changed || noop.HandlingRevision != 2 {
		t.Fatalf("noop takeover=%+v err=%v", noop, err)
	}
	if len(f.auditActions(t, f.aiWeb)) != 1 {
		t.Fatalf("noop takeover should not audit")
	}

	// Fenced AI completion must not write an assistant message or outbox.
	if err := f.db.Exec(`UPDATE agent_runs SET lease_owner = 'owner-a', fencing_generation = 2, lease_expires_at = now() + interval '1 minute' WHERE id = ?`, running).Error; err != nil {
		t.Fatal(err)
	}
	// CompleteExecution requires a trigger message; seed one and link it.
	inputMessageID := uuid.New()
	if err := f.db.Exec(`INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content_type, content, status)
		VALUES (?, ?, ?, 'inbound', 'contact', 'text', 'fenced question', 'completed')`, inputMessageID, f.aiWeb, f.webChannel).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Exec(`UPDATE agent_runs SET trigger_message_id = ? WHERE id = ?`, inputMessageID, running).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CompleteExecution(ctx, CompleteExecutionParams{
		RunID: running, InputMessageID: inputMessageID, ConversationID: f.aiWeb,
		Content: "late ai reply", Metadata: []byte(`{}`), FencingGeneration: 2, OwnerID: "owner-a",
	}); !errors.Is(err, ErrHandlingFenced) {
		t.Fatalf("fenced completion err=%v", err)
	}
	var fenced struct {
		Status      string
		FailureCode *string
	}
	if err := f.db.Raw(`SELECT status, failure_code FROM agent_runs WHERE id = ?`, running).Scan(&fenced).Error; err != nil || fenced.Status != "cancelled" || fenced.FailureCode == nil || *fenced.FailureCode != "HANDLING_TAKEOVER" {
		t.Fatalf("fenced run state=%+v err=%v", fenced, err)
	}
	var assistantCount int64
	if err := f.db.Raw(`SELECT count(*) FROM messages WHERE conversation_id = ? AND sender_type = 'agent' AND content = 'late ai reply'`, f.aiWeb).Scan(&assistantCount).Error; err != nil || assistantCount != 0 {
		t.Fatalf("late assistant message count=%d err=%v", assistantCount, err)
	}
	var fencedInputStatus string
	if err := f.db.Raw(`SELECT status FROM messages WHERE id = ?`, inputMessageID).Scan(&fencedInputStatus).Error; err != nil || fencedInputStatus != "failed" {
		t.Fatalf("fenced input message status=%q err=%v", fencedInputStatus, err)
	}

	// Owner human-mode send persists inbound only, creates no AI run/outbox.
	ownerPrincipal := access.Principal{UserID: f.owner, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{f.unitA}},
		Permissions: []string{PermissionReply},
	}}}
	runsBefore := int64(1)
	human, err := f.service.Submit(ctx, ownerPrincipal, SubmitMessageParams{
		ConversationID: f.aiWeb, Content: "human inbound", IdempotencyKey: "human-key-1", TraceID: "trace-human",
	})
	if err != nil || human.Human == nil || human.Human.Existing || human.Pending != nil {
		t.Fatalf("human submit=%+v err=%v", human, err)
	}
	var runsAfter, inboxCount int64
	if err := f.db.Raw(`SELECT count(*) FROM agent_runs WHERE conversation_id = ?`, f.aiWeb).Scan(&runsAfter).Error; err != nil || runsAfter < runsBefore {
		t.Fatalf("human submit created runs: before=%d after=%d err=%v", runsBefore, runsAfter, err)
	}
	if err := f.db.Raw(`SELECT count(*) FROM messages WHERE id = ? AND status = 'received'`, human.Human.MessageID).Scan(&inboxCount).Error; err != nil || inboxCount != 1 {
		t.Fatalf("human inbound not persisted: %d err=%v", inboxCount, err)
	}
	humanReplay, err := f.service.Submit(ctx, ownerPrincipal, SubmitMessageParams{
		ConversationID: f.aiWeb, Content: "human inbound", IdempotencyKey: "human-key-1", TraceID: "trace-human",
	})
	if err != nil || humanReplay.Human == nil || !humanReplay.Human.Existing || humanReplay.Human.MessageID != human.Human.MessageID {
		t.Fatalf("human replay=%+v err=%v", humanReplay, err)
	}
	retryRun := running
	if _, err := f.service.Submit(ctx, ownerPrincipal, SubmitMessageParams{
		ConversationID: f.aiWeb, Content: "retry during human", IdempotencyKey: "human-key-retry", TraceID: "trace-human", RetryOfRunID: &retryRun,
	}); !errors.Is(err, ErrHandlingModeConflict) {
		t.Fatalf("human retry conflict err=%v", err)
	}
	var retryPersisted int64
	if err := f.db.Raw(`SELECT count(*) FROM messages WHERE conversation_id = ? AND content = 'retry during human'`, f.aiWeb).Scan(&retryPersisted).Error; err != nil || retryPersisted != 1 {
		t.Fatalf("retry conflict lost inbound: %d err=%v", retryPersisted, err)
	}

	// Reassign, replay, conflict paths.
	reassigned, err := f.service.Reassign(ctx, staffA, f.aiWeb, 2, f.staffB, "re-1")
	if err != nil || !reassigned.Changed || reassigned.HandlingRevision != 3 || reassigned.AssignedUserID == nil || *reassigned.AssignedUserID != f.staffB || reassigned.FencedRunID != nil {
		t.Fatalf("reassign=%+v err=%v", reassigned, err)
	}
	replayReassign, err := f.service.Reassign(ctx, staffA, f.aiWeb, 2, f.staffB, "re-1")
	if err != nil || !replayReassign.Replayed || replayReassign.HandlingRevision != 3 {
		t.Fatalf("reassign replay=%+v err=%v", replayReassign, err)
	}
	if _, err := f.service.Reassign(ctx, super, f.aiWAUnitB, 1, f.staffB, "re-ai"); !errors.Is(err, ErrHandlingModeConflict) {
		t.Fatalf("reassign AI err=%v", err)
	}
	if _, err := f.service.Reassign(ctx, staffA, f.aiWeb, 3, f.owner, "re-ineligible"); !errors.Is(err, ErrAssigneeNotEligible) {
		t.Fatalf("ineligible assignee err=%v", err)
	}

	// Return to AI and no-op.
	returned, err := f.service.ReturnToAI(ctx, staffB, f.aiWeb, 3, "ret-1")
	if err != nil || !returned.Changed || returned.HandlingMode != "ai" || returned.AssignedUserID != nil || returned.Assignee != nil || returned.HandlingRevision != 4 {
		t.Fatalf("return=%+v err=%v", returned, err)
	}
	replayReturn, err := f.service.ReturnToAI(ctx, staffB, f.aiWeb, 3, "ret-1")
	if err != nil || !replayReturn.Replayed || replayReturn.HandlingRevision != 4 {
		t.Fatalf("return replay=%+v err=%v", replayReturn, err)
	}
	noopReturn, err := f.service.ReturnToAI(ctx, staffB, f.aiWeb, 4, "ret-noop")
	if err != nil || noopReturn.Changed || noopReturn.HandlingMode != "ai" || noopReturn.HandlingRevision != 4 {
		t.Fatalf("noop return=%+v err=%v", noopReturn, err)
	}

	// Unit scope: unit admin cannot operate unit B or unresolved rows.
	if _, err := f.service.Takeover(ctx, unitAdmin, f.aiWAUnitB, 1, nil, "tk-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope takeover err=%v", err)
	}
	if _, err := f.service.AssignUnit(ctx, staffA, f.unresolved, 1, f.unitA, "unit-denied"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unit staff assign err=%v", err)
	}
	if _, err := f.service.AssignUnit(ctx, super, f.unresolved, 1, f.foreignUnit, "unit-foreign"); !errors.Is(err, ErrEducationUnitUnavailable) {
		t.Fatalf("foreign unit err=%v", err)
	}
	assigned, err := f.service.AssignUnit(ctx, super, f.unresolved, 1, f.unitA, "unit-1")
	if err != nil || assigned.UnitState != "resolved" || assigned.EducationUnitID != f.unitA || assigned.HandlingRevision != 1 {
		t.Fatalf("assign unit=%+v err=%v", assigned, err)
	}
	replayAssign, err := f.service.AssignUnit(ctx, super, f.unresolved, 1, f.unitA, "unit-1")
	if err != nil || !replayAssign.Replayed || replayAssign.EducationUnitID != f.unitA {
		t.Fatalf("assign unit replay=%+v err=%v", replayAssign, err)
	}
	if _, err := f.service.AssignUnit(ctx, super, f.unresolved, 1, f.unitB, "unit-2"); !errors.Is(err, ErrConversationUnitAssigned) {
		t.Fatalf("already assigned unit err=%v", err)
	}
	unitEvents := f.auditActions(t, f.unresolved)
	if len(unitEvents) != 1 || unitEvents[0].Action != "conversation.unit_assigned" || unitEvents[0].EducationUnitID == nil || *unitEvents[0].EducationUnitID != f.unitA {
		t.Fatalf("unit audit mismatch: %+v", unitEvents)
	}
	// Now unit-admin can see and operate the resolved conversation.
	taken, err := f.service.Takeover(ctx, unitAdmin, f.unresolved, 1, nil, "tk-resolved")
	if err != nil || !taken.Changed || taken.HandlingRevision != 2 || taken.AssignedUserID == nil || *taken.AssignedUserID != f.unitAdmin {
		t.Fatalf("unit admin takeover after resolve=%+v err=%v", taken, err)
	}

	// Super-admin takeover of unit B AI cancels a queued run and fences it.
	queuedTrigger := uuid.New()
	if err := f.db.Exec(`INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content_type, content, status)
		VALUES (?, ?, ?, 'inbound', 'contact', 'text', 'queued question', 'queued')`,
		queuedTrigger, f.aiWAUnitB, f.waChannel).Error; err != nil {
		t.Fatal(err)
	}
	webhookEventID, inboundJobID := uuid.New(), uuid.New()
	if err := f.db.Exec(`INSERT INTO webhook_events (id, provider, provider_event_id, signature_valid, status)
		VALUES (?, 'waha', ?, true, 'processed')`,
		webhookEventID, "queued-hook-"+webhookEventID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Exec(`INSERT INTO whatsapp_inbound_jobs (id, webhook_event_id, message_id, conversation_id, status)
		VALUES (?, ?, ?, ?, 'queued')`,
		inboundJobID, webhookEventID, queuedTrigger, f.aiWAUnitB).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Exec(`INSERT INTO agent_runs (id, conversation_id, trigger_message_id, request_id, trace_id, status)
		VALUES (?, ?, ?, ?, 'trace-queued', 'queued')`,
		queued, f.aiWAUnitB, queuedTrigger, queued.String()).Error; err != nil {
		t.Fatal(err)
	}
	takeoverB, err := f.service.Takeover(ctx, super, f.aiWAUnitB, 1, nil, "tk-unit-b")
	if err != nil || !takeoverB.Changed || takeoverB.FencedRunID == nil || *takeoverB.FencedRunID != queued || takeoverB.AssignedUserID == nil || *takeoverB.AssignedUserID != f.super {
		t.Fatalf("unit B takeover=%+v err=%v", takeoverB, err)
	}
	var queuedState struct {
		Status      string
		FailureCode *string
	}
	if err := f.db.Raw(`SELECT status, failure_code FROM agent_runs WHERE id = ?`, queued).Scan(&queuedState).Error; err != nil {
		t.Fatal(err)
	}
	if queuedState.Status != "cancelled" || queuedState.FailureCode == nil || *queuedState.FailureCode != "HANDLING_TAKEOVER" {
		t.Fatalf("queued run not cancelled: %+v", queuedState)
	}
	var queuedTriggerState, inboundJobState struct {
		Status     string
		SkipReason *string
	}
	if err := f.db.Raw(`SELECT status FROM messages WHERE id = ?`, queuedTrigger).Scan(&queuedTriggerState).Error; err != nil || queuedTriggerState.Status != "failed" {
		t.Fatalf("takeover trigger message=%+v err=%v", queuedTriggerState, err)
	}
	if err := f.db.Raw(`SELECT status, skip_reason FROM whatsapp_inbound_jobs WHERE id = ?`, inboundJobID).Scan(&inboundJobState).Error; err != nil ||
		inboundJobState.Status != "skipped" || inboundJobState.SkipReason == nil || *inboundJobState.SkipReason != "HANDLING_TAKEOVER" {
		t.Fatalf("takeover inbound job=%+v err=%v", inboundJobState, err)
	}
}

func TestAdminConversationTakeoverRaceWithClaimRunning(t *testing.T) {
	for iteration := 0; iteration < 5; iteration++ {
		f := newAdminConvFixture(t)
		ctx := context.Background()
		staffA := f.principal(t, f.staffA)
		conversationID, runID := uuid.New(), uuid.New()
		if err := f.db.Exec(`
			INSERT INTO conversations (id, channel_id, contact_id, status, education_unit_id, owner_user_id, title, handling_mode, handling_revision)
			VALUES (?, ?, ?, 'active', ?, ?, 'race claim conversation', 'ai', 1)`,
			conversationID, f.webChannel, f.webContact, f.unitA, f.owner).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Exec(`
			INSERT INTO agent_runs (id, conversation_id, request_id, trace_id, status, handling_revision)
			VALUES (?, ?, ?, 'trace-race', 'queued', 1)`,
			runID, conversationID, runID.String()).Error; err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		takeoverErr := make(chan error, 1)
		claimErr := make(chan error, 1)
		var wait sync.WaitGroup
		wait.Add(2)
		go func() {
			defer wait.Done()
			<-start
			_, err := f.service.Takeover(ctx, staffA, conversationID, 1, nil, "race-claim-running")
			takeoverErr <- err
		}()
		go func() {
			defer wait.Done()
			<-start
			_, err := f.store.ClaimRunning(ctx, ClaimRunningParams{
				RunID: runID, OwnerID: "race-claim-owner",
				LeaseExpiresAt: time.Now().UTC().Add(time.Minute), Deadline: time.Now().UTC().Add(time.Minute),
			})
			claimErr <- err
		}()
		close(start)
		wait.Wait()
		if err := <-takeoverErr; err != nil {
			t.Fatalf("iteration %d takeover: %v", iteration, err)
		}
		err := <-claimErr
		if err != nil && !errors.Is(err, ErrHandlingFenced) && !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("iteration %d claim: %v", iteration, err)
		}
		var runStatus string
		if err := f.db.Raw(`SELECT status FROM agent_runs WHERE id = ?`, runID).Scan(&runStatus).Error; err != nil {
			t.Fatal(err)
		}
		if err == nil && runStatus != "running" {
			t.Fatalf("iteration %d claimed run status=%q", iteration, runStatus)
		}
		if err != nil && runStatus != "cancelled" {
			t.Fatalf("iteration %d fenced run status=%q", iteration, runStatus)
		}
	}
}

func TestAdminStaffReplyPostgresWebAndWhatsApp(t *testing.T) {
	f := newAdminConvFixture(t)
	ctx := t.Context()
	staffA := f.principal(t, f.staffA)
	staffB := f.principal(t, f.staffB)

	webReply, err := f.service.StaffReply(ctx, staffB, f.humanWeb, "  hello web  ", "sr-web")
	if err != nil || webReply.Content != "hello web" || webReply.Status != "sent" || webReply.Delivery != nil || webReply.SenderUser == nil || webReply.SenderUser.ID != f.staffB {
		t.Fatalf("web reply=%+v err=%v", webReply, err)
	}
	replay, err := f.service.StaffReply(ctx, staffB, f.humanWeb, "hello web", "sr-web")
	if err != nil || !replay.Replayed || replay.ID != webReply.ID || replay.CreatedAt.IsZero() {
		t.Fatalf("web replay=%+v err=%v", replay, err)
	}
	if _, err := f.service.StaffReply(ctx, staffB, f.humanWeb, "different", "sr-web"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("web key reused err=%v", err)
	}
	var webOutbox int64
	if err := f.db.Raw(`SELECT count(*) FROM message_outbox WHERE message_id = ?`, webReply.ID).Scan(&webOutbox).Error; err != nil || webOutbox != 0 {
		t.Fatalf("web reply outbox count=%d err=%v", webOutbox, err)
	}
	if _, err := f.service.StaffReply(ctx, staffA, f.aiWeb, "ai conflict", "sr-ai"); !errors.Is(err, ErrHandlingModeConflict) {
		t.Fatalf("ai reply err=%v", err)
	}
	if _, err := f.service.StaffReply(ctx, staffA, f.unresolved, "out of scope", "sr-scope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out of scope reply err=%v", err)
	}

	waReply, err := f.service.StaffReply(ctx, staffA, f.humanWA, "hello wa", "sr-wa")
	if err != nil || waReply.Status != "queued" || waReply.Delivery == nil || waReply.Delivery.Status != "queued" || waReply.Delivery.Attempts != 0 {
		t.Fatalf("wa reply=%+v err=%v", waReply, err)
	}
	var outbox struct {
		ID             uuid.UUID
		IdempotencyKey string
		Payload        []byte
		Status         string
	}
	if err := f.db.Raw(`SELECT id, idempotency_key, payload, status FROM message_outbox WHERE message_id = ?`, waReply.ID).Scan(&outbox).Error; err != nil {
		t.Fatal(err)
	}
	if outbox.IdempotencyKey != "admin-reply:"+f.staffA.String()+":"+f.humanWA.String()+":sr-wa" || outbox.Status != "pending" {
		t.Fatalf("wa outbox mismatch: %+v", outbox)
	}
	var payload map[string]string
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil || payload["text"] != "hello wa" || payload["recipient"] == "" {
		t.Fatalf("outbox payload=%s err=%v", string(outbox.Payload), err)
	}
	waReplay, err := f.service.StaffReply(ctx, staffA, f.humanWA, "hello wa", "sr-wa")
	if err != nil || !waReplay.Replayed || waReplay.ID != waReply.ID {
		t.Fatalf("wa replay=%+v err=%v", waReplay, err)
	}
	if err := f.db.Exec(`UPDATE message_outbox SET status = 'failed', attempts = 2, last_error = 'DELIVERY_AMBIGUOUS' WHERE id = ?`, outbox.ID).Error; err != nil {
		t.Fatal(err)
	}
	messages, total, err := f.service.AdminMessages(ctx, staffA, f.humanWA, 50, 0)
	if err != nil || total != 1 || len(messages) != 1 {
		t.Fatalf("wa messages total=%d len=%d err=%v", total, len(messages), err)
	}
	delivery := messages[0].Delivery
	if delivery == nil || delivery.Status != "failed" || delivery.Attempts != 2 || delivery.ErrorCode == nil || *delivery.ErrorCode != "DELIVERY_AMBIGUOUS" {
		t.Fatalf("delivery mapping mismatch: %+v", delivery)
	}

	events, _, err := f.audit.Query(ctx, audit.ReadQuery{
		OrganizationID: f.orgID, AllUnits: true, IncludeSystemUnits: true,
		Action: "conversation.staff_reply", ResourceType: "message", Limit: 50,
	})
	if err != nil || len(events) != 2 {
		t.Fatalf("staff reply audit len=%d err=%v", len(events), err)
	}
	for _, event := range events {
		if _, leaked := event.Metadata["content"]; leaked {
			t.Fatalf("audit leaked content: %+v", event.Metadata)
		}
		if event.Metadata["message_id"] == nil || event.Metadata["conversation_id"] == nil {
			t.Fatalf("audit missing ids: %+v", event.Metadata)
		}
	}
	// Outbox-derived errors outside the safe set must be omitted.
	if err := f.db.Exec(`UPDATE message_outbox SET last_error = 'provider exploded with token xyz' WHERE id = ?`, outbox.ID).Error; err != nil {
		t.Fatal(err)
	}
	messages, _, err = f.service.AdminMessages(ctx, staffA, f.humanWA, 50, 0)
	if err != nil || messages[0].Delivery == nil || messages[0].Delivery.ErrorCode != nil {
		t.Fatalf("raw error leaked: %+v err=%v", messages[0].Delivery, err)
	}
}

func TestAdminStaffReplyPostgresActorScopedIdempotency(t *testing.T) {
	f := newAdminConvFixture(t)
	ctx := t.Context()
	staffA := f.principal(t, f.staffA)
	staffB := f.principal(t, f.staffB)

	replyA, err := f.service.StaffReply(ctx, staffA, f.humanWA, "shared key reply", "sr-shared-actor")
	if err != nil || replyA.Replayed || replyA.Status != "queued" {
		t.Fatalf("staffA reply=%+v err=%v", replyA, err)
	}
	replyB, err := f.service.StaffReply(ctx, staffB, f.humanWA, "shared key reply", "sr-shared-actor")
	if err != nil || replyB.Replayed || replyB.ID == replyA.ID || replyB.SenderUser == nil || replyB.SenderUser.ID != f.staffB {
		t.Fatalf("staffB reply=%+v err=%v", replyB, err)
	}
	replayA, err := f.service.StaffReply(ctx, staffA, f.humanWA, "shared key reply", "sr-shared-actor")
	if err != nil || !replayA.Replayed || replayA.ID != replyA.ID {
		t.Fatalf("staffA replay=%+v err=%v", replayA, err)
	}
	var outboxKeys []string
	if err := f.db.Raw(`
		SELECT idempotency_key FROM message_outbox
		WHERE message_id IN (?, ?) ORDER BY idempotency_key`, replyA.ID, replyB.ID).Scan(&outboxKeys).Error; err != nil {
		t.Fatal(err)
	}
	keyA := "admin-reply:" + f.staffA.String() + ":" + f.humanWA.String() + ":sr-shared-actor"
	keyB := "admin-reply:" + f.staffB.String() + ":" + f.humanWA.String() + ":sr-shared-actor"
	if len(outboxKeys) != 2 || !((outboxKeys[0] == keyA && outboxKeys[1] == keyB) || (outboxKeys[0] == keyB && outboxKeys[1] == keyA)) {
		t.Fatalf("actor-scoped outbox keys=%v", outboxKeys)
	}
	var eventCount int64
	if err := f.db.Raw(`
		SELECT count(*) FROM conversation_events
		WHERE conversation_id = ? AND event_type = 'staff_reply' AND idempotency_key = ?`,
		f.humanWA, "sr-shared-actor").Scan(&eventCount).Error; err != nil || eventCount != 2 {
		t.Fatalf("actor-scoped staff_reply events=%d err=%v", eventCount, err)
	}
}

func TestAdminAssigneesPostgresEligibilityAndScopeMatrix(t *testing.T) {
	f := newAdminConvFixture(t)
	ctx := t.Context()

	insertUser := func(label, displayName, status string, deleted bool, orgID uuid.UUID) uuid.UUID {
		id := uuid.New()
		var deletedAt any
		if deleted {
			deletedAt = time.Now().UTC()
		}
		if err := f.db.Exec(`INSERT INTO users (id, email, display_name, organization_id, status, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, label+"-"+id.String()+"@example.test", displayName, orgID, status, deletedAt).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	assign := func(userID uuid.UUID, roleKey, scope string, orgID uuid.UUID, units ...uuid.UUID) {
		assignmentID := uuid.New()
		if err := f.db.Exec(`INSERT INTO user_role_assignments (id, user_id, role_id, scope_type, status, organization_id)
			SELECT ?, ?, id, ?, 'active', ? FROM roles WHERE key = ?`, assignmentID, userID, scope, orgID, roleKey).Error; err != nil {
			t.Fatal(err)
		}
		for _, unit := range units {
			if err := f.db.Exec(`INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id) VALUES (?, ?)`, assignmentID, unit).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	staffUnitB := insertUser("staffunitb", "B Unit Staff", "active", false, f.orgID)
	staffAll := insertUser("staffall", "All Units Staff", "active", false, f.orgID)
	staffInactive := insertUser("staffinactive", "Inactive Staff", "inactive", false, f.orgID)
	staffDeleted := insertUser("staffdeleted", "Deleted Staff", "active", true, f.orgID)
	staffNoAssign := insertUser("staffnoassign", "No Assignment Staff", "active", false, f.orgID)
	_ = staffNoAssign
	assign(staffUnitB, "authorized_staff", "unit", f.orgID, f.unitB)
	assign(staffAll, "authorized_staff", "all_units", f.orgID)
	assign(staffInactive, "authorized_staff", "selected_units", f.orgID, f.unitA)
	assign(staffDeleted, "authorized_staff", "selected_units", f.orgID, f.unitA)

	foreignOrg := uuid.New()
	if err := f.db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Foreign Assignee Org')`, foreignOrg, "foreign-assignee-"+foreignOrg.String()).Error; err != nil {
		t.Fatal(err)
	}
	foreignUser := insertUser("foreignstaff", "Foreign Staff", "active", false, foreignOrg)
	foreignUnit := uuid.New()
	if err := f.db.Exec(`INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Foreign Assignee Unit', ?, ?)`,
		foreignUnit, foreignUnit.String()[:8], foreignUnit.String(), foreignOrg).Error; err != nil {
		t.Fatal(err)
	}
	assign(foreignUser, "authorized_staff", "all_units", foreignOrg)
	t.Cleanup(func() {
		f.db.Exec(`DELETE FROM user_role_assignment_scopes WHERE assignment_id IN (SELECT id FROM user_role_assignments WHERE user_id IN (?, ?, ?, ?, ?, ?))`,
			staffUnitB, staffAll, staffInactive, staffDeleted, staffNoAssign, foreignUser)
		f.db.Exec(`DELETE FROM user_role_assignments WHERE user_id IN (?, ?, ?, ?, ?, ?)`,
			staffUnitB, staffAll, staffInactive, staffDeleted, staffNoAssign, foreignUser)
		f.db.Exec(`DELETE FROM users WHERE id IN (?, ?, ?, ?, ?, ?)`,
			staffUnitB, staffAll, staffInactive, staffDeleted, staffNoAssign, foreignUser)
		f.db.Exec(`DELETE FROM education_units WHERE id = ?`, foreignUnit)
		f.db.Exec(`DELETE FROM organizations WHERE id = ?`, foreignOrg)
	})

	names := func(items []UserRef) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			if item.ID == uuid.Nil || item.DisplayName == "" {
				t.Fatalf("malformed assignee: %+v", item)
			}
			out = append(out, item.DisplayName)
		}
		return out
	}
	contains := func(items []UserRef, userID uuid.UUID) bool {
		for _, item := range items {
			if item.ID == userID {
				return true
			}
		}
		return false
	}
	assertSorted := func(items []UserRef) {
		t.Helper()
		for i := 1; i < len(items); i++ {
			prev, cur := strings.ToLower(items[i-1].DisplayName), strings.ToLower(items[i].DisplayName)
			if prev > cur || (prev == cur && items[i-1].ID.String() > items[i].ID.String()) {
				t.Fatalf("assignees not sorted by lower(display_name), id: %v", names(items))
			}
		}
	}

	super := f.principal(t, f.super)
	unitAdmin := f.principal(t, f.unitAdmin)
	staffA := f.principal(t, f.staffA)
	conversationA := f.aiWeb
	conversationB := f.aiWAUnitB
	unresolved := f.unresolved
	unknown := uuid.New()

	// System/all-units caller without a conversation sees every eligible org candidate.
	allCandidates, err := f.service.AdminAssignees(ctx, super, nil)
	if err != nil {
		t.Fatalf("super assignees: %v", err)
	}
	assertSorted(allCandidates)
	for _, want := range []uuid.UUID{f.super, f.unitAdmin, f.staffA, f.staffB, staffUnitB, staffAll} {
		if !contains(allCandidates, want) {
			t.Fatalf("super candidates missing %s: %v", want, names(allCandidates))
		}
	}
	for _, excluded := range []uuid.UUID{f.owner, staffInactive, staffDeleted, staffNoAssign, foreignUser} {
		if contains(allCandidates, excluded) {
			t.Fatalf("super candidates included ineligible %s: %v", excluded, names(allCandidates))
		}
	}

	// Unit-scoped caller sees candidates covering its units plus all_units/system candidates.
	unitCandidates, err := f.service.AdminAssignees(ctx, unitAdmin, nil)
	if err != nil {
		t.Fatalf("unit admin assignees: %v", err)
	}
	assertSorted(unitCandidates)
	for _, want := range []uuid.UUID{f.super, f.unitAdmin, f.staffA, f.staffB, staffAll} {
		if !contains(unitCandidates, want) {
			t.Fatalf("unit admin candidates missing %s: %v", want, names(unitCandidates))
		}
	}
	for _, excluded := range []uuid.UUID{staffUnitB, f.owner, staffInactive, staffDeleted, staffNoAssign, foreignUser} {
		if contains(unitCandidates, excluded) {
			t.Fatalf("unit admin candidates included ineligible %s: %v", excluded, names(unitCandidates))
		}
	}

	// Conversation-scoped candidates match the target unit eligibility.
	scopedA, err := f.service.AdminAssignees(ctx, unitAdmin, &conversationA)
	if err != nil {
		t.Fatalf("scoped unitA assignees: %v", err)
	}
	assertSorted(scopedA)
	for _, want := range []uuid.UUID{f.super, f.unitAdmin, f.staffA, f.staffB, staffAll} {
		if !contains(scopedA, want) {
			t.Fatalf("unitA scoped candidates missing %s: %v", want, names(scopedA))
		}
	}
	if contains(scopedA, staffUnitB) || contains(scopedA, staffInactive) || contains(scopedA, staffDeleted) {
		t.Fatalf("unitA scoped candidates included ineligible: %v", names(scopedA))
	}
	if _, err := f.service.AdminAssignees(ctx, staffA, &conversationA); err != nil {
		t.Fatalf("staffA unitA assignees: %v", err)
	}
	if _, err := f.service.AdminAssignees(ctx, unitAdmin, &conversationB); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unitB scoped assignees err=%v, want ErrNotFound", err)
	}

	// NULL-unit conversations are visible only to all_units/system callers and
	// accept only all_units/system-scoped assignees.
	if _, err := f.service.AdminAssignees(ctx, unitAdmin, &unresolved); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unit admin unresolved assignees err=%v, want ErrNotFound", err)
	}
	unresolvedCandidates, err := f.service.AdminAssignees(ctx, super, &unresolved)
	if err != nil {
		t.Fatalf("super unresolved assignees: %v", err)
	}
	assertSorted(unresolvedCandidates)
	for _, want := range []uuid.UUID{f.super, staffAll} {
		if !contains(unresolvedCandidates, want) {
			t.Fatalf("unresolved candidates missing %s: %v", want, names(unresolvedCandidates))
		}
	}
	for _, excluded := range []uuid.UUID{f.unitAdmin, f.staffA, f.staffB, staffUnitB, staffInactive, staffDeleted} {
		if contains(unresolvedCandidates, excluded) {
			t.Fatalf("unresolved candidates included %s: %v", excluded, names(unresolvedCandidates))
		}
	}
	if _, err := f.service.AdminAssignees(ctx, super, &unknown); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown conversation assignees err=%v, want ErrNotFound", err)
	}
	owner := f.principal(t, f.owner)
	if _, err := f.service.AdminAssignees(ctx, owner, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner assignees err=%v, want ErrForbidden", err)
	}
}
