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

func TestProbeWAHAUnconfiguredAndMissingDB(t *testing.T) {
	now := time.Now().UTC()

	unconfigured := testService(false).probeWAHA(context.Background(), now)
	if unconfigured.Status != "not_configured" || unconfigured.ErrorCode == nil || *unconfigured.ErrorCode != "WAHA_NOT_CONFIGURED" {
		t.Fatalf("unconfigured WAHA = %+v", unconfigured)
	}
	if unconfigured.StaleAfterSeconds != 120 {
		t.Fatalf("default stale seconds = %d, want 120", unconfigured.StaleAfterSeconds)
	}

	configured := NewService(nil, nil, Config{WAHAConfigured: true, WAHAStaleSeconds: 5 * time.Second})
	if got := configured.probeWAHA(context.Background(), now); got.Status != "unavailable" ||
		got.ErrorCode == nil || *got.ErrorCode != "WAHA_STATUS_UNAVAILABLE" || got.StaleAfterSeconds != 5 {
		t.Fatalf("configured WAHA without DB = %+v", got)
	}
	for _, test := range []struct{ input, want string }{
		{"active", "connected"},
		{"disconnected", "disconnected"},
		{"inactive", "disconnected"},
		{"garbage", "unknown"},
		{"", "unknown"},
	} {
		if got := wahaSessionStatus(test.input); got != test.want {
			t.Fatalf("wahaSessionStatus(%q) = %q, want %q", test.input, got, test.want)
		}
	}

	observed := now.Add(-30 * time.Second)
	for _, test := range []struct {
		name       string
		staleAfter time.Duration
		status     string
		observedAt time.Time
		wantStatus string
		wantCode   string
	}{
		{"connected", 120 * time.Second, "connected", observed, "ok", ""},
		{"disconnected", 120 * time.Second, "disconnected", observed, "degraded", ""},
		{"unknown", 120 * time.Second, "unknown", observed, "unavailable", "WAHA_STATUS_UNAVAILABLE"},
		{"stale", 120 * time.Second, "connected", now.Add(-3 * time.Minute), "stale", ""},
		{"custom stale", 5 * time.Second, "connected", now.Add(-6 * time.Second), "stale", ""},
	} {
		got := wahaObservedComponent(now, test.staleAfter, test.status, test.observedAt)
		if got.Status != test.wantStatus {
			t.Fatalf("%s WAHA status = %+v, want %s", test.name, got, test.wantStatus)
		}
		if test.wantCode == "" && got.ErrorCode != nil {
			t.Fatalf("%s WAHA error = %v, want nil", test.name, *got.ErrorCode)
		}
		if test.wantCode != "" && (got.ErrorCode == nil || *got.ErrorCode != test.wantCode) {
			t.Fatalf("%s WAHA error = %v, want %s", test.name, got.ErrorCode, test.wantCode)
		}
		if got.StaleAfterSeconds != max(1, int(test.staleAfter.Seconds())) {
			t.Fatalf("%s stale_after_seconds = %d", test.name, got.StaleAfterSeconds)
		}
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

func TestEmbeddingConfiguredReportsStartupFlag(t *testing.T) {
	var nilService *Service
	if nilService.EmbeddingConfigured() {
		t.Fatal("nil service must report embedding unconfigured")
	}
	if NewService(nil, nil, Config{}).EmbeddingConfigured() {
		t.Fatal("default config must report embedding unconfigured")
	}
	if !NewService(nil, nil, Config{EmbeddingEnabled: true}).EmbeddingConfigured() {
		t.Fatal("enabled config must report embedding configured")
	}
}

func TestOCRConfiguredReportsStartupFlag(t *testing.T) {
	var nilService *Service
	if nilService.OCRConfigured() {
		t.Fatal("nil service must report OCR unconfigured")
	}
	if NewService(nil, nil, Config{}).OCRConfigured() {
		t.Fatal("default config must report OCR unconfigured")
	}
	if !NewService(nil, nil, Config{OCREnabled: true}).OCRConfigured() {
		t.Fatal("enabled config must report OCR configured")
	}
}
