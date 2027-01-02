package observability

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OCRMetrics is the aggregate scrape surface for the OCR worker. Label values
// are fixed allowlists; unknown values are ignored so no document, filename,
// content, or provider error can become a label or series.
type OCRMetrics struct {
	mu                sync.Mutex
	jobs              map[string]uint64
	pages             map[string]uint64
	requests          map[string]uint64
	tokens            map[string]uint64
	billedPages       uint64
	inflight          int64
	queueAgeSeconds   float64
	queueDepth        int
	energyJoules      float64
	estimatedCostUSD  float64
	uncertainRequests uint64
	tierMismatch      uint64
	costCapUSD        float64
	costCapExceeded   bool
	uncertainCostUSD  float64
	jobDuration       histogram
	reqDuration       histogram
}

var (
	ocrJobResults      = []string{"succeeded", "failed", "cancelled"}
	ocrPageResults     = []string{"embedded", "ocr_succeeded", "ocr_empty", "ocr_failed"}
	ocrRequestResults  = []string{"success", "timeout", "rate_limited", "upstream", "invalid", "blocked", "auth", "tier_mismatch", "cost_limit"}
	ocrTokenDirections = []string{"input", "cached_input", "output"}
	ocrJobBuckets      = []float64{0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600}
	ocrRequestBuckets  = []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30}
)

func NewOCRMetrics() *OCRMetrics {
	return &OCRMetrics{
		jobs:        allowlist(ocrJobResults),
		pages:       allowlist(ocrPageResults),
		requests:    allowlist(ocrRequestResults),
		tokens:      allowlist(ocrTokenDirections),
		jobDuration: newHistogram(ocrJobBuckets),
		reqDuration: newHistogram(ocrRequestBuckets),
	}
}

func allowlist(values []string) map[string]uint64 {
	m := make(map[string]uint64, len(values))
	for _, value := range values {
		m[value] = 0
	}
	return m
}

type histogram struct {
	bounds []float64
	counts []uint64
	sum    float64
	count  uint64
}

func newHistogram(bounds []float64) histogram {
	return histogram{bounds: bounds, counts: make([]uint64, len(bounds))}
}

func (h *histogram) observe(value float64) {
	if value < 0 {
		value = 0
	}
	h.sum += value
	h.count++
	for i, bound := range h.bounds {
		if value <= bound {
			h.counts[i]++
			return
		}
	}
}

func (h *histogram) appendSamples(dst []Sample, name string) []Sample {
	var cumulative uint64
	for i, bound := range h.bounds {
		cumulative += h.counts[i]
		dst = append(dst, Sample{
			Name:   name + "_bucket",
			Labels: []Label{{Name: "le", Value: strconv.FormatFloat(bound, 'g', -1, 64)}},
			Value:  float64(cumulative),
		})
	}
	dst = append(dst,
		Sample{Name: name + "_bucket", Labels: []Label{{Name: "le", Value: "+Inf"}}, Value: float64(h.count)},
		Sample{Name: name + "_sum", Value: h.sum},
		Sample{Name: name + "_count", Value: float64(h.count)},
	)
	return dst
}

func (m *OCRMetrics) RecordJob(result string, duration time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[result]; !ok {
		return
	}
	m.jobs[result]++
	m.jobDuration.observe(duration.Seconds())
}

func (m *OCRMetrics) RecordPages(result string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.pages[result]; !ok {
		return
	}
	m.pages[result] += uint64(count)
}

func (m *OCRMetrics) RecordRequest(result string, duration time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.requests[result]; !ok {
		return
	}
	m.requests[result]++
	m.reqDuration.observe(duration.Seconds())
}

func (m *OCRMetrics) AddBilledPages(count int) {
	if m == nil || count <= 0 {
		return
	}
	m.mu.Lock()
	m.billedPages += uint64(count)
	m.mu.Unlock()
}

func (m *OCRMetrics) RecordTokens(input, cached, output int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if input > 0 {
		m.tokens["input"] += uint64(input)
	}
	if cached > 0 {
		m.tokens["cached_input"] += uint64(cached)
	}
	if output > 0 {
		m.tokens["output"] += uint64(output)
	}
}

func (m *OCRMetrics) RecordEnergy(joules float64) {
	if m == nil || math.IsNaN(joules) || math.IsInf(joules, 0) || joules < 0 {
		return
	}
	m.mu.Lock()
	m.energyJoules += joules
	m.mu.Unlock()
}

func (m *OCRMetrics) RecordEstimatedCost(usdUnits int64) {
	if m == nil || usdUnits <= 0 {
		return
	}
	m.mu.Lock()
	m.estimatedCostUSD += float64(usdUnits) / 1e10
	m.mu.Unlock()
}

func (m *OCRMetrics) RecordUncertain(usdUnits int64) {
	if m == nil {
		return
	}
	if usdUnits < 0 {
		usdUnits = 0
	}
	m.mu.Lock()
	m.uncertainRequests++
	m.uncertainCostUSD += float64(usdUnits) / 1e10
	m.mu.Unlock()
}

func (m *OCRMetrics) RecordTierMismatch() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.tierMismatch++
	m.mu.Unlock()
}

func (m *OCRMetrics) SetCostCapUSD(usd string) {
	if m == nil {
		return
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(usd), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return
	}
	m.mu.Lock()
	m.costCapUSD = value
	m.mu.Unlock()
}

func (m *OCRMetrics) SetCostCapExceeded(exceeded bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.costCapExceeded = exceeded
	m.mu.Unlock()
}

func (m *OCRMetrics) BeginRequest() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.inflight++
	m.mu.Unlock()
}

func (m *OCRMetrics) EndRequest() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.inflight > 0 {
		m.inflight--
	}
	m.mu.Unlock()
}

func (m *OCRMetrics) SetQueue(depth int, maxAge time.Duration) {
	if m == nil {
		return
	}
	if depth < 0 {
		depth = 0
	}
	if maxAge < 0 {
		maxAge = 0
	}
	m.mu.Lock()
	m.queueDepth = depth
	m.queueAgeSeconds = maxAge.Seconds()
	m.mu.Unlock()
}

func (m *OCRMetrics) Samples() []Sample {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	samples := make([]Sample, 0, 32)
	for _, result := range ocrJobResults {
		samples = append(samples, Sample{
			Name: "alulum_knowledge_ocr_jobs_total", Labels: []Label{{Name: "result", Value: result}},
			Value: float64(m.jobs[result]),
		})
	}
	samples = m.jobDuration.appendSamples(samples, "alulum_knowledge_ocr_job_duration_seconds")
	for _, result := range ocrPageResults {
		samples = append(samples, Sample{
			Name: "alulum_knowledge_ocr_pages_total", Labels: []Label{{Name: "result", Value: result}},
			Value: float64(m.pages[result]),
		})
	}
	for _, result := range ocrRequestResults {
		samples = append(samples, Sample{
			Name: "alulum_knowledge_ocr_requests_total", Labels: []Label{{Name: "result", Value: result}},
			Value: float64(m.requests[result]),
		})
	}
	samples = m.reqDuration.appendSamples(samples, "alulum_knowledge_ocr_request_duration_seconds")
	samples = append(samples,
		Sample{Name: "alulum_knowledge_ocr_billed_pages_total", Value: float64(m.billedPages)},
		Sample{Name: "alulum_knowledge_ocr_inflight_requests", Value: float64(m.inflight)},
		Sample{Name: "alulum_knowledge_ocr_queue_age_seconds", Value: m.queueAgeSeconds},
		Sample{Name: "alulum_knowledge_ocr_queue_depth", Value: float64(m.queueDepth)},
	)
	for _, direction := range ocrTokenDirections {
		samples = append(samples, Sample{
			Name: "alulum_knowledge_ocr_tokens_total", Labels: []Label{{Name: "direction", Value: direction}},
			Value: float64(m.tokens[direction]),
		})
	}
	capExceeded := 0.0
	if m.costCapExceeded {
		capExceeded = 1
	}
	samples = append(samples,
		Sample{Name: "alulum_knowledge_ocr_energy_joules_total", Value: m.energyJoules},
		Sample{Name: "alulum_knowledge_ocr_estimated_cost_usd_total", Value: m.estimatedCostUSD},
		Sample{Name: "alulum_knowledge_ocr_uncertain_requests_total", Value: float64(m.uncertainRequests)},
		Sample{Name: "alulum_knowledge_ocr_tier_mismatch_total", Value: float64(m.tierMismatch)},
		Sample{Name: "alulum_knowledge_ocr_cost_cap_usd", Value: m.costCapUSD},
		Sample{Name: "alulum_knowledge_ocr_cost_cap_exceeded", Value: capExceeded},
		Sample{Name: "alulum_knowledge_ocr_uncertain_cost_usd", Value: m.uncertainCostUSD},
	)
	return samples
}
