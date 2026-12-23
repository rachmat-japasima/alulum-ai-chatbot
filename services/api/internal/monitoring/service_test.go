package monitoring

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

func testService(wahaConfigured bool) *Service {
	return NewService(nil, nil, Config{
		WAHAConfigured: wahaConfigured,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func TestSnapshotUnavailableWithoutDatabase(t *testing.T) {
	if _, err := testService(false).Snapshot(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("snapshot without db = %v, want ErrUnavailable", err)
	}
}

func TestProbeWAHAStates(t *testing.T) {
	now := time.Now().UTC()

	unconfigured := testService(false).probeWAHA(now)
	if unconfigured.Status != "not_configured" || unconfigured.ErrorCode == nil || *unconfigured.ErrorCode != "WAHA_NOT_CONFIGURED" {
		t.Fatalf("unconfigured WAHA = %+v", unconfigured)
	}
	if unconfigured.StaleAfterSeconds != 120 {
		t.Fatalf("default stale seconds = %d, want 120", unconfigured.StaleAfterSeconds)
	}

	configured := testService(true)
	if got := configured.probeWAHA(now); got.Status != "unavailable" || got.ErrorCode == nil || *got.ErrorCode != "WAHA_STATUS_UNAVAILABLE" {
		t.Fatalf("unobserved WAHA = %+v", got)
	}

	configured.RecordWAHAObservation("connected")
	if got := configured.probeWAHA(now); got.Status != "ok" || got.SessionStatus != "connected" || got.ErrorCode != nil {
		t.Fatalf("connected WAHA = %+v", got)
	}
	configured.RecordWAHAObservation("disconnected")
	if got := configured.probeWAHA(now); got.Status != "degraded" || got.SessionStatus != "disconnected" {
		t.Fatalf("disconnected WAHA = %+v", got)
	}
	configured.RecordWAHAObservation("garbage")
	if got := configured.probeWAHA(now); got.SessionStatus != "unknown" {
		t.Fatalf("unknown WAHA status = %q", got.SessionStatus)
	}

	configured.RecordWAHAObservation("connected")
	if got := configured.probeWAHA(now.Add(3 * time.Minute)); got.Status != "stale" {
		t.Fatalf("stale WAHA = %+v", got)
	}

	custom := NewService(nil, nil, Config{WAHAConfigured: true, WAHAStaleSeconds: 5 * time.Second})
	custom.RecordWAHAObservation("connected")
	if got := custom.probeWAHA(now.Add(6 * time.Second)); got.Status != "stale" || got.StaleAfterSeconds != 5 {
		t.Fatalf("custom stale WAHA = %+v", got)
	}
}

type pingFunc func(context.Context) error

func (f pingFunc) Ping(ctx context.Context) error { return f(ctx) }

func TestProbeRedisTimeoutAndUnavailable(t *testing.T) {
	service := testService(false)
	if got := service.probeRedis(context.Background()); got.Status != "unavailable" || got.ErrorCode == nil || *got.ErrorCode != "REDIS_UNAVAILABLE" {
		t.Fatalf("nil redis = %+v", got)
	}

	failing := NewService(nil, pingFunc(func(context.Context) error { return errors.New("down") }), Config{})
	if got := failing.probeRedis(context.Background()); got.Status != "unavailable" || *got.ErrorCode != "REDIS_UNAVAILABLE" {
		t.Fatalf("failing redis = %+v", got)
	}
	timingOut := NewService(nil, pingFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}), Config{})
	if got := timingOut.probeRedis(context.Background()); got.Status != "unavailable" || *got.ErrorCode != "REDIS_TIMEOUT" {
		t.Fatalf("timing out redis = %+v", got)
	}
	ok := NewService(nil, pingFunc(func(context.Context) error { return nil }), Config{})
	if got := ok.probeRedis(context.Background()); got.Status != "ok" || got.ErrorCode != nil {
		t.Fatalf("healthy redis = %+v", got)
	}
}

func TestTopLevelStatusRollup(t *testing.T) {
	healthy := Components{
		Postgres:           PostgresComponent{Status: "ok"},
		Redis:              RedisComponent{Status: "ok"},
		WAHA:               WAHAComponent{Status: "not_configured"},
		Queues:             QueuesComponent{Inbound: InboundQueueComponent{Status: "ok"}, Outbox: OutboxQueueComponent{Status: "ok"}},
		AgentRuns:          AgentRunsComponent{Status: "ok"},
		KnowledgeAttention: KnowledgeAttentionComponent{Status: "ok"},
		Provider:           ProviderComponent{Status: "not_configured"},
		Channel:            ChannelComponent{Status: "ok"},
		Embedding:          EmbeddingComponent{Status: "disabled"},
	}
	if got := topLevelStatus(healthy); got != "ok" {
		t.Fatalf("healthy status = %q, want ok", got)
	}
	degraded := healthy
	degraded.WAHA.Status = "stale"
	if got := topLevelStatus(degraded); got != "degraded" {
		t.Fatalf("stale status = %q, want degraded", got)
	}
	partial := degraded
	partial.Redis.Status = "unavailable"
	if got := topLevelStatus(partial); got != "partial" {
		t.Fatalf("unavailable status = %q, want partial", got)
	}
}
