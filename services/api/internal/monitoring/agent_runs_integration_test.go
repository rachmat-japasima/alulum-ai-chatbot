package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type monitoringAgentRunsFixture struct {
	db         *gorm.DB
	service    *Service
	channelID  uuid.UUID
	contactID  uuid.UUID
	snapshotAt time.Time
}

func newMonitoringAgentRunsFixture(t *testing.T) *monitoringAgentRunsFixture {
	t.Helper()
	db := monitoringIntegrationDB(t)
	channelID := uuid.New()
	mustExec(t, db, `INSERT INTO channels (id, key, type, provider, status)
		VALUES (?, ?, 'web', 'test', 'active')`, channelID, "monitor-runs-"+channelID.String())
	contactID := uuid.New()
	mustExec(t, db, `INSERT INTO contacts (id, channel_id, provider_address, display_name)
		VALUES (?, ?, ?, 'Monitoring Run Fixture')`, contactID, channelID, "monitor-runs-"+contactID.String()+"@example.test")
	return &monitoringAgentRunsFixture{
		db:         db,
		service:    NewService(db, pingFunc(func(context.Context) error { return nil }), Config{}),
		channelID:  channelID,
		contactID:  contactID,
		snapshotAt: time.Now().UTC(),
	}
}

func (f *monitoringAgentRunsFixture) conversation(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, f.db, `INSERT INTO conversations (id, channel_id, contact_id, status)
		VALUES (?, ?, ?, 'active')`, id, f.channelID, f.contactID)
	return id
}

func (f *monitoringAgentRunsFixture) message(t *testing.T, conversationID uuid.UUID) uuid.UUID {
	t.Helper()
	return f.messageWithID(t, conversationID, uuid.New())
}

func (f *monitoringAgentRunsFixture) messageWithID(t *testing.T, conversationID, id uuid.UUID) uuid.UUID {
	t.Helper()
	mustExec(t, f.db, `INSERT INTO messages (id, conversation_id, channel_id, direction, sender_type, content_type, content, status)
		VALUES (?, ?, ?, 'inbound', 'contact', 'text', 'fixture', 'received')`, id, conversationID, f.channelID)
	return id
}

func (f *monitoringAgentRunsFixture) run(
	t *testing.T,
	conversationID uuid.UUID,
	triggerMessageID any,
	status string,
	createdAt time.Time,
	completedAt time.Time,
	failureCode any,
	retryOfRunID any,
) uuid.UUID {
	t.Helper()
	id := uuid.New()
	mustExec(t, f.db, `INSERT INTO agent_runs
		(id, conversation_id, trigger_message_id, status, request_id, trace_id, created_at, completed_at, failure_code, retry_of_run_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, conversationID, triggerMessageID, status, "req-"+id.String(), "trace-"+id.String(),
		createdAt, completedAt, failureCode, retryOfRunID)
	return id
}

func (f *monitoringAgentRunsFixture) agentRuns(t *testing.T) AgentRunsComponent {
	t.Helper()
	return f.service.probeAgentRuns(context.Background(), f.snapshotAt)
}

func TestMonitoringAgentRunsUnresolvedFailuresPostgres(t *testing.T) {
	t.Run("unresolved failures counted and degrade", func(t *testing.T) {
		f := newMonitoringAgentRunsFixture(t)
		conv := f.conversation(t)
		failedTrigger := f.message(t, conv)
		timedOutTrigger := f.message(t, conv)
		now := f.snapshotAt

		f.run(t, conv, failedTrigger, "failed", now.Add(-2*time.Hour), now.Add(-time.Hour), "TEST_MONITOR_FAIL", nil)
		f.run(t, conv, timedOutTrigger, "timed_out", now.Add(-90*time.Minute), now.Add(-30*time.Minute), nil, nil)

		got := f.agentRuns(t)
		if got.Last24h.Failed != 1 || got.Last24h.TimedOut != 1 || got.Last24h.Completed != 0 {
			t.Fatalf("last24h = %+v, want failed=1 timed_out=1 completed=0", got.Last24h)
		}
		if got.Status != "degraded" || got.ErrorCode != nil {
			t.Fatalf("agent runs = %+v, want degraded", got)
		}
	})

	t.Run("superseded by same trigger completed run is ok", func(t *testing.T) {
		f := newMonitoringAgentRunsFixture(t)
		conv := f.conversation(t)
		trigger := f.message(t, conv)
		now := f.snapshotAt

		f.run(t, conv, trigger, "completed", now.Add(-3*time.Hour), now.Add(-2*time.Hour), nil, nil)
		f.run(t, conv, trigger, "failed", now.Add(-2*time.Hour), now.Add(-time.Hour), "PROVIDER_ERROR", nil)
		f.run(t, conv, trigger, "timed_out", now.Add(-90*time.Minute), now.Add(-45*time.Minute), nil, nil)
		f.run(t, conv, trigger, "completed", now.Add(-30*time.Minute), now.Add(-20*time.Minute), nil, nil)

		got := f.agentRuns(t)
		if got.Last24h.Failed != 0 || got.Last24h.TimedOut != 0 || got.Last24h.Completed != 2 {
			t.Fatalf("last24h = %+v, want failed=0 timed_out=0 completed=2", got.Last24h)
		}
		if got.Status != "ok" || got.ErrorCode != nil {
			t.Fatalf("agent runs = %+v, want ok", got)
		}
	})

	t.Run("completed run in another conversation does not supersede", func(t *testing.T) {
		f := newMonitoringAgentRunsFixture(t)
		conv := f.conversation(t)
		otherConv := f.conversation(t)
		trigger := f.message(t, conv)
		now := f.snapshotAt

		f.run(t, conv, trigger, "failed", now.Add(-2*time.Hour), now.Add(-time.Hour), "PROVIDER_ERROR", nil)
		f.run(t, otherConv, trigger, "completed", now.Add(-30*time.Minute), now.Add(-20*time.Minute), nil, nil)

		got := f.agentRuns(t)
		if got.Last24h.Failed != 1 || got.Last24h.Completed != 1 {
			t.Fatalf("last24h = %+v, want failed=1 completed=1", got.Last24h)
		}
		if got.Status != "degraded" {
			t.Fatalf("agent runs = %+v, want degraded", got)
		}
	})

	t.Run("superseded via retry reference is ok", func(t *testing.T) {
		f := newMonitoringAgentRunsFixture(t)
		conv := f.conversation(t)
		now := f.snapshotAt

		failedID := f.run(t, conv, nil, "failed", now.Add(-2*time.Hour), now.Add(-time.Hour), "PROVIDER_ERROR", nil)
		f.run(t, conv, nil, "completed", now.Add(-30*time.Minute), now.Add(-20*time.Minute), nil, failedID)
		timedOutID := f.run(t, conv, nil, "timed_out", now.Add(-3*time.Hour), now.Add(-2*time.Hour), nil, nil)
		f.run(t, conv, nil, "completed", now.Add(-40*time.Minute), now.Add(-10*time.Minute), nil, timedOutID)

		got := f.agentRuns(t)
		if got.Last24h.Failed != 0 || got.Last24h.TimedOut != 0 || got.Last24h.Completed != 2 {
			t.Fatalf("last24h = %+v, want failed=0 timed_out=0 completed=2", got.Last24h)
		}
		if got.Status != "ok" || got.ErrorCode != nil {
			t.Fatalf("agent runs = %+v, want ok", got)
		}
	})

	t.Run("null and zero trigger failures remain counted", func(t *testing.T) {
		f := newMonitoringAgentRunsFixture(t)
		conv := f.conversation(t)
		zeroTrigger := f.messageWithID(t, conv, uuid.Nil)
		otherTrigger := f.message(t, conv)
		now := f.snapshotAt

		f.run(t, conv, nil, "failed", now.Add(-2*time.Hour), now.Add(-time.Hour), "PROVIDER_ERROR", nil)
		f.run(t, conv, zeroTrigger, "timed_out", now.Add(-2*time.Hour), now.Add(-90*time.Minute), nil, nil)
		f.run(t, conv, zeroTrigger, "completed", now.Add(-80*time.Minute), now.Add(-70*time.Minute), nil, nil)
		f.run(t, conv, otherTrigger, "completed", now.Add(-30*time.Minute), now.Add(-20*time.Minute), nil, nil)

		got := f.agentRuns(t)
		if got.Last24h.Failed != 1 || got.Last24h.TimedOut != 1 || got.Last24h.Completed != 2 {
			t.Fatalf("last24h = %+v, want failed=1 timed_out=1 completed=2", got.Last24h)
		}
		if got.Status != "degraded" {
			t.Fatalf("agent runs = %+v, want degraded", got)
		}
	})

	t.Run("completed run before failure does not supersede", func(t *testing.T) {
		f := newMonitoringAgentRunsFixture(t)
		conv := f.conversation(t)
		trigger := f.message(t, conv)
		now := f.snapshotAt

		f.run(t, conv, trigger, "completed", now.Add(-3*time.Hour), now.Add(-2*time.Hour), nil, nil)
		f.run(t, conv, trigger, "failed", now.Add(-2*time.Hour), now.Add(-time.Hour), "PROVIDER_ERROR", nil)

		got := f.agentRuns(t)
		if got.Last24h.Failed != 1 || got.Last24h.Completed != 1 {
			t.Fatalf("last24h = %+v, want failed=1 completed=1", got.Last24h)
		}
		if got.Status != "degraded" {
			t.Fatalf("agent runs = %+v, want degraded", got)
		}
	})
}
