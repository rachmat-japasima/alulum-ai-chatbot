package monitoring

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

const (
	defaultSnapshotDeadline = 2 * time.Second
	queryStatementTimeout   = 1000 * time.Millisecond
	redisPingTimeout        = 250 * time.Millisecond
	defaultQueueWarn        = 300 * time.Second
	defaultWAHAStale        = 120 * time.Second
	defaultAttentionAfter   = 10 * time.Minute
)

// ErrUnavailable indicates PostgreSQL itself could not be probed; the handler
// maps it to 503 MONITORING_UNAVAILABLE.
var ErrUnavailable = errors.New("monitoring snapshot unavailable")

type PingChecker interface {
	Ping(ctx context.Context) error
}

type Config struct {
	QueueAgeWarnSeconds time.Duration
	WAHAStaleSeconds    time.Duration
	JobAttentionAfter   time.Duration
	WAHAConfigured      bool
	AgentRuntimeEnabled bool
	EmbeddingEnabled    bool
	OCREnabled          bool
	Logger              *slog.Logger
}

type Service struct {
	db                     *gorm.DB
	redis                  PingChecker
	queueWarn              time.Duration
	wahaStale              time.Duration
	attentionAfter         time.Duration
	wahaConfigured         bool
	agentRuntimeConfigured bool
	embeddingEnabled       bool
	ocrEnabled             bool
	logger                 *slog.Logger
}

func NewService(db *gorm.DB, redis PingChecker, cfg Config) *Service {
	queueWarn := cfg.QueueAgeWarnSeconds
	if queueWarn <= 0 {
		queueWarn = defaultQueueWarn
	}
	wahaStale := cfg.WAHAStaleSeconds
	if wahaStale <= 0 {
		wahaStale = defaultWAHAStale
	}
	attentionAfter := cfg.JobAttentionAfter
	if attentionAfter <= 0 {
		attentionAfter = defaultAttentionAfter
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		db: db, redis: redis, queueWarn: queueWarn, wahaStale: wahaStale, attentionAfter: attentionAfter,
		wahaConfigured: cfg.WAHAConfigured, agentRuntimeConfigured: cfg.AgentRuntimeEnabled,
		embeddingEnabled: cfg.EmbeddingEnabled, ocrEnabled: cfg.OCREnabled, logger: logger,
	}
}

// EmbeddingConfigured reports whether KNOWLEDGE_EMBEDDING_ENABLED was
// configured at startup. The monitoring snapshot remains FTS-only while Gate 3A
// is parked; parked production keeps this flag false with empty provider keys
// so retrieval stays FTS-only with no provider calls. An accidental true is an
// unparked configuration that fires the metrics guardrail and must be reverted.
func (s *Service) EmbeddingConfigured() bool {
	return s != nil && s.embeddingEnabled
}

// OCRConfigured reports whether KNOWLEDGE_OCR_ENABLED was configured at startup.
func (s *Service) OCRConfigured() bool {
	return s != nil && s.ocrEnabled
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	if s == nil || s.db == nil {
		return Snapshot{}, ErrUnavailable
	}
	started := time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, defaultSnapshotDeadline)
	defer cancel()
	generatedAt := started

	components := Components{}

	pg := s.probePostgres(ctx)
	if pg.Status == "unavailable" {
		return Snapshot{}, ErrUnavailable
	}
	components.Postgres = pg
	components.Redis = s.probeRedis(ctx)
	components.WAHA = s.probeWAHA(ctx, generatedAt)
	components.Queues = s.probeQueues(ctx, generatedAt)
	components.AgentRuns = s.probeAgentRuns(ctx, generatedAt)
	components.KnowledgeAttention = s.probeKnowledgeAttention(ctx, generatedAt)
	components.Provider = s.probeProvider(ctx, generatedAt)
	components.Channel = s.probeChannels(ctx, generatedAt)
	// Gate 3A parked: embedding stays disabled/FTS-only regardless of the flag.
	// Monitoring coverage is intentionally org-scoped (single-organization
	// limitation): probes answer for the configured deployment, not per org.
	components.Embedding = EmbeddingComponent{
		Status: "disabled", Enabled: false, Mode: "fts_only", CheckedAt: generatedAt,
	}

	status := topLevelStatus(components)
	return Snapshot{
		GeneratedAt: generatedAt,
		DurationMS:  max(0, int(time.Since(started).Milliseconds())),
		Status:      status,
		Components:  components,
	}, nil
}

func withQueryTimeout(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	queryCtx, cancel := context.WithTimeout(ctx, queryStatementTimeout)
	defer cancel()
	return db.WithContext(queryCtx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL statement_timeout = '1000ms'").Error; err != nil {
			return err
		}
		return fn(tx)
	})
}

func (s *Service) probePostgres(ctx context.Context) PostgresComponent {
	checkedAt := time.Now().UTC()
	start := time.Now()
	var one int
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw("SELECT 1").Scan(&one).Error
	})
	latency := max(0, int(time.Since(start).Milliseconds()))
	if err != nil {
		return PostgresComponent{
			Status: "unavailable", CheckedAt: checkedAt, LatencyMS: latency, ErrorCode: ptr("DB_UNAVAILABLE"),
		}
	}
	return PostgresComponent{Status: "ok", CheckedAt: checkedAt, LatencyMS: latency, ErrorCode: nil}
}

func (s *Service) probeRedis(ctx context.Context) RedisComponent {
	checkedAt := time.Now().UTC()
	if s.redis == nil {
		return RedisComponent{Status: "unavailable", CheckedAt: checkedAt, LatencyMS: 0, ErrorCode: ptr("REDIS_UNAVAILABLE")}
	}
	pingCtx, cancel := context.WithTimeout(ctx, redisPingTimeout)
	defer cancel()
	start := time.Now()
	err := s.redis.Ping(pingCtx)
	latency := max(0, int(time.Since(start).Milliseconds()))
	if err != nil {
		code := "REDIS_UNAVAILABLE"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(pingCtx.Err(), context.DeadlineExceeded) {
			code = "REDIS_TIMEOUT"
		}
		return RedisComponent{Status: "unavailable", CheckedAt: checkedAt, LatencyMS: latency, ErrorCode: ptr(code)}
	}
	return RedisComponent{Status: "ok", CheckedAt: checkedAt, LatencyMS: latency, ErrorCode: nil}
}

func wahaSessionStatus(channelStatus string) string {
	switch channelStatus {
	case "active":
		return "connected"
	case "disconnected", "inactive":
		return "disconnected"
	default:
		return "unknown"
	}
}

func (s *Service) probeWAHA(ctx context.Context, now time.Time) WAHAComponent {
	staleSeconds := max(1, int(s.wahaStale.Seconds()))
	component := WAHAComponent{
		Status: "not_configured", CheckedAt: now, ObservedAt: nil,
		StaleAfterSeconds: staleSeconds, SessionStatus: "unknown", ErrorCode: ptr("WAHA_NOT_CONFIGURED"),
	}
	if !s.wahaConfigured {
		return component
	}
	component.Status = "unavailable"
	component.ErrorCode = ptr("WAHA_STATUS_UNAVAILABLE")
	if s.db == nil {
		return component
	}
	var row struct {
		Status    string
		UpdatedAt time.Time
	}
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw(`
			SELECT status, updated_at
			FROM channels
			WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'
			LIMIT 1`).Scan(&row).Error
	})
	if err != nil || row.Status == "" {
		return component
	}
	return wahaObservedComponent(now, s.wahaStale, wahaSessionStatus(row.Status), row.UpdatedAt)
}

func wahaObservedComponent(now time.Time, staleAfter time.Duration, sessionStatus string, observedAt time.Time) WAHAComponent {
	observed := observedAt.UTC()
	component := WAHAComponent{
		Status: "unavailable", CheckedAt: now, ObservedAt: &observed,
		StaleAfterSeconds: max(1, int(staleAfter.Seconds())), SessionStatus: sessionStatus,
		ErrorCode: nil,
	}
	switch {
	case now.Sub(observed) > staleAfter:
		component.Status = "stale"
	case sessionStatus == "disconnected":
		component.Status = "degraded"
	case sessionStatus == "connected":
		component.Status = "ok"
	default:
		component.ErrorCode = ptr("WAHA_STATUS_UNAVAILABLE")
	}
	return component
}

func (s *Service) probeQueues(ctx context.Context, now time.Time) QueuesComponent {
	return QueuesComponent{
		Inbound: s.probeInboundQueue(ctx, now),
		Outbox:  s.probeOutboxQueue(ctx, now),
	}
}

func (s *Service) probeInboundQueue(ctx context.Context, now time.Time) InboundQueueComponent {
	component := InboundQueueComponent{Status: "unavailable", CheckedAt: now, ErrorCode: ptr("QUEUE_AGGREGATE_FAILED")}
	var row struct {
		Queued              int64
		Leased              int64
		Succeeded           int64
		Failed              int64
		DeadLettered        int64
		Skipped             int64
		Cancelled           int64
		OldestQueuedAge     *float64
		CurrentDeadLettered int64
		OldestDeadLetterAge *float64
		ExpiredLeases       int64
	}
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw(`
			SELECT
				count(*) FILTER (WHERE status = 'queued') AS queued,
				count(*) FILTER (WHERE status = 'leased') AS leased,
				count(*) FILTER (WHERE status = 'succeeded' AND updated_at >= now() - interval '24 hours') AS succeeded,
				count(*) FILTER (WHERE status = 'failed' AND updated_at >= now() - interval '24 hours') AS failed,
				count(*) FILTER (WHERE status = 'dead_lettered' AND updated_at >= now() - interval '24 hours') AS dead_lettered,
				count(*) FILTER (WHERE status = 'skipped' AND updated_at >= now() - interval '24 hours') AS skipped,
				count(*) FILTER (WHERE status = 'cancelled' AND updated_at >= now() - interval '24 hours') AS cancelled,
				EXTRACT(EPOCH FROM (now() - min(created_at) FILTER (WHERE status = 'queued')))::float8 AS oldest_queued_age,
				count(*) FILTER (WHERE status = 'dead_lettered') AS current_dead_lettered,
				EXTRACT(EPOCH FROM (now() - min(updated_at) FILTER (WHERE status = 'dead_lettered')))::float8 AS oldest_dead_letter_age,
				count(*) FILTER (WHERE status = 'leased' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()) AS expired_leases
			FROM whatsapp_inbound_jobs`).Scan(&row).Error
	})
	if err != nil {
		return component
	}
	component.Counts = InboundCounts{Queued: row.Queued, Leased: row.Leased, DeadLettered: row.CurrentDeadLettered}
	component.Last24h = InboundLast24h{
		Succeeded: row.Succeeded, Failed: row.Failed, DeadLettered: row.DeadLettered,
		Skipped: row.Skipped, Cancelled: row.Cancelled,
	}
	component.OldestQueuedAgeSeconds = secondsOrNil(row.OldestQueuedAge)
	component.OldestDeadLetterAgeSeconds = secondsOrNil(row.OldestDeadLetterAge)
	component.ExpiredLeases = row.ExpiredLeases
	component.ErrorCode = nil
	component.Status = "ok"
	if row.CurrentDeadLettered > 0 || row.ExpiredLeases > 0 ||
		(component.OldestQueuedAgeSeconds != nil && *component.OldestQueuedAgeSeconds > int64(s.queueWarn.Seconds())) {
		component.Status = "degraded"
	}
	return component
}

func (s *Service) probeOutboxQueue(ctx context.Context, now time.Time) OutboxQueueComponent {
	component := OutboxQueueComponent{Status: "unavailable", CheckedAt: now, ErrorCode: ptr("QUEUE_AGGREGATE_FAILED")}
	var row struct {
		Pending             int64
		Processing          int64
		Sent                int64
		Failed              int64
		DeadLettered        int64
		Cancelled           int64
		OldestPendingAge    *float64
		CurrentDeadLettered int64
		OldestDeadLetterAge *float64
		ExpiredLeases       int64
	}
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw(`
			SELECT
				count(*) FILTER (WHERE status = 'pending') AS pending,
				count(*) FILTER (WHERE status = 'processing') AS processing,
				count(*) FILTER (WHERE status = 'sent' AND updated_at >= now() - interval '24 hours') AS sent,
				count(*) FILTER (WHERE status = 'failed' AND updated_at >= now() - interval '24 hours') AS failed,
				count(*) FILTER (WHERE status = 'dead_lettered' AND updated_at >= now() - interval '24 hours') AS dead_lettered,
				count(*) FILTER (WHERE status = 'cancelled' AND updated_at >= now() - interval '24 hours') AS cancelled,
				EXTRACT(EPOCH FROM (now() - min(created_at) FILTER (WHERE status = 'pending')))::float8 AS oldest_pending_age,
				count(*) FILTER (WHERE status = 'dead_lettered') AS current_dead_lettered,
				EXTRACT(EPOCH FROM (now() - min(updated_at) FILTER (WHERE status = 'dead_lettered')))::float8 AS oldest_dead_letter_age,
				count(*) FILTER (WHERE status = 'processing' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()) AS expired_leases
			FROM message_outbox`).Scan(&row).Error
	})
	if err != nil {
		return component
	}
	component.Counts = OutboxCounts{Pending: row.Pending, Processing: row.Processing, DeadLettered: row.CurrentDeadLettered}
	component.Last24h = OutboxLast24h{
		Sent: row.Sent, Failed: row.Failed, DeadLettered: row.DeadLettered, Cancelled: row.Cancelled,
	}
	component.OldestPendingAgeSeconds = secondsOrNil(row.OldestPendingAge)
	component.OldestDeadLetterAgeSeconds = secondsOrNil(row.OldestDeadLetterAge)
	component.ExpiredLeases = row.ExpiredLeases
	component.ErrorCode = nil
	component.Status = "ok"
	if row.CurrentDeadLettered > 0 || row.ExpiredLeases > 0 ||
		(component.OldestPendingAgeSeconds != nil && *component.OldestPendingAgeSeconds > int64(s.queueWarn.Seconds())) {
		component.Status = "degraded"
	}
	return component
}

func (s *Service) probeAgentRuns(ctx context.Context, now time.Time) AgentRunsComponent {
	component := AgentRunsComponent{Status: "unavailable", CheckedAt: now, ErrorCode: ptr("AGENT_RUN_AGGREGATE_FAILED")}
	var row struct {
		Queued       int64
		Running      int64
		Completed    int64
		Failed       int64
		Cancelled    int64
		TimedOut     int64
		OldestActive *float64
	}
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw(`
			WITH runs AS (
				SELECT
					agent_runs.*,
					CASE
						WHEN agent_runs.status NOT IN ('failed', 'timed_out') THEN false
						ELSE EXISTS (
							SELECT 1
							FROM agent_runs recovery
							WHERE recovery.status = 'completed'
								AND recovery.completed_at IS NOT NULL
								AND recovery.completed_at > agent_runs.completed_at
								AND (
									recovery.retry_of_run_id = agent_runs.id
									OR (
										agent_runs.trigger_message_id IS NOT NULL
										AND agent_runs.trigger_message_id <> '00000000-0000-0000-0000-000000000000'::uuid
										AND recovery.conversation_id = agent_runs.conversation_id
										AND recovery.trigger_message_id = agent_runs.trigger_message_id
									)
								)
						)
					END AS superseded
				FROM agent_runs
			)
			SELECT
				count(*) FILTER (WHERE status = 'queued') AS queued,
				count(*) FILTER (WHERE status = 'running') AS running,
				count(*) FILTER (WHERE status = 'completed' AND completed_at >= now() - interval '24 hours') AS completed,
				count(*) FILTER (WHERE status = 'failed' AND NOT superseded AND completed_at >= now() - interval '24 hours') AS failed,
				count(*) FILTER (WHERE status = 'cancelled' AND completed_at >= now() - interval '24 hours') AS cancelled,
				count(*) FILTER (WHERE status = 'timed_out' AND NOT superseded AND completed_at >= now() - interval '24 hours') AS timed_out,
				EXTRACT(EPOCH FROM (now() - min(created_at) FILTER (WHERE status IN ('queued', 'running'))))::float8 AS oldest_active
			FROM runs`).Scan(&row).Error
	})
	if err != nil {
		return component
	}
	component.Queued = row.Queued
	component.Running = row.Running
	component.Last24h = AgentRunsLast24h{
		Completed: row.Completed, Failed: row.Failed, Cancelled: row.Cancelled, TimedOut: row.TimedOut,
	}
	component.OldestActiveAgeSeconds = secondsOrNil(row.OldestActive)
	component.ErrorCode = nil
	component.Status = "ok"
	if row.Failed > 0 || row.TimedOut > 0 ||
		(component.OldestActiveAgeSeconds != nil && *component.OldestActiveAgeSeconds > int64(s.queueWarn.Seconds())) {
		component.Status = "degraded"
	}
	return component
}

func (s *Service) probeKnowledgeAttention(ctx context.Context, now time.Time) KnowledgeAttentionComponent {
	component := KnowledgeAttentionComponent{Status: "unavailable", CheckedAt: now, ErrorCode: ptr("KNOWLEDGE_ATTENTION_FAILED")}
	var row struct {
		AttentionCount int64
		OldestAge      *float64
	}
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw(`
			WITH latest_jobs AS (
				SELECT DISTINCT ON (version_id) state, created_at, lease_expires_at
				FROM knowledge_ingestion_jobs
				ORDER BY version_id, updated_at DESC, id DESC
			),
			attention AS (
				SELECT created_at FROM latest_jobs
				WHERE state = 'failed'
				   OR (state = 'queued' AND created_at < now() - make_interval(secs => ?))
				   OR (state = 'leased' AND lease_expires_at IS NOT NULL AND lease_expires_at < now())
			)
			SELECT count(*) AS attention_count,
				EXTRACT(EPOCH FROM (now() - min(created_at)))::float8 AS oldest_age
			FROM attention`, s.attentionAfter.Seconds()).Scan(&row).Error
	})
	if err != nil {
		return component
	}
	component.AttentionCount = row.AttentionCount
	component.OldestAttentionAgeSeconds = secondsOrNil(row.OldestAge)
	component.ErrorCode = nil
	component.Status = "ok"
	if row.AttentionCount > 0 {
		component.Status = "degraded"
	}
	return component
}

func (s *Service) probeProvider(ctx context.Context, now time.Time) ProviderComponent {
	component := ProviderComponent{Status: "unavailable", CheckedAt: now, ErrorCode: ptr("PROVIDER_STATUS_UNAVAILABLE")}
	component.AgentRuntime = AgentRuntimeComponent{
		Configured: s.agentRuntimeConfigured, Status: "unknown",
	}
	component.Chat = ChatProviderComponent{}

	var (
		lastSuccessAt *time.Time
		lastFailureAt *time.Time
		lastErrorCode *string
		providerName  *string
		modelName     *string
	)
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		var runRow struct {
			LastSuccessAt *time.Time
			LastFailureAt *time.Time
			LastErrorCode *string
		}
		if err := tx.Raw(`
			SELECT
				max(completed_at) FILTER (WHERE status = 'completed') AS last_success_at,
				max(completed_at) FILTER (WHERE status IN ('failed', 'timed_out')) AS last_failure_at
			FROM agent_runs`).Scan(&runRow).Error; err != nil {
			return err
		}
		lastSuccessAt = runRow.LastSuccessAt
		lastFailureAt = runRow.LastFailureAt
		var failureRow struct {
			FailureCode *string
		}
		if err := tx.Raw(`
			SELECT failure_code
			FROM agent_runs
			WHERE status IN ('failed', 'timed_out')
			ORDER BY completed_at DESC NULLS LAST, updated_at DESC, id DESC
			LIMIT 1`).Scan(&failureRow).Error; err != nil {
			return err
		}
		lastErrorCode = failureRow.FailureCode
		var chatRow struct {
			Provider *string
			Model    *string
		}
		if err := tx.Raw(`
			SELECT p.provider AS provider, m.model AS model
			FROM ai_provider_configs AS p
			JOIN ai_model_configs AS m ON m.provider_config_id = p.id
			WHERE p.status = 'active' AND m.status = 'active' AND m.purpose = 'chat'
			ORDER BY p.provider ASC, m.model ASC
			LIMIT 1`).Scan(&chatRow).Error; err != nil {
			return err
		}
		providerName = chatRow.Provider
		modelName = chatRow.Model
		return nil
	})
	if err != nil {
		component.AgentRuntime.Status = "unavailable"
		component.ErrorCode = ptr("PROVIDER_STATUS_UNAVAILABLE")
		return component
	}

	component.AgentRuntime.LastSuccessAt = utcOrNil(lastSuccessAt)
	component.AgentRuntime.LastFailureAt = utcOrNil(lastFailureAt)
	component.AgentRuntime.LastErrorCode = lastErrorCode
	if s.agentRuntimeConfigured {
		switch {
		case lastSuccessAt == nil && lastFailureAt == nil:
			component.AgentRuntime.Status = "unknown"
		case lastFailureAt != nil && (lastSuccessAt == nil || lastFailureAt.After(*lastSuccessAt)):
			component.AgentRuntime.Status = "degraded"
		default:
			component.AgentRuntime.Status = "ok"
		}
	}
	component.Chat = ChatProviderComponent{
		Provider: providerName, Model: modelName,
		LastSuccessAt: utcOrNil(lastSuccessAt), LastFailureAt: utcOrNil(lastFailureAt),
		LastErrorCode: lastErrorCode,
	}
	if !s.agentRuntimeConfigured && providerName == nil {
		component.Status = "not_configured"
		component.ErrorCode = nil
		return component
	}
	component.ErrorCode = nil
	component.Status = "ok"
	chatDegraded := lastFailureAt != nil && (lastSuccessAt == nil || lastFailureAt.After(*lastSuccessAt))
	if component.AgentRuntime.Status == "degraded" || chatDegraded {
		component.Status = "degraded"
	}
	return component
}

func (s *Service) probeChannels(ctx context.Context, now time.Time) ChannelComponent {
	component := ChannelComponent{
		Status: "unavailable", CheckedAt: now, Items: []ChannelItem{},
		ErrorCode: ptr("CHANNEL_QUERY_FAILED"),
	}
	err := withQueryTimeout(ctx, s.db, func(tx *gorm.DB) error {
		return tx.Raw(`
			SELECT key, type, provider, status, updated_at
			FROM channels
			ORDER BY key ASC`).Scan(&component.Items).Error
	})
	if err != nil {
		component.Items = []ChannelItem{}
		return component
	}
	for i := range component.Items {
		component.Items[i].UpdatedAt = component.Items[i].UpdatedAt.UTC()
	}
	component.ErrorCode = nil
	component.Status = "ok"
	for _, item := range component.Items {
		if item.Status != "active" {
			component.Status = "degraded"
			break
		}
	}
	return component
}

func topLevelStatus(c Components) string {
	all := []string{
		c.Postgres.Status, c.Redis.Status, c.WAHA.Status,
		c.Queues.Inbound.Status, c.Queues.Outbox.Status,
		c.AgentRuns.Status, c.KnowledgeAttention.Status, c.Provider.Status, c.Channel.Status,
		c.Embedding.Status,
	}
	status := "ok"
	for _, value := range all {
		switch value {
		case "unavailable":
			return "partial"
		case "degraded", "stale":
			status = "degraded"
		}
	}
	return status
}

func secondsOrNil(value *float64) *int64 {
	if value == nil {
		return nil
	}
	seconds := int64(*value)
	if seconds < 0 {
		seconds = 0
	}
	return &seconds
}

func utcOrNil(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}

func ptr[T any](value T) *T {
	return &value
}
