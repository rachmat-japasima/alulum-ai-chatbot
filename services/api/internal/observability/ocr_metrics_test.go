package observability

import (
	"bytes"
	"math"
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
	metrics.RecordRequest("tier_mismatch", time.Second)
	metrics.RecordRequest("cost_limit", time.Second)
	metrics.AddBilledPages(4)
	metrics.RecordTokens(1800, 200, 180)
	metrics.RecordEnergy(420)
	metrics.RecordEstimatedCost(1_189_500)
	metrics.RecordEstimatedCost(1_092_000)
	metrics.RecordUncertain(500_000_000)
	metrics.RecordTierMismatch()
	metrics.SetCostCapUSD("100")
	metrics.SetCostCapExceeded(true)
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
		`alulum_knowledge_ocr_requests_total{result="tier_mismatch"} 1`,
		`alulum_knowledge_ocr_requests_total{result="cost_limit"} 1`,
		"alulum_knowledge_ocr_job_duration_seconds_count 3",
		"alulum_knowledge_ocr_request_duration_seconds_count 9",
		"alulum_knowledge_ocr_billed_pages_total 4",
		"alulum_knowledge_ocr_inflight_requests 1",
		"alulum_knowledge_ocr_queue_age_seconds 90",
		"alulum_knowledge_ocr_queue_depth 7",
		`alulum_knowledge_ocr_tokens_total{direction="input"} 1800`,
		`alulum_knowledge_ocr_tokens_total{direction="cached_input"} 200`,
		`alulum_knowledge_ocr_tokens_total{direction="output"} 180`,
		"alulum_knowledge_ocr_energy_joules_total 420",
		"alulum_knowledge_ocr_estimated_cost_usd_total 0.00022815",
		"alulum_knowledge_ocr_uncertain_requests_total 1",
		"alulum_knowledge_ocr_tier_mismatch_total 1",
		"alulum_knowledge_ocr_cost_cap_usd 100",
		"alulum_knowledge_ocr_cost_cap_exceeded 1",
		"alulum_knowledge_ocr_uncertain_cost_usd 0.05",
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
	metrics.RecordTokens(0, 0, 0)
	metrics.RecordEnergy(-1)
	metrics.RecordEnergy(math.NaN())
	metrics.RecordEstimatedCost(0)
	metrics.RecordUncertain(-1)
	metrics.SetCostCapUSD("not-a-number")
	metrics.SetCostCapUSD("NaN")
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
	allowed := map[string]bool{"result": true, "le": true, "worker": true, "direction": true}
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
	metrics.RecordTokens(1, 1, 1)
	metrics.RecordEnergy(1)
	metrics.RecordEstimatedCost(1)
	metrics.RecordUncertain(1)
	metrics.RecordTierMismatch()
	metrics.SetCostCapUSD("1")
	metrics.SetCostCapExceeded(true)
	metrics.BeginRequest()
	metrics.EndRequest()
	metrics.SetQueue(1, time.Second)
	if metrics.Samples() != nil {
		t.Fatal("nil OCRMetrics returned samples")
	}
}
