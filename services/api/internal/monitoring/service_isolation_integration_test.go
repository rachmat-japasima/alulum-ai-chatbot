package monitoring

import (
	"context"
	"testing"
)

func TestMonitoringIntegrationSchemaIsolation(t *testing.T) {
	seeded := monitoringIntegrationDB(t)
	isolated := monitoringIntegrationDB(t)
	seedMonitoringFixture(t, seeded)

	service := NewService(isolated, pingFunc(func(context.Context) error { return nil }), Config{
		WAHAConfigured:      true,
		AgentRuntimeEnabled: true,
		EmbeddingEnabled:    true,
	})
	snapshot, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	runs := snapshot.Components.AgentRuns
	if runs.Queued != 0 || runs.Running != 0 ||
		runs.Last24h.Completed != 0 || runs.Last24h.Failed != 0 ||
		runs.Last24h.Cancelled != 0 || runs.Last24h.TimedOut != 0 {
		t.Fatalf("agent runs leaked across monitoring schemas: %+v", runs)
	}
	inbound := snapshot.Components.Queues.Inbound
	if inbound.Counts.Queued != 0 || inbound.Counts.Leased != 0 || inbound.Counts.DeadLettered != 0 ||
		inbound.OldestQueuedAgeSeconds != nil || inbound.OldestDeadLetterAgeSeconds != nil ||
		inbound.Last24h.Succeeded != 0 || inbound.Last24h.Failed != 0 ||
		inbound.Last24h.DeadLettered != 0 || inbound.Last24h.Skipped != 0 ||
		inbound.Last24h.Cancelled != 0 || inbound.ExpiredLeases != 0 {
		t.Fatalf("inbound queue leaked across monitoring schemas: %+v", inbound)
	}
	outbox := snapshot.Components.Queues.Outbox
	if outbox.Counts.Pending != 0 || outbox.Counts.Processing != 0 || outbox.Counts.DeadLettered != 0 ||
		outbox.OldestPendingAgeSeconds != nil || outbox.OldestDeadLetterAgeSeconds != nil ||
		outbox.Last24h.Sent != 0 || outbox.Last24h.Failed != 0 ||
		outbox.Last24h.DeadLettered != 0 || outbox.Last24h.Cancelled != 0 ||
		outbox.ExpiredLeases != 0 {
		t.Fatalf("outbox leaked across monitoring schemas: %+v", outbox)
	}
	if attention := snapshot.Components.KnowledgeAttention; attention.AttentionCount != 0 {
		t.Fatalf("knowledge attention leaked across monitoring schemas: %+v", attention)
	}
}
