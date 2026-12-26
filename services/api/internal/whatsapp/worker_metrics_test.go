package whatsapp

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func unreachableWhatsAppStore(t *testing.T) *PostgresStore {
	t.Helper()
	db, err := gorm.Open(postgres.Open("postgres://user:pass@127.0.0.1:1/alulum?sslmode=disable&connect_timeout=1"), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return NewPostgresStore(db)
}

func runWhatsAppWorkerMetricsCycle(t *testing.T, tracker *observability.WorkerTracker, run func(context.Context)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state := tracker.State()
		if state.Cycles >= 1 && state.Errors >= 1 {
			cancel()
			select {
			case <-done:
				return
			case <-time.After(2 * time.Second):
				t.Fatal("worker did not stop after cancellation")
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("worker did not record a failed cycle: %+v", tracker.State())
}

func TestInboundWorkerRunRecordsMetrics(t *testing.T) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("whatsapp-worker-inbound", true)
	worker, err := NewInboundWorker(unreachableWhatsAppStore(t), completingWhatsAppRuntime("never called"), InboundWorkerConfig{
		Owner: "inbound-metrics-test", Batch: 2, Interval: time.Millisecond, Lease: time.Second,
		RuntimeTimeout: time.Second, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: tracker,
	})
	if err != nil {
		t.Fatal(err)
	}
	runWhatsAppWorkerMetricsCycle(t, tracker, worker.Run)

	state := tracker.State()
	if !state.Enabled || state.Cycles < 1 || state.Errors < 1 || state.LastSuccess.IsZero() || state.LastBatch != 0 {
		t.Fatalf("unexpected inbound worker metrics state: %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`alulum_worker_enabled{worker="whatsapp-worker-inbound"} 1`,
		`alulum_worker_errors_total{worker="whatsapp-worker-inbound"}`,
		`alulum_worker_cycles_total{worker="whatsapp-worker-inbound"}`,
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("metrics missing %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "worker") && strings.Contains(out.String(), "postgres://") {
		t.Fatalf("metrics leaked database URL:\n%s", out.String())
	}
}

func TestOutboxDispatcherRunRecordsMetrics(t *testing.T) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("whatsapp-worker-outbox", true)
	client, err := NewWAHAClient("http://127.0.0.1:1", "waha-test-key", "default", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher, err := NewOutboxDispatcher(unreachableWhatsAppStore(t), client, OutboxConfig{
		Owner: "outbox-metrics-test", Batch: 2, Interval: time.Millisecond, Lease: time.Second,
		RetryInterval: time.Second, MaxAttempts: 3, RequestTimeout: time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: tracker,
	})
	if err != nil {
		t.Fatal(err)
	}
	runWhatsAppWorkerMetricsCycle(t, tracker, dispatcher.Run)

	state := tracker.State()
	if !state.Enabled || state.Cycles < 1 || state.Errors < 1 || state.LastSuccess.IsZero() || state.LastBatch != 0 {
		t.Fatalf("unexpected outbox worker metrics state: %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`alulum_worker_enabled{worker="whatsapp-worker-outbox"} 1`,
		`alulum_worker_errors_total{worker="whatsapp-worker-outbox"}`,
		`alulum_worker_cycles_total{worker="whatsapp-worker-outbox"}`,
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("metrics missing %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "waha-test-key") || strings.Contains(out.String(), "postgres://") {
		t.Fatalf("metrics leaked secret or URL:\n%s", out.String())
	}
}
