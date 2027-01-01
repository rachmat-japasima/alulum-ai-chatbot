package observability

import "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"

// MonitoringSamples converts the internal monitoring snapshot into the
// backend-only Prometheus contract. It exposes only bounded aggregate values:
// no user identifiers, content, object keys, URLs, error text, or secrets.
// An unavailable snapshot still returns the full known series so scrapers and
// alerts can distinguish "zero" from "monitoring/PostgreSQL unreachable".
func MonitoringSamples(snapshot monitoring.Snapshot, available, embeddingConfigured, ocrConfigured bool) []Sample {
	if !available {
		snapshot = monitoring.Snapshot{}
	}
	components := snapshot.Components
	inbound := components.Queues.Inbound
	outbox := components.Queues.Outbox
	agentRuns := components.AgentRuns
	knowledge := components.KnowledgeAttention
	waha := components.WAHA

	wahaConfigured := waha.Status != "" && waha.Status != "not_configured"
	wahaObserved := int64(0)
	if waha.ObservedAt != nil {
		wahaObserved = waha.ObservedAt.Unix()
	}
	status := ""
	if available {
		status = snapshot.Status
	}
	componentUp := func(componentStatus string) float64 {
		return boolValue(available && componentStatus == "ok")
	}

	return []Sample{
		{Name: "alulum_monitoring_up", Value: boolValue(available)},
		{Name: "alulum_monitoring_status", Labels: []Label{{Name: "status", Value: "ok"}}, Value: boolValue(status == "ok")},
		{Name: "alulum_monitoring_status", Labels: []Label{{Name: "status", Value: "degraded"}}, Value: boolValue(status == "degraded")},
		{Name: "alulum_monitoring_status", Labels: []Label{{Name: "status", Value: "partial"}}, Value: boolValue(status == "partial")},
		{Name: "alulum_component_up", Labels: []Label{{Name: "component", Value: "queues_inbound"}}, Value: componentUp(inbound.Status)},
		{Name: "alulum_component_up", Labels: []Label{{Name: "component", Value: "queues_outbox"}}, Value: componentUp(outbox.Status)},
		{Name: "alulum_component_up", Labels: []Label{{Name: "component", Value: "agent_runs"}}, Value: componentUp(agentRuns.Status)},
		{Name: "alulum_component_up", Labels: []Label{{Name: "component", Value: "knowledge_attention"}}, Value: componentUp(knowledge.Status)},
		{Name: "alulum_postgres_up", Value: boolValue(available && components.Postgres.Status == "ok")},
		{Name: "alulum_redis_up", Value: boolValue(components.Redis.Status == "ok")},
		{Name: "alulum_waha_configured", Value: boolValue(wahaConfigured)},
		{Name: "alulum_waha_ok", Value: boolValue(waha.Status == "ok")},
		{Name: "alulum_waha_stale", Value: boolValue(waha.Status == "stale")},
		{Name: "alulum_waha_observed_timestamp_seconds", Value: float64(wahaObserved)},
		{Name: "alulum_waha_stale_after_seconds", Value: float64(max(0, waha.StaleAfterSeconds))},
		{Name: "alulum_inbound_jobs", Labels: []Label{{Name: "status", Value: "queued"}}, Value: float64(inbound.Counts.Queued)},
		{Name: "alulum_inbound_jobs", Labels: []Label{{Name: "status", Value: "leased"}}, Value: float64(inbound.Counts.Leased)},
		{Name: "alulum_inbound_dead_lettered", Value: float64(inbound.Counts.DeadLettered)},
		{Name: "alulum_inbound_dead_lettered_24h", Value: float64(inbound.Last24h.DeadLettered)},
		{Name: "alulum_inbound_expired_leases", Value: float64(inbound.ExpiredLeases)},
		{Name: "alulum_inbound_oldest_queued_age_seconds", Value: ageValue(inbound.OldestQueuedAgeSeconds)},
		{Name: "alulum_inbound_oldest_dead_letter_age_seconds", Value: ageValue(inbound.OldestDeadLetterAgeSeconds)},
		{Name: "alulum_outbox_jobs", Labels: []Label{{Name: "status", Value: "pending"}}, Value: float64(outbox.Counts.Pending)},
		{Name: "alulum_outbox_jobs", Labels: []Label{{Name: "status", Value: "processing"}}, Value: float64(outbox.Counts.Processing)},
		{Name: "alulum_outbox_dead_lettered", Value: float64(outbox.Counts.DeadLettered)},
		{Name: "alulum_outbox_dead_lettered_24h", Value: float64(outbox.Last24h.DeadLettered)},
		{Name: "alulum_outbox_expired_leases", Value: float64(outbox.ExpiredLeases)},
		{Name: "alulum_outbox_oldest_pending_age_seconds", Value: ageValue(outbox.OldestPendingAgeSeconds)},
		{Name: "alulum_outbox_oldest_dead_letter_age_seconds", Value: ageValue(outbox.OldestDeadLetterAgeSeconds)},
		{Name: "alulum_agent_runs", Labels: []Label{{Name: "status", Value: "queued"}}, Value: float64(agentRuns.Queued)},
		{Name: "alulum_agent_runs", Labels: []Label{{Name: "status", Value: "running"}}, Value: float64(agentRuns.Running)},
		{Name: "alulum_agent_runs_failed_24h", Value: float64(agentRuns.Last24h.Failed)},
		{Name: "alulum_agent_runs_timed_out_24h", Value: float64(agentRuns.Last24h.TimedOut)},
		{Name: "alulum_agent_runs_oldest_active_age_seconds", Value: ageValue(agentRuns.OldestActiveAgeSeconds)},
		{Name: "alulum_knowledge_attention_count", Value: float64(knowledge.AttentionCount)},
		{Name: "alulum_knowledge_oldest_attention_age_seconds", Value: ageValue(knowledge.OldestAttentionAgeSeconds)},
		// Guardrail: report the configured flag. The monitoring snapshot
		// remains FTS-only while Gate 3A is parked; parked production keeps
		// this flag false with empty provider keys so retrieval stays FTS-only
		// with no provider calls. An accidental 1 is an unparked configuration:
		// it fires this guardrail and must be reverted.
		{Name: "alulum_embedding_enabled", Value: boolValue(embeddingConfigured)},
		{Name: "alulum_knowledge_ocr_enabled", Value: boolValue(ocrConfigured)},
	}
}

func ageValue(value *int64) float64 {
	if value == nil || *value < 0 {
		return 0
	}
	return float64(*value)
}
