package monitoring

import "time"

type Snapshot struct {
	GeneratedAt time.Time  `json:"generated_at"`
	DurationMS  int        `json:"duration_ms"`
	Status      string     `json:"status"`
	Components  Components `json:"components"`
}

type Components struct {
	Postgres           PostgresComponent           `json:"postgres"`
	Redis              RedisComponent              `json:"redis"`
	WAHA               WAHAComponent               `json:"waha"`
	Queues             QueuesComponent             `json:"queues"`
	AgentRuns          AgentRunsComponent          `json:"agent_runs"`
	KnowledgeAttention KnowledgeAttentionComponent `json:"knowledge_attention"`
	Provider           ProviderComponent           `json:"provider"`
	Channel            ChannelComponent            `json:"channel"`
	Embedding          EmbeddingComponent          `json:"embedding"`
}

type PostgresComponent struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	LatencyMS int       `json:"latency_ms"`
	ErrorCode *string   `json:"error_code"`
}

type RedisComponent struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	LatencyMS int       `json:"latency_ms"`
	ErrorCode *string   `json:"error_code"`
}

type WAHAComponent struct {
	Status            string     `json:"status"`
	CheckedAt         time.Time  `json:"checked_at"`
	ObservedAt        *time.Time `json:"observed_at"`
	StaleAfterSeconds int        `json:"stale_after_seconds"`
	SessionStatus     string     `json:"session_status"`
	ErrorCode         *string    `json:"error_code"`
}

type QueuesComponent struct {
	Inbound InboundQueueComponent `json:"inbound"`
	Outbox  OutboxQueueComponent  `json:"outbox"`
}

type InboundQueueComponent struct {
	Status                     string         `json:"status"`
	CheckedAt                  time.Time      `json:"checked_at"`
	Counts                     InboundCounts  `json:"counts"`
	Last24h                    InboundLast24h `json:"last_24h"`
	OldestQueuedAgeSeconds     *int64         `json:"oldest_queued_age_seconds"`
	OldestDeadLetterAgeSeconds *int64         `json:"oldest_dead_letter_age_seconds"`
	ExpiredLeases              int64          `json:"expired_leases"`
	ErrorCode                  *string        `json:"error_code"`
}

type InboundCounts struct {
	Queued       int64 `json:"queued"`
	Leased       int64 `json:"leased"`
	DeadLettered int64 `json:"dead_lettered"`
}

type InboundLast24h struct {
	Succeeded    int64 `json:"succeeded"`
	Failed       int64 `json:"failed"`
	DeadLettered int64 `json:"dead_lettered"`
	Skipped      int64 `json:"skipped"`
	Cancelled    int64 `json:"cancelled"`
}

type OutboxQueueComponent struct {
	Status                     string        `json:"status"`
	CheckedAt                  time.Time     `json:"checked_at"`
	Counts                     OutboxCounts  `json:"counts"`
	Last24h                    OutboxLast24h `json:"last_24h"`
	OldestPendingAgeSeconds    *int64        `json:"oldest_pending_age_seconds"`
	OldestDeadLetterAgeSeconds *int64        `json:"oldest_dead_letter_age_seconds"`
	ExpiredLeases              int64         `json:"expired_leases"`
	ErrorCode                  *string       `json:"error_code"`
}

type OutboxCounts struct {
	Pending      int64 `json:"pending"`
	Processing   int64 `json:"processing"`
	DeadLettered int64 `json:"dead_lettered"`
}

type OutboxLast24h struct {
	Sent         int64 `json:"sent"`
	Failed       int64 `json:"failed"`
	DeadLettered int64 `json:"dead_lettered"`
	Cancelled    int64 `json:"cancelled"`
}

type AgentRunsComponent struct {
	Status                 string           `json:"status"`
	CheckedAt              time.Time        `json:"checked_at"`
	Queued                 int64            `json:"queued"`
	Running                int64            `json:"running"`
	OldestActiveAgeSeconds *int64           `json:"oldest_active_age_seconds"`
	Last24h                AgentRunsLast24h `json:"last_24h"`
	ErrorCode              *string          `json:"error_code"`
}

type AgentRunsLast24h struct {
	Completed int64 `json:"completed"`
	Failed    int64 `json:"failed"`
	Cancelled int64 `json:"cancelled"`
	TimedOut  int64 `json:"timed_out"`
}

type KnowledgeAttentionComponent struct {
	Status                    string    `json:"status"`
	CheckedAt                 time.Time `json:"checked_at"`
	AttentionCount            int64     `json:"attention_count"`
	OldestAttentionAgeSeconds *int64    `json:"oldest_attention_age_seconds"`
	ErrorCode                 *string   `json:"error_code"`
}

type ProviderComponent struct {
	Status       string                `json:"status"`
	CheckedAt    time.Time             `json:"checked_at"`
	AgentRuntime AgentRuntimeComponent `json:"agent_runtime"`
	Chat         ChatProviderComponent `json:"chat"`
	ErrorCode    *string               `json:"error_code"`
}

type AgentRuntimeComponent struct {
	Configured    bool       `json:"configured"`
	Status        string     `json:"status"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastFailureAt *time.Time `json:"last_failure_at"`
	LastErrorCode *string    `json:"last_error_code"`
}

type ChatProviderComponent struct {
	Provider      *string    `json:"provider"`
	Model         *string    `json:"model"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastFailureAt *time.Time `json:"last_failure_at"`
	LastErrorCode *string    `json:"last_error_code"`
}

type ChannelComponent struct {
	Status    string        `json:"status"`
	CheckedAt time.Time     `json:"checked_at"`
	Items     []ChannelItem `json:"items"`
	ErrorCode *string       `json:"error_code"`
}

type ChannelItem struct {
	Key       string    `json:"key"`
	Type      string    `json:"type"`
	Provider  string    `json:"provider"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

type EmbeddingComponent struct {
	Status    string    `json:"status"`
	Enabled   bool      `json:"enabled"`
	Mode      string    `json:"mode"`
	CheckedAt time.Time `json:"checked_at"`
}
