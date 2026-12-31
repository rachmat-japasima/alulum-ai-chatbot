package knowledge

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

func ocrMetricsExposition(t *testing.T, metrics *observability.OCRMetrics) string {
	t.Helper()
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func assertOCRMetricLines(t *testing.T, body string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("metrics missing %q:\n%s", line, body)
		}
	}
}

func TestOCRWorkerMetricsUpdateOnImageAndPDFJobFlows(t *testing.T) {
	t.Run("image success", func(t *testing.T) {
		data := makeTestPNG(t, 2, 2)
		lease := ocrLease("secret-document.png", MIMEPNG, int64(len(data)))
		recognized := "secret extracted content should stay out of metrics"
		provider := &fakeOCRProvider{fn: func(context.Context, OCRPageInput) (OCRPageResult, error) {
			return OCRPageResult{Text: recognized, PageCount: 1, FinishReason: "stop", InputTokens: 12, OutputTokens: 7, TotalTokens: 19}, nil
		}}
		queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) { return []JobLease{lease}, nil }}
		metrics := observability.NewOCRMetrics()
		worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{OCRMetrics: metrics}, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		body := ocrMetricsExposition(t, metrics)
		assertOCRMetricLines(t, body,
			`alulum_knowledge_ocr_jobs_total{result="succeeded"} 1`,
			`alulum_knowledge_ocr_pages_total{result="ocr_succeeded"} 1`,
			`alulum_knowledge_ocr_requests_total{result="success"} 1`,
			"alulum_knowledge_ocr_job_duration_seconds_count 1",
			"alulum_knowledge_ocr_request_duration_seconds_count 1",
			"alulum_knowledge_ocr_billed_pages_total 1",
			"alulum_knowledge_ocr_inflight_requests 0",
		)
		for _, forbidden := range []string{recognized, "secret-document.png", "test-key", "Bearer"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("metrics leaked %q:\n%s", forbidden, body)
			}
		}
	})

	t.Run("pdf embedded plus ocr page", func(t *testing.T) {
		data := []byte("%PDF-1.7\nsynthetic\n")
		lease := ocrLease("scan.pdf", MIMEPDF, int64(len(data)))
		tools := &fakePDFTools{info: PDFInfo{Pages: 2}, texts: map[int]string{1: usablePageText, 2: "1"}}
		provider := &fakeOCRProvider{}
		queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) { return []JobLease{lease}, nil }}
		metrics := observability.NewOCRMetrics()
		worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, tools, mediaPolicy(true), OCRWorkerOptions{OCRMetrics: metrics}, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		body := ocrMetricsExposition(t, metrics)
		assertOCRMetricLines(t, body,
			`alulum_knowledge_ocr_jobs_total{result="succeeded"} 1`,
			`alulum_knowledge_ocr_pages_total{result="embedded"} 1`,
			`alulum_knowledge_ocr_pages_total{result="ocr_succeeded"} 1`,
			`alulum_knowledge_ocr_requests_total{result="success"} 1`,
			"alulum_knowledge_ocr_billed_pages_total 1",
		)
	})
}

func TestOCRWorkerMetricsUpdateOnFailureAndEmptyFlows(t *testing.T) {
	cases := []struct {
		name       string
		failure    error
		empty      bool
		wantResult string
		wantPages  string
		wantBilled string
	}{
		{"timeout", mediaFailure(FailureOCRTimeout, errors.New("secret raw timeout")), false, "timeout", "ocr_failed", "0"},
		{"rate limited", mediaFailure(FailureOCRRateLimited, nil), false, "rate_limited", "ocr_failed", "0"},
		{"upstream", mediaFailure(FailureOCRUpstream, errors.New("Bearer test-key")), false, "upstream", "ocr_failed", "0"},
		{"invalid", mediaFailure(FailureOCRResponseInvalid, nil), false, "invalid", "ocr_failed", "0"},
		{"blocked", mediaFailure(FailureOCRContentBlocked, nil), false, "blocked", "ocr_failed", "0"},
		{"auth", mediaFailure(FailureOCRAuthFailed, errors.New("raw provider body")), false, "auth", "ocr_failed", "0"},
		{"empty", nil, true, "success", "ocr_empty", "1"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			data := makeTestPNG(t, 2, 2)
			lease := ocrLease("content-secret.png", MIMEPNG, int64(len(data)))
			provider := &fakeOCRProvider{fn: func(context.Context, OCRPageInput) (OCRPageResult, error) {
				if test.failure != nil {
					return OCRPageResult{}, test.failure
				}
				if test.empty {
					return OCRPageResult{Text: "   ", PageCount: 1, FinishReason: "stop"}, nil
				}
				return OCRPageResult{Text: "ok", PageCount: 1, FinishReason: "stop"}, nil
			}}
			queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) { return []JobLease{lease}, nil }}
			metrics := observability.NewOCRMetrics()
			worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{OCRMetrics: metrics}, nil)
			if _, err := worker.ProcessBatch(context.Background()); err != nil {
				t.Fatal(err)
			}
			body := ocrMetricsExposition(t, metrics)
			assertOCRMetricLines(t, body,
				`alulum_knowledge_ocr_jobs_total{result="failed"} 1`,
				`alulum_knowledge_ocr_requests_total{result="`+test.wantResult+`"} 1`,
				`alulum_knowledge_ocr_pages_total{result="`+test.wantPages+`"} 1`,
				"alulum_knowledge_ocr_billed_pages_total "+test.wantBilled,
				"alulum_knowledge_ocr_inflight_requests 0",
			)
			for _, forbidden := range []string{"secret raw timeout", "Bearer test-key", "raw provider body", "content-secret.png"} {
				if strings.Contains(body, forbidden) {
					t.Fatalf("metrics leaked %q:\n%s", forbidden, body)
				}
			}
		})
	}
}

func TestOCRWorkerMetricsTracksInflightDuringProviderCall(t *testing.T) {
	data := makeTestPNG(t, 2, 2)
	lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &fakeOCRProvider{fn: func(context.Context, OCRPageInput) (OCRPageResult, error) {
		close(started)
		<-release
		return OCRPageResult{Text: "ok", PageCount: 1, FinishReason: "stop"}, nil
	}}
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) { return []JobLease{lease}, nil }}
	metrics := observability.NewOCRMetrics()
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{OCRMetrics: metrics}, nil)
	done := make(chan error, 1)
	go func() {
		_, err := worker.ProcessBatch(context.Background())
		done <- err
	}()
	<-started
	body := ocrMetricsExposition(t, metrics)
	if !strings.Contains(body, "alulum_knowledge_ocr_inflight_requests 1\n") {
		t.Fatalf("inflight gauge not 1 during provider call:\n%s", body)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	body = ocrMetricsExposition(t, metrics)
	assertOCRMetricLines(t, body,
		"alulum_knowledge_ocr_inflight_requests 0",
		`alulum_knowledge_ocr_jobs_total{result="succeeded"} 1`,
	)
}

func TestOCRWorkerMetricsRecordCancellationAndQueueSampling(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		data := makeTestPNG(t, 2, 2)
		lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
		queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) { return []JobLease{lease}, nil }}
		metrics := observability.NewOCRMetrics()
		worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, &fakeOCRProvider{}, nil, mediaPolicy(true), OCRWorkerOptions{OCRMetrics: metrics}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := worker.ProcessBatch(ctx); err != nil {
			t.Fatal(err)
		}
		body := ocrMetricsExposition(t, metrics)
		assertOCRMetricLines(t, body,
			`alulum_knowledge_ocr_jobs_total{result="cancelled"} 1`,
			"alulum_knowledge_ocr_job_duration_seconds_count 1",
		)
	})

	t.Run("queue sampling", func(t *testing.T) {
		queue := &samplingQueue{
			fakeQueue: &fakeQueue{},
			state:     OCRQueueState{Depth: 5, MaxAge: 2 * time.Minute},
		}
		metrics := observability.NewOCRMetrics()
		worker := ocrTestWorker(t, queue, &fakeObjects{}, &fakeOCRProvider{}, nil, mediaPolicy(true), OCRWorkerOptions{OCRMetrics: metrics}, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		body := ocrMetricsExposition(t, metrics)
		assertOCRMetricLines(t, body,
			"alulum_knowledge_ocr_queue_depth 5",
			"alulum_knowledge_ocr_queue_age_seconds 120",
		)
	})
}

type samplingQueue struct {
	*fakeQueue
	state OCRQueueState
	err   error
}

func (q *samplingQueue) SampleOCRQueue(context.Context, time.Time) (OCRQueueState, error) {
	return q.state, q.err
}

func TestOCRWorkerRunRecordsTrackerCyclesAndErrors(t *testing.T) {
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("knowledge-ocr-worker", true)
	calls := 0
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("database temporarily unavailable")
		}
		return nil, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{}, &fakeOCRProvider{}, nil, mediaPolicy(true), OCRWorkerOptions{Metrics: tracker}, nil)
	runUntilCycles(t, tracker, 2, worker.Run)

	state := tracker.State()
	if !state.Enabled || state.Cycles < 2 || state.Errors < 1 || state.LastSuccess.IsZero() {
		t.Fatalf("unexpected OCR worker metrics state: %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, line := range []string{
		`alulum_worker_enabled{worker="knowledge-ocr-worker"} 1`,
		`alulum_worker_last_success_timestamp_seconds{worker="knowledge-ocr-worker"}`,
		`alulum_worker_cycles_total{worker="knowledge-ocr-worker"}`,
		`alulum_worker_errors_total{worker="knowledge-ocr-worker"}`,
	} {
		if !strings.Contains(body, line) {
			t.Fatalf("worker metrics missing %q:\n%s", line, body)
		}
	}
	if strings.Contains(body, "database temporarily unavailable") {
		t.Fatalf("metrics leaked raw error:\n%s", body)
	}
}
