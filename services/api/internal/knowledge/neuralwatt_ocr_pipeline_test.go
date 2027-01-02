package knowledge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

// ---- §5.1 metadata validator matrix ---------------------------------------

func TestValidateExtractionOCRConditionalContract(t *testing.T) {
	cached := int64(0)
	cost := 0.0
	energy := 0.0
	validDeepSeek := &ExtractionOCR{
		Provider: OCRProviderDeepSeek, Purpose: OCRProviderPurpose, Attempts: 1, SucceededPages: 1,
		InputTokens: 10, OutputTokens: 5,
	}
	if err := ValidateExtractionOCR(nil); err != nil {
		t.Fatalf("nil ocr rejected: %v", err)
	}
	if err := ValidateExtractionOCR(validDeepSeek); err != nil {
		t.Fatalf("valid deepseek rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ExtractionOCR){
		"model":          func(o *ExtractionOCR) { o.Model = OCRModelDeepSeekV41FlashFlex },
		"service_tier":   func(o *ExtractionOCR) { o.ServiceTier = OCRServiceTierFlex35 },
		"cached":         func(o *ExtractionOCR) { o.CachedInputTokens = &cached },
		"energy":         func(o *ExtractionOCR) { o.EnergyJoules = &energy },
		"estimated_cost": func(o *ExtractionOCR) { o.EstimatedCostUSD = &cost },
	} {
		t.Run("deepseek rejects "+name, func(t *testing.T) {
			ocr := *validDeepSeek
			mutate(&ocr)
			if err := ValidateExtractionOCR(&ocr); err == nil {
				t.Fatal("deepseek new field accepted")
			}
		})
	}

	validNeuralwatt := func() *ExtractionOCR {
		return &ExtractionOCR{
			Provider: OCRProviderNameNeuralwatt, Purpose: OCRProviderPurpose,
			Attempts: 2, SucceededPages: 2, InputTokens: 1000, OutputTokens: 100,
			Model: OCRModelDeepSeekV41FlashFlex, ServiceTier: OCRServiceTierFlex35,
			CachedInputTokens: nwInt64(200), EstimatedCostUSD: nwFloat(0.000228),
		}
	}
	if err := ValidateExtractionOCR(validNeuralwatt()); err != nil {
		t.Fatalf("valid neuralwatt rejected: %v", err)
	}
	withEnergy := validNeuralwatt()
	withEnergy.EnergyJoules = nwFloat(120)
	if err := ValidateExtractionOCR(withEnergy); err != nil {
		t.Fatalf("neuralwatt with energy rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ExtractionOCR){
		"unknown provider":     func(o *ExtractionOCR) { o.Provider = "future-v9" },
		"wrong purpose":        func(o *ExtractionOCR) { o.Purpose = "rich_layout_recognition" },
		"missing model":        func(o *ExtractionOCR) { o.Model = "" },
		"speed model":          func(o *ExtractionOCR) { o.Model = "deepseek-v4.1-flash-flex-speed" },
		"missing tier":         func(o *ExtractionOCR) { o.ServiceTier = "" },
		"flex-50 tier":         func(o *ExtractionOCR) { o.ServiceTier = "flex-50" },
		"missing cached":       func(o *ExtractionOCR) { o.CachedInputTokens = nil },
		"cached over input":    func(o *ExtractionOCR) { o.CachedInputTokens = nwInt64(1001) },
		"cached negative":      func(o *ExtractionOCR) { o.CachedInputTokens = nwInt64(-1) },
		"missing cost":         func(o *ExtractionOCR) { o.EstimatedCostUSD = nil },
		"negative cost":        func(o *ExtractionOCR) { o.EstimatedCostUSD = nwFloat(-0.1) },
		"cost over bound":      func(o *ExtractionOCR) { o.EstimatedCostUSD = nwFloat(1_000_000.1) },
		"cost NaN":             func(o *ExtractionOCR) { o.EstimatedCostUSD = nwFloat(math.NaN()) },
		"cost Inf":             func(o *ExtractionOCR) { o.EstimatedCostUSD = nwFloat(math.Inf(1)) },
		"energy over bound":    func(o *ExtractionOCR) { o.EnergyJoules = nwFloat(1_000_001) },
		"energy negative":      func(o *ExtractionOCR) { o.EnergyJoules = nwFloat(-1) },
		"energy NaN":           func(o *ExtractionOCR) { o.EnergyJoules = nwFloat(math.NaN()) },
		"attempts below pages": func(o *ExtractionOCR) { o.Attempts = 1 },
		"attempts over 3x":     func(o *ExtractionOCR) { o.Attempts = 7 },
		"attempts over 150":    func(o *ExtractionOCR) { o.Attempts = 151; o.SucceededPages = 50 },
		"pages over 50":        func(o *ExtractionOCR) { o.Attempts = 51; o.SucceededPages = 51 },
		"tokens negative":      func(o *ExtractionOCR) { o.InputTokens = -1 },
		"tokens over bound":    func(o *ExtractionOCR) { o.InputTokens = 500_000_001 },
	} {
		t.Run("neuralwatt rejects "+name, func(t *testing.T) {
			ocr := validNeuralwatt()
			mutate(ocr)
			if err := ValidateExtractionOCR(ocr); err == nil {
				t.Fatalf("invalid neuralwatt accepted: %+v", ocr)
			}
		})
	}
}

func TestNeuralwattMetadataSerializationKeepsProviderShapes(t *testing.T) {
	deepseek := ExtractionMetadata{OCR: &ExtractionOCR{
		Provider: OCRProviderDeepSeek, Purpose: OCRProviderPurpose, Attempts: 1, SucceededPages: 1,
		InputTokens: 12, OutputTokens: 7,
	}}
	raw, err := json.Marshal(deepseek.OCR)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	exact := []string{"provider", "purpose", "attempts", "succeeded_pages", "input_tokens", "output_tokens"}
	if len(decoded) != len(exact) {
		t.Fatalf("deepseek metadata keys = %v", decoded)
	}
	for _, key := range exact {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("deepseek metadata missing %q: %s", key, raw)
		}
	}
	for _, forbidden := range []string{"model", "service_tier", "cached_input_tokens", "energy_joules", "estimated_cost_usd"} {
		if strings.Contains(string(raw), `"`+forbidden+`"`) {
			t.Fatalf("deepseek metadata leaked new key %q: %s", forbidden, raw)
		}
	}

	neuralwatt := ExtractionMetadata{OCR: &ExtractionOCR{
		Provider: OCRProviderNameNeuralwatt, Purpose: OCRProviderPurpose, Attempts: 3, SucceededPages: 2,
		InputTokens: 1800, OutputTokens: 180, Model: OCRModelDeepSeekV41FlashFlex,
		ServiceTier: OCRServiceTierFlex35, CachedInputTokens: nwInt64(200), EstimatedCostUSD: nwFloat(0.000228),
	}}
	if err := ValidateExtractionOCR(neuralwatt.OCR); err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(neuralwatt.OCR)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"provider": true, "purpose": true, "attempts": true, "succeeded_pages": true,
		"input_tokens": true, "output_tokens": true, "model": true, "service_tier": true,
		"cached_input_tokens": true, "energy_joules": true, "estimated_cost_usd": true,
	}
	for key := range decoded {
		if !allowed[key] {
			t.Fatalf("neuralwatt unexpected key %q in %s", key, raw)
		}
	}
	if string(decoded["estimated_cost_usd"]) == "null" {
		t.Fatalf("estimated_cost_usd serialized as null: %s", raw)
	}
	if _, ok := decoded["energy_joules"]; ok {
		t.Fatalf("unmeasured energy should be omitted by omitempty: %s", raw)
	}
}

// ---- deterministic provider vectors through the PDF/image pipeline --------

func TestNeuralwattVectorAMixedPDFWorker(t *testing.T) {
	var page3Calls atomic.Int32
	var hits atomic.Int32
	page2Data := base64.StdEncoding.EncodeToString([]byte("rendered-page-2"))
	page3Data := base64.StdEncoding.EncodeToString([]byte("rendered-page-3"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), page2Data):
			resp := nwDefaultResponse("Hasil halaman dua")
			resp.Usage = &nwTestUsage{
				PromptTokens: nwInt64(1000), CompletionTokens: nwInt64(100),
				PromptTokensDetails: &struct {
					CachedTokens *int64 `json:"cached_tokens,omitempty"`
				}{CachedTokens: nwInt64(200)},
			}
			resp.Energy = &nwTestEnergy{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(300)}
			writeNWSuccess(w, resp)
		case strings.Contains(string(body), page3Data):
			if page3Calls.Add(1) == 1 {
				writeNWResponse(w, http.Header{}, http.StatusTooManyRequests,
					`{"error":{"code":"rate_limit_exceeded","retryable":true}}`)
				return
			}
			resp := nwDefaultResponse("Hasil halaman tiga")
			resp.Usage = &nwTestUsage{PromptTokens: nwInt64(800), CompletionTokens: nwInt64(80)}
			resp.Energy = &nwTestEnergy{MeasurementAvailable: nwBool(false)}
			writeNWSuccess(w, resp)
		default:
			t.Errorf("unexpected request body: %s", body)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	provider, sleeps, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
	data := []byte("%PDF-1.7\nsynthetic\n")
	lease := ocrLease("source.pdf", MIMEPDF, int64(len(data)))
	tools := &fakePDFTools{
		info:  PDFInfo{Pages: 3},
		texts: map[int]string{1: usablePageText + " halaman satu"},
		renderFn: func(page int) ([]byte, error) {
			return []byte(fmt.Sprintf("rendered-page-%d", page)), nil
		},
	}
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	policy := mediaPolicy(true)
	policy.OCRPageTimeout = time.Minute
	policy.OCRJobTimeout = time.Minute
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, tools, policy, OCRWorkerOptions{Concurrency: 1}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.failInputs) != 0 || len(queue.completeInputs) != 1 {
		t.Fatalf("fail=%+v complete=%d", queue.failInputs, len(queue.completeInputs))
	}
	completed := queue.completeInputs[0]
	if !strings.HasPrefix(completed.Text, "[Halaman 1]\n") ||
		!strings.Contains(completed.Text, "[Halaman 2]\nHasil halaman dua") ||
		!strings.Contains(completed.Text, "[Halaman 3]\nHasil halaman tiga") {
		t.Fatalf("assembled text = %q", completed.Text)
	}
	media := completed.Metadata.Media
	if media == nil || media.PageCount != 3 || media.EmbeddedTextPages != 1 || media.OCRPages != 2 || media.OCREmptyPages != 0 {
		t.Fatalf("media = %+v", media)
	}
	ocr := completed.Metadata.OCR
	if ocr == nil || ocr.Provider != OCRProviderNameNeuralwatt || ocr.Purpose != OCRProviderPurpose ||
		ocr.Attempts != 3 || ocr.SucceededPages != 2 || ocr.InputTokens != 1800 || ocr.OutputTokens != 180 ||
		ocr.Model != OCRModelDeepSeekV41FlashFlex || ocr.ServiceTier != OCRServiceTierFlex35 ||
		ocr.CachedInputTokens == nil || *ocr.CachedInputTokens != 200 ||
		ocr.EstimatedCostUSD == nil || *ocr.EstimatedCostUSD != 0.000228 ||
		ocr.EnergyJoules != nil {
		t.Fatalf("ocr metadata = %+v", ocr)
	}
	if err := ValidateExtractionOCR(ocr); err != nil {
		t.Fatalf("metadata invalid: %v", err)
	}
	if hits.Load() != 3 || page3Calls.Load() != 2 || len(*sleeps) != 1 {
		t.Fatalf("hits=%d page3=%d sleeps=%v", hits.Load(), page3Calls.Load(), *sleeps)
	}

	rows := ledger.snapshot()
	if len(rows) != 3 {
		t.Fatalf("ledger rows = %d, want 3 (no embedded page row)", len(rows))
	}
	seenIDs := map[string]bool{}
	byPage := map[int][]*ledgerTestRow{}
	for _, row := range rows {
		if seenIDs[row.attemptID.String()] {
			t.Fatalf("duplicate attempt id %s", row.attemptID)
		}
		seenIDs[row.attemptID.String()] = true
		if row.reserve.JobID != lease.JobID || row.reserve.VersionID != lease.VersionID {
			t.Fatalf("reserve scope = %+v, want job=%s version=%s", row.reserve, lease.JobID, lease.VersionID)
		}
		if row.reserve.PageIndex == 1 {
			t.Fatal("embedded page 1 produced a ledger row")
		}
		if row.state != "finalized" || row.finalize == nil {
			t.Fatalf("row = %+v", row)
		}
		byPage[row.reserve.PageIndex] = append(byPage[row.reserve.PageIndex], row)
	}
	if len(byPage[2]) != 1 || len(byPage[3]) != 2 {
		t.Fatalf("rows by page = %d/%d", len(byPage[2]), len(byPage[3]))
	}
	p2 := byPage[2][0].finalize
	if p2.Outcome != "success" || p2.EstimatedCostUSD != 1_189_500 || p2.CostBasis != "token_ceiling" ||
		p2.InputTokens != 1000 || p2.CachedInputTokens != 200 || p2.OutputTokens != 100 ||
		p2.EnergyJoules == nil || *p2.EnergyJoules != 300 || p2.TierMismatch {
		t.Fatalf("page2 finalize = %+v", p2)
	}
	p3a := byPage[3][0].finalize
	p3b := byPage[3][1].finalize
	if p3a.Outcome != "rate_limited" || p3a.EstimatedCostUSD != 0 || p3a.CostBasis != "rejected" ||
		p3b.Outcome != "success" || p3b.EstimatedCostUSD != 1_092_000 || p3b.CostBasis != "token_ceiling_unmeasured" ||
		p3b.InputTokens != 800 || p3b.CachedInputTokens != 0 || p3b.OutputTokens != 80 || p3b.EnergyJoules != nil {
		t.Fatalf("page3 finalizes = %+v / %+v", p3a, p3b)
	}
	if len(ledger.auditSnapshot()) != 0 {
		t.Fatalf("audit rows = %+v", ledger.auditSnapshot())
	}
	if metrics.inputTokens != 1800 || metrics.cachedTokens != 200 || metrics.outputTokens != 180 ||
		metrics.energyJoules != 300 || metrics.estimatedCostUnits != 2_281_500 ||
		metrics.tierMismatch != 0 || metrics.uncertainReqs != 0 || metrics.capUSD != "100" {
		t.Fatalf("metrics = %+v", metrics)
	}
}

func TestNeuralwattVectorBTextOnlyPDFZeroCallsAndNullOCR(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("provider must not be called for embedded-text pages")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
	data := []byte("%PDF-1.7\nsynthetic\n")
	lease := ocrLease("source.pdf", MIMEPDF, int64(len(data)))
	tools := &fakePDFTools{info: PDFInfo{Pages: 2}, texts: map[int]string{
		1: usablePageText + " satu", 2: usablePageText + " dua",
	}}
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, tools, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.failInputs) != 0 || len(queue.completeInputs) != 1 {
		t.Fatalf("fail=%+v complete=%d", queue.failInputs, len(queue.completeInputs))
	}
	completed := queue.completeInputs[0]
	if completed.Metadata.OCR != nil {
		t.Fatalf("text-only PDF ocr = %+v, want null", completed.Metadata.OCR)
	}
	media := completed.Metadata.Media
	if media == nil || media.PageCount != 2 || media.EmbeddedTextPages != 2 || media.OCRPages != 0 || media.OCREmptyPages != 0 {
		t.Fatalf("media = %+v", media)
	}
	if len(ledger.snapshot()) != 0 || len(ledger.auditSnapshot()) != 0 {
		t.Fatalf("text-only PDF touched ledger: rows=%d audits=%d", len(ledger.snapshot()), len(ledger.auditSnapshot()))
	}
}

func TestNeuralwattVectorCImageEnergyMeasured(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		resp := nwDefaultResponse("Isi gambar sintetis")
		resp.Usage = &nwTestUsage{PromptTokens: nwInt64(500), CompletionTokens: nwInt64(50)}
		resp.Energy = &nwTestEnergy{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(120)}
		writeNWSuccess(w, resp)
	}))
	defer server.Close()
	provider, _, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
	data := makeTestPNG(t, 2, 2)
	lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.failInputs) != 0 || len(queue.completeInputs) != 1 {
		t.Fatalf("fail=%+v complete=%d", queue.failInputs, len(queue.completeInputs))
	}
	completed := queue.completeInputs[0]
	ocr := completed.Metadata.OCR
	if ocr == nil || ocr.Provider != OCRProviderNameNeuralwatt || ocr.Attempts != 1 || ocr.SucceededPages != 1 ||
		ocr.InputTokens != 500 || ocr.OutputTokens != 50 || ocr.CachedInputTokens == nil || *ocr.CachedInputTokens != 0 ||
		ocr.EstimatedCostUSD == nil || *ocr.EstimatedCostUSD != 0.000068 ||
		ocr.EnergyJoules == nil || *ocr.EnergyJoules != 120 {
		t.Fatalf("ocr metadata = %+v", ocr)
	}
	media := completed.Metadata.Media
	if media == nil || media.Kind != "image" || media.PageCount != 1 || media.OCRPages != 1 {
		t.Fatalf("media = %+v", media)
	}
	rows := ledger.snapshot()
	if len(rows) != 1 || rows[0].attemptID == (uuid.UUID{}) || rows[0].state != "finalized" ||
		rows[0].finalize.Outcome != "success" || rows[0].finalize.EstimatedCostUSD != 682_500 ||
		rows[0].finalize.EnergyJoules == nil || *rows[0].finalize.EnergyJoules != 120 {
		t.Fatalf("rows = %+v", rows)
	}
	if metrics.estimatedCostUnits != 682_500 || metrics.energyJoules != 120 ||
		metrics.inputTokens != 500 || metrics.outputTokens != 50 {
		t.Fatalf("metrics = %+v", metrics)
	}
}

func TestNeuralwattVectorDAmbiguousFailureUncertainAndReprocessAttemptID(t *testing.T) {
	var calls atomic.Int32
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, req.Body)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	provider, _, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
		cfg.PageTimeout = 15 * time.Millisecond
		cfg.HTTPClient = &http.Client{Transport: transport}
	})
	data := makeTestPNG(t, 2, 2)
	lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.completeInputs) != 0 || len(queue.failInputs) != 1 {
		t.Fatalf("complete=%d fail=%+v", len(queue.completeInputs), queue.failInputs)
	}
	if queue.failInputs[0].FailureCode != FailureOCRTimeout || queue.failInputs[0].Retryable {
		t.Fatalf("fail = %+v", queue.failInputs[0])
	}
	if calls.Load() != 1 {
		t.Fatalf("ambiguous timeout retried: calls=%d", calls.Load())
	}
	rows := ledger.snapshot()
	if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "timeout" ||
		rows[0].finalize.EstimatedCostUSD != rows[0].finalize.ReservedCostUSD ||
		rows[0].finalize.EstimatedCostUSD <= 0 {
		t.Fatalf("rows = %+v", rows)
	}
	oldAttemptID := rows[0].attemptID
	oldSnapshot := *rows[0].finalize

	// Simulated manual reprocess runs a fresh job through the same provider;
	// it must create a new unique attempt ID and never rewrite the old row.
	secondLease := lease
	secondLease.JobID = uuid.New()
	secondLease.VersionID = uuid.New()
	transport2 := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, req.Body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     nwHeaders(OCRServiceTierFlex35),
			Body:       io.NopCloser(strings.NewReader(mustMarshalNW(nwDefaultResponse("Setelah diproses ulang")))),
		}, nil
	})
	provider2, _, _, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
		cfg.HTTPClient = &http.Client{Transport: transport2}
		cfg.Ledger = ledger
	})
	_ = provider2
	queue2 := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{secondLease}, nil
	}}
	worker2 := ocrTestWorker(t, queue2, &fakeObjects{data: data}, provider2, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker2.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue2.completeInputs) != 1 {
		t.Fatalf("reprocess complete=%d fail=%+v", len(queue2.completeInputs), queue2.failInputs)
	}
	rows = ledger.snapshot()
	if len(rows) != 2 {
		t.Fatalf("ledger rows = %d, want 2", len(rows))
	}
	if rows[0].attemptID != oldAttemptID || rows[0].state != "uncertain" || *rows[0].finalize != oldSnapshot {
		t.Fatalf("old uncertain row mutated: %+v", rows[0])
	}
	if rows[1].attemptID == oldAttemptID || rows[1].reserve.JobID != secondLease.JobID ||
		rows[1].finalize.Outcome != "success" {
		t.Fatalf("reprocess row = %+v", rows[1])
	}
}

func mustMarshalNW(body nwTestResponse) string {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func TestNeuralwattVectorETierMismatchWorker(t *testing.T) {
	hits := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.ReadAll(r.Body)
		resp := nwDefaultResponse("Teks rahasia yang tidak boleh disimpan")
		headers := nwHeaders(OCRServiceTierFlex10)
		writeNWResponse(w, headers, http.StatusOK, mustMarshalNW(resp))
	}))
	defer server.Close()
	provider, _, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
	data := makeTestPNG(t, 2, 2)
	lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.completeInputs) != 0 || len(queue.failInputs) != 1 {
		t.Fatalf("complete=%d fail=%+v", len(queue.completeInputs), queue.failInputs)
	}
	if queue.failInputs[0].FailureCode != FailureOCRTierMismatch || queue.failInputs[0].Retryable {
		t.Fatalf("fail = %+v", queue.failInputs[0])
	}
	if hits.Load() != 1 {
		t.Fatalf("tier mismatch retried: hits=%d", hits.Load())
	}
	rows := ledger.snapshot()
	if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "tier_mismatch" ||
		!rows[0].finalize.TierMismatch || rows[0].finalize.CostBasis != "standard_worst_case" ||
		rows[0].finalize.EstimatedCostUSD != provider.standardWorstUnits {
		t.Fatalf("rows = %+v", rows)
	}
	if metrics.tierMismatch != 1 || metrics.uncertainReqs != 1 {
		t.Fatalf("metrics = %+v", metrics)
	}
}

func TestNeuralwattEmptyCleanupPDFVsImageSemantics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		resp := nwDefaultResponse("```text\n<｜quad｜>   \n```")
		writeNWSuccess(w, resp)
	}))
	defer server.Close()

	t.Run("pdf empty page warning counted", func(t *testing.T) {
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		data := []byte("%PDF-1.7\nsynthetic\n")
		lease := ocrLease("source.pdf", MIMEPDF, int64(len(data)))
		tools := &fakePDFTools{info: PDFInfo{Pages: 2}, texts: map[int]string{
			1: usablePageText + " halaman satu", 2: "",
		}}
		queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
			return []JobLease{lease}, nil
		}}
		worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, tools, mediaPolicy(true), OCRWorkerOptions{}, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(queue.failInputs) != 0 || len(queue.completeInputs) != 1 {
			t.Fatalf("fail=%+v complete=%d", queue.failInputs, len(queue.completeInputs))
		}
		completed := queue.completeInputs[0]
		if completed.Metadata.Media == nil || completed.Metadata.Media.OCRPages != 1 ||
			completed.Metadata.Media.OCREmptyPages != 1 || completed.Metadata.Media.EmbeddedTextPages != 1 {
			t.Fatalf("media = %+v", completed.Metadata.Media)
		}
		if completed.Metadata.OCR == nil || completed.Metadata.OCR.SucceededPages != 1 || completed.Metadata.OCR.Attempts != 1 {
			t.Fatalf("ocr = %+v", completed.Metadata.OCR)
		}
		if len(completed.Warnings) != 1 || completed.Warnings[0].Code != "OCR_EMPTY_PAGE" {
			t.Fatalf("warnings = %+v", completed.Warnings)
		}
		if len(ledger.snapshot()) != 1 || ledger.snapshot()[0].finalize.Outcome != "success" {
			t.Fatalf("ledger = %+v", ledger.snapshot())
		}
	})

	t.Run("image empty result is extract empty", func(t *testing.T) {
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		data := makeTestPNG(t, 2, 2)
		lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
		queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
			return []JobLease{lease}, nil
		}}
		worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(queue.completeInputs) != 0 || len(queue.failInputs) != 1 ||
			queue.failInputs[0].FailureCode != FailureExtractEmpty || queue.failInputs[0].Retryable {
			t.Fatalf("fail=%+v complete=%d", queue.failInputs, len(queue.completeInputs))
		}
		if len(ledger.snapshot()) != 1 || ledger.snapshot()[0].finalize.Outcome != "success" {
			t.Fatalf("ledger = %+v", ledger.snapshot())
		}
	})
}

func TestNeuralwattWorkerProviderConsistencyAndCleanupBeforeNormalize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		resp := nwDefaultResponse("```text\r\nBaris satu  \r\n\r\n\r\n\r\n<｜ref｜>Baris dua<｜/ref｜>\r\n```")
		writeNWSuccess(w, resp)
	}))
	defer server.Close()
	provider, _, _, _ := newTestNeuralwattProvider(t, server.URL, nil)
	data := makeTestPNG(t, 2, 2)
	lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.completeInputs) != 1 {
		t.Fatalf("complete=%d fail=%+v", len(queue.completeInputs), queue.failInputs)
	}
	got := queue.completeInputs[0].Text
	want := "Baris satu\n\n\nBaris dua"
	if got != want {
		t.Fatalf("cleaned text = %q, want %q", got, want)
	}
	if strings.Contains(got, "```") || strings.Contains(got, "\r") || strings.Contains(got, "<｜") {
		t.Fatalf("cleanup markers remain: %q", got)
	}
}

func TestNeuralwattWorkerDefaultsConcurrencyAndTimeoutPolicy(t *testing.T) {
	provider := NewDisabledOCRProvider(OCRProviderNameNeuralwatt, OCRModelDeepSeekV41FlashFlex, OCRServiceTierFlex35, 6*time.Minute)
	queue := &fakeQueue{}
	policy := mediaPolicy(true)
	policy.OCRPageTimeout = 0
	policy.OCRJobTimeout = 0
	worker := ocrTestWorker(t, queue, &fakeObjects{}, provider, nil, policy, OCRWorkerOptions{}, nil)
	if worker.options.Concurrency != DefaultOCRNeuralwattConcurrency {
		t.Fatalf("Neuralwatt default concurrency = %d, want %d", worker.options.Concurrency, DefaultOCRNeuralwattConcurrency)
	}
	if worker.policy.OCRPageTimeout != 6*time.Minute || worker.policy.OCRJobTimeout != DefaultOCRNeuralwattJob {
		t.Fatalf("Neuralwatt policy timeouts = %v/%v", worker.policy.OCRPageTimeout, worker.policy.OCRJobTimeout)
	}
	if _, err := NewOCRWorker(queue, &fakeObjects{}, provider, nil, mediaPolicy(true), OCRWorkerOptions{
		Owner: "ocr-worker-test", Lease: time.Minute, Interval: time.Millisecond, Concurrency: 5,
	}, nil); err == nil {
		t.Fatal("concurrency above max 4 accepted")
	}

	t.Run("deepseek defaults unchanged", func(t *testing.T) {
		deepseekQueue := &fakeQueue{}
		deepseekWorker := ocrTestWorker(t, deepseekQueue, &fakeObjects{}, &fakeOCRProvider{}, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
		if deepseekWorker.options.Concurrency != DefaultOCRWorkerConcurrency ||
			deepseekWorker.policy.OCRPageTimeout != DefaultOCRPageTimeout ||
			deepseekWorker.policy.OCRJobTimeout != DefaultOCRJobTimeout {
			t.Fatalf("DeepSeek defaults changed: concurrency=%d timeouts=%v/%v",
				deepseekWorker.options.Concurrency, deepseekWorker.policy.OCRPageTimeout, deepseekWorker.policy.OCRJobTimeout)
		}
	})
}

func TestNeuralwattAggregateRejectsCrossPageIdentityMismatch(t *testing.T) {
	base := pageOCRResult{
		page: 2, text: "halaman dua", attempts: 1,
		provider: OCRProviderNameNeuralwatt, model: OCRModelDeepSeekV41FlashFlex,
		serviceTier:    OCRServiceTierFlex35,
		energyMeasured: true, energyJoules: nwFloat(10),
	}
	cases := []struct {
		name   string
		mutate func(*pageOCRResult)
	}{
		{"provider", func(r *pageOCRResult) {
			r.provider = OCRProviderDeepSeek
			r.model, r.serviceTier = "", ""
		}},
		{"model", func(r *pageOCRResult) {
			r.model = "deepseek-v4.1-flash-flex-speed"
		}},
		{"tier", func(r *pageOCRResult) {
			r.serviceTier = OCRServiceTierFlex10
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var aggregate ocrPageAggregate
			if err := aggregate.add(base); err != nil {
				t.Fatalf("first page rejected: %v", err)
			}
			second := base
			second.page = 3
			tc.mutate(&second)
			err := aggregate.add(second)
			if code, ok := FailureCodeOf(err); !ok || code != FailureOCRResponseInvalid {
				t.Fatalf("mismatch err = %v, want %s", err, FailureOCRResponseInvalid)
			}
		})
	}
}

func TestNeuralwattVectorFDeepSeekRegressionSixFieldsNoCost(t *testing.T) {
	hits := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/tools/ocr" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, successOCRJSON("Hasil DeepSeek sintetis", "stop"))
	}))
	defer server.Close()

	provider, err := NewDeepSeekOCRProvider(OCRProviderConfig{
		BaseURL: server.URL, APIKey: "test-key", Environment: "test",
		PageTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("%PDF-1.7\nsynthetic\n")
	lease := ocrLease("source.pdf", MIMEPDF, int64(len(data)))
	tools := &fakePDFTools{
		info:  PDFInfo{Pages: 2},
		texts: map[int]string{1: usablePageText + " halaman satu"},
		// Page 2 has no embedded text and is rendered/OCR'd by DeepSeek.
	}
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	policy := mediaPolicy(true)
	policy.OCRPageTimeout = DefaultOCRPageTimeout
	policy.OCRJobTimeout = DefaultOCRJobTimeout
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, tools, policy, OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 || len(queue.failInputs) != 0 || len(queue.completeInputs) != 1 {
		t.Fatalf("hits=%d fail=%+v complete=%d", hits.Load(), queue.failInputs, len(queue.completeInputs))
	}
	completed := queue.completeInputs[0]
	ocr := completed.Metadata.OCR
	if ocr == nil || ocr.Provider != OCRProviderDeepSeek || ocr.Purpose != OCRProviderPurpose ||
		ocr.Attempts != 1 || ocr.SucceededPages != 1 || ocr.InputTokens != 12 || ocr.OutputTokens != 7 ||
		ocr.Model != "" || ocr.ServiceTier != "" || ocr.CachedInputTokens != nil ||
		ocr.EnergyJoules != nil || ocr.EstimatedCostUSD != nil {
		t.Fatalf("deepseek ocr metadata = %+v", ocr)
	}
	if err := ValidateExtractionOCR(ocr); err != nil {
		t.Fatalf("deepseek metadata invalid: %v", err)
	}
	media := completed.Metadata.Media
	if media == nil || media.PageCount != 2 || media.EmbeddedTextPages != 1 ||
		media.OCRPages != 1 || media.OCREmptyPages != 0 {
		t.Fatalf("media = %+v", media)
	}
	raw, err := json.Marshal(ocr)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	keys := []string{"provider", "purpose", "attempts", "succeeded_pages", "input_tokens", "output_tokens"}
	if len(fields) != len(keys) {
		t.Fatalf("deepseek metadata keys = %v, want exactly %v", fields, keys)
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			t.Fatalf("deepseek metadata missing %q: %s", key, raw)
		}
	}
	for _, forbidden := range []string{"model", "service_tier", "cached_input_tokens", "energy_joules", "estimated_cost_usd"} {
		if _, ok := fields[forbidden]; ok {
			t.Fatalf("deepseek metadata leaked %q: %s", forbidden, raw)
		}
	}
}

func TestNeuralwattFailedJobRetainsPartialLedgerAndNoSuccessMetadata(t *testing.T) {
	page2Data := base64.StdEncoding.EncodeToString([]byte("rendered-page-2"))
	page3Data := base64.StdEncoding.EncodeToString([]byte("rendered-page-3"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), page2Data):
			resp := nwDefaultResponse("Halaman dua berhasil")
			resp.Usage = &nwTestUsage{PromptTokens: nwInt64(500), CompletionTokens: nwInt64(50)}
			writeNWSuccess(w, resp)
		case strings.Contains(string(body), page3Data):
			writeNWResponse(w, http.Header{}, http.StatusUnauthorized,
				`{"error":{"code":"invalid_api_key","message":"authentication failed"}}`)
		default:
			t.Errorf("unexpected request body: %s", body)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
	data := []byte("%PDF-1.7\nsynthetic\n")
	lease := ocrLease("source.pdf", MIMEPDF, int64(len(data)))
	tools := &fakePDFTools{
		info:  PDFInfo{Pages: 3},
		texts: map[int]string{1: usablePageText + " halaman satu"},
		renderFn: func(page int) ([]byte, error) {
			return []byte(fmt.Sprintf("rendered-page-%d", page)), nil
		},
	}
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	policy := mediaPolicy(true)
	policy.OCRPageTimeout = time.Minute
	policy.OCRJobTimeout = time.Minute
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, tools, policy, OCRWorkerOptions{Concurrency: 1}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.completeInputs) != 0 || len(queue.failInputs) != 1 {
		t.Fatalf("complete=%d fail=%+v", len(queue.completeInputs), queue.failInputs)
	}
	if queue.failInputs[0].FailureCode != FailureOCRAuthFailed || queue.failInputs[0].Retryable {
		t.Fatalf("failed job = %+v", queue.failInputs[0])
	}
	rows := ledger.snapshot()
	if len(rows) != 2 {
		t.Fatalf("ledger rows = %d, want 2 (page 2 success + page 3 auth failure)", len(rows))
	}
	byPage := map[int]*ledgerTestRow{}
	for _, row := range rows {
		if row.reserve.PageIndex == 1 {
			t.Fatal("embedded page 1 produced a ledger row")
		}
		byPage[row.reserve.PageIndex] = row
	}
	page2 := byPage[2]
	if page2 == nil || page2.state != "finalized" || page2.finalize == nil ||
		page2.finalize.Outcome != "success" || page2.finalize.EstimatedCostUSD <= 0 {
		t.Fatalf("page2 ledger row = %+v", page2)
	}
	page3 := byPage[3]
	if page3 == nil || page3.state != "finalized" || page3.finalize == nil ||
		page3.finalize.Outcome != "auth_failed" || page3.finalize.EstimatedCostUSD != 0 ||
		page3.finalize.CostBasis != "rejected" {
		t.Fatalf("page3 ledger row = %+v", page3)
	}
}

func TestNeuralwattWorkerPreProviderCostLimitAuditAndZeroCalls(t *testing.T) {
	hits := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeNWSuccess(w, nwDefaultResponse("must not be called"))
	}))
	defer server.Close()

	costLedger := &recordingOCRLedger{reserveErr: ErrOCRCostLimit}
	provider, _, _, metrics := newTestNeuralwattProvider(t, server.URL, func(cfg *NeuralwattOCRProviderConfig) {
		cfg.Ledger = costLedger
	})
	data := makeTestPNG(t, 2, 2)
	lease := ocrLease("source.png", MIMEPNG, int64(len(data)))
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := ocrTestWorker(t, queue, &fakeObjects{data: data}, provider, nil, mediaPolicy(true), OCRWorkerOptions{}, nil)
	if _, err := worker.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(queue.completeInputs) != 0 || len(queue.failInputs) != 1 {
		t.Fatalf("complete=%d fail=%+v", len(queue.completeInputs), queue.failInputs)
	}
	if queue.failInputs[0].FailureCode != FailureOCRCostLimit || queue.failInputs[0].Retryable {
		t.Fatalf("failed job = %+v", queue.failInputs[0])
	}
	if hits.Load() != 0 {
		t.Fatalf("provider called despite cost limit: hits=%d", hits.Load())
	}
	if rows := costLedger.snapshot(); len(rows) != 0 {
		t.Fatalf("attempt rows = %+v, want none", rows)
	}
	audits := costLedger.auditSnapshot()
	if len(audits) != 1 {
		t.Fatalf("audit rows = %+v, want one cost_limit row", audits)
	}
	audit := audits[0]
	if audit.JobID != lease.JobID || audit.VersionID != lease.VersionID || audit.PageIndex != 1 ||
		audit.Provider != OCRProviderNameNeuralwatt || audit.Model != OCRModelDeepSeekV41FlashFlex ||
		audit.ServiceTier != OCRServiceTierFlex35 {
		t.Fatalf("cost limit audit = %+v", audit)
	}
	if !metrics.capExceeded || metrics.uncertainReqs != 0 {
		t.Fatalf("metrics = %+v", metrics)
	}
}
