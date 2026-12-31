package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

func TestMetricsEndpointExposesApprovedFamiliesAndWorkerTracker(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		metrics, ocrMetrics, tracker := newOCRWorkerMetrics(config.KnowledgeOCRWorkerConfig{OCREnabled: enabled})
		server, err := observability.StartMetricsServer("127.0.0.1:0", metricsGather(metrics, ocrMetrics), nil)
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
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = server.Shutdown(ctx)
		cancel()
		if err != nil || response.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("metrics response status=%d len=%d err=%v", response.StatusCode, len(body), err)
		}
		text := string(body)
		for _, family := range []string{
			"alulum_knowledge_ocr_jobs_total",
			"alulum_knowledge_ocr_job_duration_seconds_bucket",
			"alulum_knowledge_ocr_job_duration_seconds_sum",
			"alulum_knowledge_ocr_job_duration_seconds_count",
			"alulum_knowledge_ocr_pages_total",
			"alulum_knowledge_ocr_requests_total",
			"alulum_knowledge_ocr_request_duration_seconds_bucket",
			"alulum_knowledge_ocr_request_duration_seconds_sum",
			"alulum_knowledge_ocr_request_duration_seconds_count",
			"alulum_knowledge_ocr_billed_pages_total",
			"alulum_knowledge_ocr_inflight_requests",
			"alulum_knowledge_ocr_queue_age_seconds",
			"alulum_knowledge_ocr_queue_depth",
			`alulum_worker_cycles_total{worker="knowledge-ocr-worker"}`,
		} {
			if !strings.Contains(text, family) {
				t.Fatalf("metrics missing %q:\n%s", family, text)
			}
		}
		wantEnabled := "0"
		if enabled {
			wantEnabled = "1"
		}
		if tracker.State().Enabled != enabled {
			t.Fatalf("tracker state = %+v", tracker.State())
		}
		if !strings.Contains(text, `alulum_worker_enabled{worker="knowledge-ocr-worker"} `+wantEnabled) {
			t.Fatalf("worker enabled metric should be %s:\n%s", wantEnabled, text)
		}
	}
}
