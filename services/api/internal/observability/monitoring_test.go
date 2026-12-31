package observability

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
)

func int64Ptr(value int64) *int64 { return &value }

func TestMonitoringSamplesExposeFullAggregateContract(t *testing.T) {
	observed := time.Unix(1766743200, 0).UTC()
	snapshot := monitoring.Snapshot{
		Status: "degraded",
		Components: monitoring.Components{
			Postgres: monitoring.PostgresComponent{Status: "ok"},
			Redis:    monitoring.RedisComponent{Status: "unavailable"},
			WAHA: monitoring.WAHAComponent{
				Status: "ok", ObservedAt: &observed, StaleAfterSeconds: 120,
			},
			Queues: monitoring.QueuesComponent{
				Inbound: monitoring.InboundQueueComponent{
					Status:                     "ok",
					Counts:                     monitoring.InboundCounts{Queued: 3, Leased: 2, DeadLettered: 14},
					Last24h:                    monitoring.InboundLast24h{DeadLettered: 4},
					ExpiredLeases:              1,
					OldestQueuedAgeSeconds:     int64Ptr(45),
					OldestDeadLetterAgeSeconds: int64Ptr(3600),
				},
				Outbox: monitoring.OutboxQueueComponent{
					Status:                     "ok",
					Counts:                     monitoring.OutboxCounts{Pending: 6, Processing: 7, DeadLettered: 15},
					Last24h:                    monitoring.OutboxLast24h{DeadLettered: 8},
					ExpiredLeases:              2,
					OldestPendingAgeSeconds:    int64Ptr(90),
					OldestDeadLetterAgeSeconds: int64Ptr(7200),
				},
			},
			AgentRuns: monitoring.AgentRunsComponent{
				Status: "ok", Queued: 9, Running: 10,
				Last24h:                monitoring.AgentRunsLast24h{Failed: 11, TimedOut: 12},
				OldestActiveAgeSeconds: int64Ptr(30),
			},
			KnowledgeAttention: monitoring.KnowledgeAttentionComponent{
				Status: "ok", AttentionCount: 13, OldestAttentionAgeSeconds: int64Ptr(300),
			},
			Embedding: monitoring.EmbeddingComponent{Enabled: true, Mode: "vector"},
		},
	}

	var out bytes.Buffer
	if err := WriteExposition(&out, MonitoringSamples(snapshot, true, false, false)); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"alulum_monitoring_up 1",
		`alulum_monitoring_status{status="ok"} 0`,
		`alulum_monitoring_status{status="degraded"} 1`,
		`alulum_monitoring_status{status="partial"} 0`,
		`alulum_component_up{component="queues_inbound"} 1`,
		`alulum_component_up{component="queues_outbox"} 1`,
		`alulum_component_up{component="agent_runs"} 1`,
		`alulum_component_up{component="knowledge_attention"} 1`,
		"alulum_postgres_up 1",
		"alulum_redis_up 0",
		"alulum_waha_configured 1",
		"alulum_waha_ok 1",
		"alulum_waha_stale 0",
		"alulum_waha_observed_timestamp_seconds 1766743200",
		"alulum_waha_stale_after_seconds 120",
		`alulum_inbound_jobs{status="queued"} 3`,
		`alulum_inbound_jobs{status="leased"} 2`,
		"alulum_inbound_dead_lettered 14",
		"alulum_inbound_dead_lettered_24h 4",
		"alulum_inbound_expired_leases 1",
		"alulum_inbound_oldest_queued_age_seconds 45",
		"alulum_inbound_oldest_dead_letter_age_seconds 3600",
		`alulum_outbox_jobs{status="pending"} 6`,
		`alulum_outbox_jobs{status="processing"} 7`,
		"alulum_outbox_dead_lettered 15",
		"alulum_outbox_dead_lettered_24h 8",
		"alulum_outbox_expired_leases 2",
		"alulum_outbox_oldest_pending_age_seconds 90",
		"alulum_outbox_oldest_dead_letter_age_seconds 7200",
		`alulum_agent_runs{status="queued"} 9`,
		`alulum_agent_runs{status="running"} 10`,
		"alulum_agent_runs_failed_24h 11",
		"alulum_agent_runs_timed_out_24h 12",
		"alulum_agent_runs_oldest_active_age_seconds 30",
		"alulum_knowledge_attention_count 13",
		"alulum_knowledge_oldest_attention_age_seconds 300",
		"alulum_embedding_enabled 0",
		"alulum_knowledge_ocr_enabled 0",
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("monitoring exposition =\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestMonitoringSamplesHandleWAHAStatesAndMissingAges(t *testing.T) {
	cases := []struct {
		name       string
		waha       monitoring.WAHAComponent
		wantConfig string
		wantOK     string
		wantStale  string
		wantTS     string
	}{
		{
			name:       "not configured",
			waha:       monitoring.WAHAComponent{Status: "not_configured", StaleAfterSeconds: 120},
			wantConfig: "0", wantOK: "0", wantStale: "0", wantTS: "0",
		},
		{
			name:       "stale with observed timestamp",
			waha:       monitoring.WAHAComponent{Status: "stale", StaleAfterSeconds: 120, ObservedAt: ptrTime(time.Unix(1700000000, 0))},
			wantConfig: "1", wantOK: "0", wantStale: "1", wantTS: "1700000000",
		},
		{
			name:       "degraded",
			waha:       monitoring.WAHAComponent{Status: "degraded", StaleAfterSeconds: 60},
			wantConfig: "1", wantOK: "0", wantStale: "0", wantTS: "0",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			snapshot := monitoring.Snapshot{Components: monitoring.Components{
				Postgres: monitoring.PostgresComponent{Status: "unavailable"},
				WAHA:     testCase.waha,
			}}
			var out bytes.Buffer
			if err := WriteExposition(&out, MonitoringSamples(snapshot, true, false, false)); err != nil {
				t.Fatal(err)
			}
			body := out.String()
			for _, line := range []string{
				"alulum_monitoring_up 1",
				"alulum_postgres_up 0",
				"alulum_waha_configured " + testCase.wantConfig,
				"alulum_waha_ok " + testCase.wantOK,
				"alulum_waha_stale " + testCase.wantStale,
				"alulum_waha_observed_timestamp_seconds " + testCase.wantTS,
				"alulum_inbound_dead_lettered 0",
				"alulum_inbound_oldest_queued_age_seconds 0",
				"alulum_inbound_oldest_dead_letter_age_seconds 0",
				"alulum_outbox_dead_lettered 0",
				"alulum_outbox_oldest_pending_age_seconds 0",
				"alulum_outbox_oldest_dead_letter_age_seconds 0",
				"alulum_agent_runs_oldest_active_age_seconds 0",
				"alulum_knowledge_oldest_attention_age_seconds 0",
			} {
				if !strings.Contains(body, line+"\n") {
					t.Fatalf("missing %q in:\n%s", line, body)
				}
			}
		})
	}
}

func TestMonitoringSamplesUnavailableSnapshotKeepsKnownSeries(t *testing.T) {
	var out bytes.Buffer
	if err := WriteExposition(&out, MonitoringSamples(monitoring.Snapshot{}, false, true, true)); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, line := range []string{
		"alulum_monitoring_up 0",
		`alulum_monitoring_status{status="ok"} 0`,
		`alulum_monitoring_status{status="degraded"} 0`,
		`alulum_monitoring_status{status="partial"} 0`,
		`alulum_component_up{component="queues_inbound"} 0`,
		`alulum_component_up{component="queues_outbox"} 0`,
		`alulum_component_up{component="agent_runs"} 0`,
		`alulum_component_up{component="knowledge_attention"} 0`,
		"alulum_postgres_up 0",
		"alulum_redis_up 0",
		"alulum_waha_configured 0",
		"alulum_waha_ok 0",
		"alulum_waha_stale 0",
		"alulum_waha_observed_timestamp_seconds 0",
		"alulum_waha_stale_after_seconds 0",
		`alulum_inbound_jobs{status="queued"} 0`,
		`alulum_inbound_jobs{status="leased"} 0`,
		"alulum_inbound_dead_lettered 0",
		"alulum_inbound_dead_lettered_24h 0",
		"alulum_inbound_expired_leases 0",
		"alulum_inbound_oldest_queued_age_seconds 0",
		"alulum_inbound_oldest_dead_letter_age_seconds 0",
		`alulum_outbox_jobs{status="pending"} 0`,
		`alulum_outbox_jobs{status="processing"} 0`,
		"alulum_outbox_dead_lettered 0",
		"alulum_outbox_dead_lettered_24h 0",
		"alulum_outbox_expired_leases 0",
		"alulum_outbox_oldest_pending_age_seconds 0",
		"alulum_outbox_oldest_dead_letter_age_seconds 0",
		`alulum_agent_runs{status="queued"} 0`,
		`alulum_agent_runs{status="running"} 0`,
		"alulum_agent_runs_failed_24h 0",
		"alulum_agent_runs_timed_out_24h 0",
		"alulum_agent_runs_oldest_active_age_seconds 0",
		"alulum_knowledge_attention_count 0",
		"alulum_knowledge_oldest_attention_age_seconds 0",
		"alulum_embedding_enabled 1",
		"alulum_knowledge_ocr_enabled 1",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("missing %q in unavailable exposition:\n%s", line, body)
		}
	}
	if strings.Count(body, "\n") != 38 {
		t.Fatalf("expected 38 series, got %d:\n%s", strings.Count(body, "\n"), body)
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
