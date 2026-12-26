package observability

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWriteExpositionEscapesLabelsAndFormatsValues(t *testing.T) {
	var out bytes.Buffer
	err := WriteExposition(&out, []Sample{
		{Name: "alulum_test_version", Value: 1},
		{Name: "alulum_test_label", Labels: []Label{{Name: "value", Value: "line\nquote\"slash\\"}}, Value: 2.5},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "alulum_test_version 1\nalulum_test_label{value=\"line\\nquote\\\"slash\\\\\"} 2.5\n"
	if out.String() != want {
		t.Fatalf("exposition = %q, want %q", out.String(), want)
	}
}

func TestWorkerMetricsLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	metrics := NewWorkerMetrics()
	metrics.now = func() time.Time { return now }
	tracker := metrics.Tracker("knowledge-worker", true)
	tracker.Start()
	started := tracker.State()
	if started.LastSuccess != now || !started.Enabled || started.Cycles != 0 || started.Errors != 0 {
		t.Fatalf("started state = %+v", started)
	}
	tracker.Record(3, nil)
	success := tracker.State()
	if success.Cycles != 1 || success.Errors != 0 || success.LastBatch != 3 || success.LastSuccess != now {
		t.Fatalf("success state = %+v", success)
	}
	now = now.Add(time.Minute)
	tracker.Record(5, errors.New("provider failure with secret payload"))
	failed := tracker.State()
	if failed.Cycles != 2 || failed.Errors != 1 || failed.LastBatch != 5 || !failed.LastSuccess.Equal(success.LastSuccess) {
		t.Fatalf("failed state = %+v", failed)
	}
	tracker.Record(2, nil)
	recovered := tracker.State()
	if recovered.Cycles != 3 || recovered.Errors != 1 || recovered.LastSuccess != now {
		t.Fatalf("recovered state = %+v", recovered)
	}
	tracker.SetEnabled(false)
	if tracker.State().Enabled {
		t.Fatal("disabled tracker still reports enabled")
	}

	var out bytes.Buffer
	if err := WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`alulum_worker_enabled{worker="knowledge-worker"} 0`,
		`alulum_worker_last_success_timestamp_seconds{worker="knowledge-worker"} 1798279260`,
		`alulum_worker_cycles_total{worker="knowledge-worker"} 3`,
		`alulum_worker_errors_total{worker="knowledge-worker"} 1`,
		`alulum_worker_last_batch_items{worker="knowledge-worker"} 2`,
	} {
		if !strings.Contains(out.String(), line+"\n") {
			t.Fatalf("metrics missing %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatalf("metrics leaked error text: %s", out.String())
	}
}

func TestWorkerMetricsSortedAndNilSafe(t *testing.T) {
	metrics := NewWorkerMetrics()
	metrics.Tracker("whatsapp-worker-outbox", true)
	metrics.Tracker("whatsapp-worker-inbound", true)
	var out bytes.Buffer
	if err := WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	inbound := strings.Index(out.String(), `worker="whatsapp-worker-inbound"`)
	outbox := strings.Index(out.String(), `worker="whatsapp-worker-outbox"`)
	if inbound < 0 || outbox < 0 || inbound > outbox {
		t.Fatalf("worker metrics not sorted: %s", out.String())
	}
	var nilTracker *WorkerTracker
	nilTracker.Start()
	nilTracker.Record(1, errors.New("ignored"))
	nilTracker.SetEnabled(false)
	if nilTracker.State() != (WorkerState{}) {
		t.Fatalf("nil tracker state = %+v", nilTracker.State())
	}
	var nilServer *MetricsServer
	if nilServer.Addr() != "" || nilServer.Shutdown(context.Background()) != nil {
		t.Fatal("nil metrics server should be inert")
	}
}

func TestStartMetricsServerDisabledAndGracefulShutdown(t *testing.T) {
	server, err := StartMetricsServer("", func() []Sample { return nil }, nil)
	if err != nil || server != nil {
		t.Fatalf("empty address = %v, %v", server, err)
	}

	metrics := NewWorkerMetrics()
	metrics.Tracker("knowledge-embedding-worker", false)
	server, err = StartMetricsServer("127.0.0.1:0", metrics.Samples, nil)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodGet, "http://"+server.Addr()+"/internal/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("metrics response = %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(body), `alulum_worker_enabled{worker="knowledge-embedding-worker"} 0`) {
		t.Fatalf("metrics body = %s", body)
	}

	post, err := http.NewRequest(http.MethodPost, "http://"+server.Addr()+"/internal/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	postResponse, err := http.DefaultClient.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	postResponse.Body.Close()
	if postResponse.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", postResponse.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}
