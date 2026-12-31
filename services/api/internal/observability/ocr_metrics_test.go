package observability

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestOCRMetricsExposeBoundedFamiliesAndUpdate(t *testing.T) {
	metrics := NewOCRMetrics()
	metrics.RecordJob("succeeded", 1500*time.Millisecond)
	metrics.RecordJob("failed", 2*time.Second)
	metrics.RecordJob("cancelled", 0)
	metrics.RecordPages("embedded", 3)
	metrics.RecordPages("ocr_succeeded", 2)
	metrics.RecordPages("ocr_empty", 1)
	metrics.RecordPages("ocr_failed", 1)
	metrics.RecordRequest("success", 100*time.Millisecond)
	metrics.RecordRequest("timeout", 30*time.Second)
	metrics.RecordRequest("rate_limited", time.Second)
	metrics.RecordRequest("upstream", time.Second)
	metrics.RecordRequest("invalid", time.Second)
	metrics.RecordRequest("blocked", time.Second)
	metrics.RecordRequest("auth", time.Second)
	metrics.AddBilledPages(4)
	metrics.BeginRequest()
	metrics.SetQueue(7, 90*time.Second)

	var out bytes.Buffer
	if err := WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, line := range []string{
		`alulum_knowledge_ocr_jobs_total{result="succeeded"} 1`,
		`alulum_knowledge_ocr_jobs_total{result="failed"} 1`,
		`alulum_knowledge_ocr_jobs_total{result="cancelled"} 1`,
		`alulum_knowledge_ocr_pages_total{result="embedded"} 3`,
		`alulum_knowledge_ocr_pages_total{result="ocr_succeeded"} 2`,
		`alulum_knowledge_ocr_pages_total{result="ocr_empty"} 1`,
		`alulum_knowledge_ocr_pages_total{result="ocr_failed"} 1`,
		`alulum_knowledge_ocr_requests_total{result="success"} 1`,
		`alulum_knowledge_ocr_requests_total{result="timeout"} 1`,
		`alulum_knowledge_ocr_requests_total{result="rate_limited"} 1`,
		`alulum_knowledge_ocr_requests_total{result="upstream"} 1`,
		`alulum_knowledge_ocr_requests_total{result="invalid"} 1`,
		`alulum_knowledge_ocr_requests_total{result="blocked"} 1`,
		`alulum_knowledge_ocr_requests_total{result="auth"} 1`,
		"alulum_knowledge_ocr_job_duration_seconds_count 3",
		"alulum_knowledge_ocr_request_duration_seconds_count 7",
		"alulum_knowledge_ocr_billed_pages_total 4",
		"alulum_knowledge_ocr_inflight_requests 1",
		"alulum_knowledge_ocr_queue_age_seconds 90",
		"alulum_knowledge_ocr_queue_depth 7",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("metrics missing %q:\n%s", line, body)
		}
	}
	metrics.EndRequest()
	metrics.EndRequest()
	metrics.SetQueue(-1, -time.Second)
	out.Reset()
	if err := WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "alulum_knowledge_ocr_inflight_requests 0\n") {
		t.Fatalf("inflight did not reset:\n%s", out.String())
	}
}

func TestOCRMetricsIgnoreUnknownLabelsAndLeakNoContent(t *testing.T) {
	metrics := NewOCRMetrics()
	metrics.RecordJob("filename-secret.png", time.Second)
	metrics.RecordPages("document-123", 2)
	metrics.RecordRequest("Bearer test-key", time.Second)
	metrics.AddBilledPages(-3)
	var out bytes.Buffer
	if err := WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, forbidden := range []string{"filename-secret", "document-123", "test-key", "Bearer"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("metrics leaked %q:\n%s", forbidden, body)
		}
	}
	allowed := map[string]bool{"result": true, "le": true, "worker": true}
	for _, sample := range metrics.Samples() {
		for _, label := range sample.Labels {
			if !allowed[label.Name] {
				t.Fatalf("unexpected label %q on %s", label.Name, sample.Name)
			}
		}
	}
}

func TestOCRMetricsNilSafe(t *testing.T) {
	var metrics *OCRMetrics
	metrics.RecordJob("succeeded", time.Second)
	metrics.RecordPages("embedded", 1)
	metrics.RecordRequest("success", time.Second)
	metrics.AddBilledPages(1)
	metrics.BeginRequest()
	metrics.EndRequest()
	metrics.SetQueue(1, time.Second)
	if metrics.Samples() != nil {
		t.Fatal("nil OCRMetrics returned samples")
	}
}
