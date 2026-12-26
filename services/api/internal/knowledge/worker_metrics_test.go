package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

func waitForWorkerCycles(t *testing.T, tracker *observability.WorkerTracker, cycles uint64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if tracker.State().Cycles >= cycles {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("worker did not reach %d recorded cycles: %+v", cycles, tracker.State())
}

func runUntilCycles(t *testing.T, tracker *observability.WorkerTracker, cycles uint64, run func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	waitForWorkerCycles(t, tracker, cycles)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("worker Run returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
}

func TestKnowledgeWorkerRunRecordsCyclesAndErrors(t *testing.T) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("knowledge-worker", true)
	calls := 0
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("database temporarily unavailable")
		}
		return nil, nil
	}}
	worker := testWorker(t, queue, &fakeObjects{}, WorkerOptions{Metrics: tracker})
	runUntilCycles(t, tracker, 2, worker.Run)

	state := tracker.State()
	if !state.Enabled || state.Cycles < 2 || state.Errors < 1 || state.LastSuccess.IsZero() {
		t.Fatalf("unexpected knowledge worker metrics state: %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`alulum_worker_enabled{worker="knowledge-worker"} 1`,
		`alulum_worker_last_success_timestamp_seconds{worker="knowledge-worker"}`,
		`alulum_worker_cycles_total{worker="knowledge-worker"}`,
		`alulum_worker_errors_total{worker="knowledge-worker"}`,
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("metrics missing %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "database temporarily unavailable") {
		t.Fatalf("metrics leaked raw error:\n%s", out.String())
	}
}

func TestEmbeddingWorkerRunRecordsCyclesAndErrors(t *testing.T) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("knowledge-embedding-worker", true)
	profile := testEmbeddingWorkerProfile()
	calls := 0
	queue := &fakeEmbeddingQueue{claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("database temporarily unavailable")
		}
		return nil, nil
	}}
	worker, err := NewEmbeddingWorker(queue, embedding.NewFakeProviders(map[string]embedding.Embedder{
		profile.ID: &embedding.FakeEmbedder{ProfileValue: profile},
	}), EmbeddingWorkerOptions{
		Owner: "embedding-worker-test", Batch: 4, Lease: time.Minute,
		Interval: time.Millisecond, ShutdownTimeout: time.Second, Enabled: true, Metrics: tracker,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	runUntilCycles(t, tracker, 2, worker.Run)

	state := tracker.State()
	if !state.Enabled || state.Cycles < 2 || state.Errors < 1 || state.LastSuccess.IsZero() {
		t.Fatalf("unexpected embedding worker metrics state: %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `alulum_worker_enabled{worker="knowledge-embedding-worker"} 1`) {
		t.Fatalf("embedding worker enabled metric missing:\n%s", out.String())
	}
	if strings.Contains(out.String(), "database temporarily unavailable") {
		t.Fatalf("metrics leaked raw error:\n%s", out.String())
	}
}
