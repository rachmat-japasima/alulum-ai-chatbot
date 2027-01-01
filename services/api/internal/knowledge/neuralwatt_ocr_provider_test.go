package knowledge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

// ---- fake ledger / metrics sinks ------------------------------------------

type ledgerTestRow struct {
	attemptID uuid.UUID
	reserve   OCRLedgerReserve
	state     string
	finalize  *OCRLedgerFinalize
	finalized bool
}

type recordingOCRLedger struct {
	mu          sync.Mutex
	rows        []*ledgerTestRow
	audits      []OCRLedgerAudit
	reserveErr  error
	finalizeErr error
	auditErr    error
}

var _ OCRLedger = (*recordingOCRLedger)(nil)

func (l *recordingOCRLedger) ReserveAttempt(_ context.Context, reserve OCRLedgerReserve) (OCRLedgerReservation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.reserveErr != nil {
		return OCRLedgerReservation{}, l.reserveErr
	}
	id := uuid.New()
	l.rows = append(l.rows, &ledgerTestRow{attemptID: id, reserve: reserve, state: "reserved"})
	return OCRLedgerReservation{AttemptID: id}, nil
}

func (l *recordingOCRLedger) FinalizeAttempt(_ context.Context, fin OCRLedgerFinalize) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.finalizeErr != nil {
		return l.finalizeErr
	}
	for _, row := range l.rows {
		if row.attemptID == fin.AttemptID {
			if row.state != "reserved" {
				return errors.New("already finalized")
			}
			copied := fin
			row.finalize = &copied
			row.state = fin.State
			row.finalized = true
			return nil
		}
	}
	return errors.New("unknown attempt")
}

func (l *recordingOCRLedger) RecordCostLimit(_ context.Context, audit OCRLedgerAudit) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.auditErr != nil {
		return l.auditErr
	}
	l.audits = append(l.audits, audit)
	return nil
}

func (l *recordingOCRLedger) snapshot() []*ledgerTestRow {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]*ledgerTestRow, len(l.rows))
	copy(out, l.rows)
	return out
}

func (l *recordingOCRLedger) auditSnapshot() []OCRLedgerAudit {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]OCRLedgerAudit, len(l.audits))
	copy(out, l.audits)
	return out
}

type recordingOCRMetrics struct {
	mu                 sync.Mutex
	inputTokens        int64
	cachedTokens       int64
	outputTokens       int64
	energyJoules       float64
	estimatedCostUnits int64
	uncertainCostUnits int64
	tierMismatch       int
	capUSD             string
	capExceeded        bool
	uncertainReqs      int
}

func (m *recordingOCRMetrics) RecordTokens(input, cached, output int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inputTokens += input
	m.cachedTokens += cached
	m.outputTokens += output
}
func (m *recordingOCRMetrics) RecordEnergy(joules float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.energyJoules += joules
}
func (m *recordingOCRMetrics) RecordEstimatedCost(usdUnits int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.estimatedCostUnits += usdUnits
}
func (m *recordingOCRMetrics) RecordUncertain(usdUnits int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uncertainReqs++
	m.uncertainCostUnits += usdUnits
}
func (m *recordingOCRMetrics) RecordTierMismatch() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tierMismatch++
}
func (m *recordingOCRMetrics) SetCostCapUSD(usd string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.capUSD = usd
}
func (m *recordingOCRMetrics) SetCostCapExceeded(exceeded bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.capExceeded = exceeded
}

// ---- provider test helpers ------------------------------------------------

func neuralwattTestRateCard() OCRRateCard {
	return OCRRateCard{
		InputUSDPerMillion:       "0.15",
		CachedInputUSDPerMillion: "0.015",
		OutputUSDPerMillion:      "0.60",
		EnergyUSDPerKWh:          "10",
		FlexMultiplier:           "0.65",
		MonthlyCostCapUSD:        "100",
		PageCostReservationUSD:   "0.0001",
	}
}

func newTestNeuralwattProvider(t *testing.T, baseURL string, mutate func(*NeuralwattOCRProviderConfig)) (*NeuralwattOCRProvider, *[]time.Duration, *recordingOCRLedger, *recordingOCRMetrics) {
	t.Helper()
	sleeps := []time.Duration{}
	ledger := &recordingOCRLedger{}
	metrics := &recordingOCRMetrics{}
	cfg := NeuralwattOCRProviderConfig{
		BaseURL: baseURL, APIKey: "test-key", Environment: "test",
		ServiceTier: OCRServiceTierFlex35, PageTimeout: 5 * time.Second,
		MaxResponseBytes: DefaultOCRMaxResponseBytes, MaxOutputTokens: DefaultOCRMaxOutputTokens,
		InlineImageMaxBytes: DefaultOCRInlineImageMaxBytes, MaxRequestBytes: NeuralwattOCRMaxRequestBytes,
		RateCard: neuralwattTestRateCard(), Ledger: ledger, Metrics: metrics,
		Sleep: func(ctx context.Context, delay time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			sleeps = append(sleeps, delay)
			return nil
		},
		Jitter: func(d time.Duration) time.Duration { return d },
		Now:    func() time.Time { return time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC) },
	}
	if mutate != nil {
		mutate(&cfg)
	}
	provider, err := NewNeuralwattOCRProvider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return provider, &sleeps, ledger, metrics
}

func neuralwattInput() OCRPageInput {
	return OCRPageInput{Data: []byte("synthetic-image-bytes"), Format: "png", Filename: "source.png", PageIndex: 2}
}

type nwTestUsage struct {
	PromptTokens        *int64 `json:"prompt_tokens"`
	CompletionTokens    *int64 `json:"completion_tokens"`
	TotalTokens         *int64 `json:"total_tokens,omitempty"`
	PromptTokensDetails *struct {
		CachedTokens *int64 `json:"cached_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`
}

type nwTestEnergy struct {
	MeasurementAvailable *bool    `json:"measurement_available,omitempty"`
	EnergyJoules         *float64 `json:"energy_joules,omitempty"`
	EnergyKWh            *float64 `json:"energy_kwh,omitempty"`
}

type nwTestMessage struct {
	Role    string           `json:"role"`
	Content *json.RawMessage `json:"content"`
}

type nwTestChoice struct {
	Index        *int          `json:"index,omitempty"`
	Message      nwTestMessage `json:"message"`
	FinishReason *string       `json:"finish_reason"`
}

type nwTestResponse struct {
	Model       string         `json:"model"`
	ServiceTier string         `json:"service_tier"`
	Choices     []nwTestChoice `json:"choices"`
	Usage       *nwTestUsage   `json:"usage,omitempty"`
	Energy      *nwTestEnergy  `json:"energy,omitempty"`
}

func nwInt(v int) *int           { return &v }
func nwInt64(v int64) *int64     { return &v }
func nwFloat(v float64) *float64 { return &v }
func nwBool(v bool) *bool        { return &v }
func nwString(v string) *string  { return &v }
func nwRawJSON(v string) *json.RawMessage {
	raw := json.RawMessage(v)
	return &raw
}

func nwDefaultResponse(text string) nwTestResponse {
	total := int64(19)
	return nwTestResponse{
		Model:       NeuralwattOCRModelAlias,
		ServiceTier: "flex",
		Choices: []nwTestChoice{{
			Index:        nwInt(0),
			Message:      nwTestMessage{Role: "assistant", Content: nwRawJSON(mustJSONString(text))},
			FinishReason: nwString("stop"),
		}},
		Usage: &nwTestUsage{
			PromptTokens:     nwInt64(12),
			CompletionTokens: nwInt64(7),
			TotalTokens:      &total,
		},
	}
}

func mustJSONString(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func nwHeaders(serviceTier string) http.Header {
	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	headers.Set("X-NW-Service-Tier", "flex")
	headers.Set("X-NW-Flex-Tier", serviceTier)
	headers.Set("X-NW-Resolved-Model", "deepseek-v4.1-flash-flex-resolved")
	return headers
}

func writeNWResponse(w http.ResponseWriter, headers http.Header, status int, body string) {
	for key, values := range headers {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func writeNWSuccess(w http.ResponseWriter, body nwTestResponse) {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	writeNWResponse(w, nwHeaders(OCRServiceTierFlex35), http.StatusOK, string(raw))
}

func TestNeuralwattOCRProviderSendsExactChatRequestAndRecordsAttempt(t *testing.T) {
	var hits atomic.Int32
	var gotMethod, gotPath, gotAuth, gotContentType, gotAccept string
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		gotAccept = r.Header.Get("Accept")
		gotBody, _ = io.ReadAll(r.Body)

		resp := nwDefaultResponse("Hasil OCR sintetis")
		resp.Usage.PromptTokens = nwInt64(500)
		resp.Usage.CompletionTokens = nwInt64(50)
		resp.Usage.TotalTokens = nwInt64(550)
		resp.Energy = &nwTestEnergy{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(120)}
		writeNWSuccess(w, resp)
	}))
	defer server.Close()

	provider, sleeps, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
	ctx := withOCRJobScope(context.Background(), uuid.New(), uuid.New())
	result, err := provider.RecognizePage(ctx, neuralwattInput())
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 || len(*sleeps) != 0 {
		t.Fatalf("hits=%d sleeps=%v", hits.Load(), *sleeps)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/chat/completions" {
		t.Fatalf("method=%q path=%q", gotMethod, gotPath)
	}
	if gotAuth != "Bearer test-key" || gotContentType != "application/json" || gotAccept != "application/json" {
		t.Fatalf("headers auth=%q content-type=%q accept=%q", gotAuth, gotContentType, gotAccept)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(gotBody, &raw); err != nil {
		t.Fatal(err)
	}
	expectedKeys := []string{"model", "service_tier", "messages", "reasoning_effort", "temperature", "max_tokens", "stream"}
	if len(raw) != len(expectedKeys) {
		t.Fatalf("request keys = %v", raw)
	}
	for _, key := range expectedKeys {
		if _, ok := raw[key]; !ok {
			t.Fatalf("request missing key %q: %s", key, gotBody)
		}
	}
	var decoded struct {
		Model           string `json:"model"`
		ServiceTier     string `json:"service_tier"`
		ReasoningEffort string `json:"reasoning_effort"`
		Temperature     int    `json:"temperature"`
		MaxTokens       int    `json:"max_tokens"`
		Stream          bool   `json:"stream"`
		Messages        []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Model != NeuralwattOCRModelAlias || decoded.ServiceTier != OCRServiceTierFlex35 ||
		decoded.ReasoningEffort != "none" || decoded.Temperature != 0 || decoded.MaxTokens != DefaultOCRMaxOutputTokens || decoded.Stream {
		t.Fatalf("request envelope = %+v", decoded)
	}
	if len(decoded.Messages) != 2 || decoded.Messages[0].Role != "system" || decoded.Messages[1].Role != "user" {
		t.Fatalf("messages = %+v", decoded.Messages)
	}
	messageParts := decoded.Messages[1].Content
	for _, forbiddenKey := range []string{`"tools"`, `"file"`, `"document"`, `"video"`} {
		if bytes.Contains(messageParts, []byte(forbiddenKey)) {
			t.Fatalf("user message contains forbidden part %q: %s", forbiddenKey, messageParts)
		}
	}
	var systemText string
	if err := json.Unmarshal(decoded.Messages[0].Content, &systemText); err != nil || systemText != NeuralwattOCRSystemPromptV1 {
		t.Fatalf("system prompt = %q err=%v", systemText, err)
	}
	var userParts []map[string]json.RawMessage
	if err := json.Unmarshal(decoded.Messages[1].Content, &userParts); err != nil || len(userParts) != 2 {
		t.Fatalf("user content = %s err=%v", decoded.Messages[1].Content, err)
	}
	var textPart struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(decoded.Messages[1].Content, &[]json.RawMessage{}); err == nil {
		// decode parts individually below
	}
	partsRaw := []json.RawMessage{}
	if err := json.Unmarshal(decoded.Messages[1].Content, &partsRaw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(partsRaw[0], &textPart); err != nil || textPart.Type != "text" || textPart.Text != NeuralwattOCRUserInstruction {
		t.Fatalf("text part = %+v err=%v", textPart, err)
	}
	var imagePart struct {
		Type     string `json:"type"`
		ImageURL struct {
			URL    string `json:"url"`
			Detail string `json:"detail"`
		} `json:"image_url"`
	}
	if err := json.Unmarshal(partsRaw[1], &imagePart); err != nil || imagePart.Type != "image_url" ||
		imagePart.ImageURL.Detail != "high" || imagePart.ImageURL.URL != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(neuralwattInput().Data) {
		t.Fatalf("image part = %+v err=%v", imagePart, err)
	}

	if result.Text != "Hasil OCR sintetis" || result.PageCount != 1 || result.FinishReason != "stop" ||
		result.InputTokens != 500 || result.OutputTokens != 50 || result.TotalTokens != 550 ||
		result.CachedInputTokens != 0 || result.Attempts != 1 ||
		result.Provider != OCRProviderNameNeuralwatt || result.Model != NeuralwattOCRModelAlias ||
		result.ServiceTier != OCRServiceTierFlex35 || result.PromptVersion != NeuralwattOCRPromptVersion ||
		result.ResolvedModel != "deepseek-v4.1-flash-flex-resolved" ||
		result.EnergyJoules == nil || *result.EnergyJoules != 120 || !result.EnergyMeasured ||
		result.EstimatedCostUSD == nil || *result.EstimatedCostUSD != 0.00006825 || result.EstimatedCostUSDScaled != 682500 {
		t.Fatalf("result = %+v", result)
	}

	rows := ledger.snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	row := rows[0]
	if row.reserve.PageIndex != 2 || row.reserve.Provider != OCRProviderNameNeuralwatt ||
		row.reserve.Model != NeuralwattOCRModelAlias || row.reserve.ServiceTier != OCRServiceTierFlex35 ||
		row.state != "finalized" || row.finalize == nil || row.finalize.Outcome != "success" ||
		row.finalize.EstimatedCostUSD != 682500 || row.finalize.CostBasis != "token_ceiling" ||
		row.finalize.InputTokens != 500 || row.finalize.OutputTokens != 50 ||
		row.finalize.EnergyJoules == nil || *row.finalize.EnergyJoules != 120 ||
		row.finalize.ResolvedModel != "deepseek-v4.1-flash-flex-resolved" {
		t.Fatalf("row = %+v finalize=%+v", row.reserve, row.finalize)
	}
	if metrics.capUSD != "100" || metrics.inputTokens != 500 || metrics.outputTokens != 50 ||
		metrics.energyJoules != 120 || metrics.estimatedCostUnits != 682500 || metrics.tierMismatch != 0 {
		t.Fatalf("metrics = %+v", metrics)
	}
	if len(ledger.auditSnapshot()) != 0 {
		t.Fatal("unexpected cost-limit audit row")
	}
}

func TestNeuralwattOCRProviderRequestBoundsAndFormatSupport(t *testing.T) {
	t.Run("png jpeg webp accepted", func(t *testing.T) {
		provider, _, _, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", nil)
		for _, format := range []string{"png", "pdfpage-png", "jpg", "jpeg", "webp"} {
			body, err := provider.buildRequest(OCRPageInput{Data: []byte("image"), Format: format, Filename: "a"})
			if err != nil {
				t.Fatalf("format %s: %v", format, err)
			}
			if !bytes.Contains(body, []byte("data:image/")) {
				t.Fatalf("format %s body missing data URI", format)
			}
		}
	})
	t.Run("unsupported format and empty input rejected locally", func(t *testing.T) {
		provider, _, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", nil)
		for _, input := range []OCRPageInput{
			{Data: []byte("image"), Format: "gif", Filename: "a.gif"},
			{Data: nil, Format: "png", Filename: "a.png"},
			{Data: []byte("image"), Format: "png", Filename: "  "},
		} {
			_, err := provider.RecognizePage(context.Background(), input)
			if code, ok := FailureCodeOf(err); !ok || code != FailureOCRRequestRejected {
				t.Fatalf("input %+v err=%v", input, err)
			}
		}
		if len(ledger.snapshot()) != 0 || len(ledger.auditSnapshot()) != 0 {
			t.Fatal("local request rejection must not touch ledger")
		}
	})
	t.Run("inline image and request JSON caps reject locally", func(t *testing.T) {
		provider, _, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.InlineImageMaxBytes = 100
			cfg.MaxRequestBytes = 150
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, ok := FailureCodeOf(err); !ok || code != FailureOCRRequestRejected {
			t.Fatalf("err=%v", err)
		}
		if len(ledger.snapshot()) != 0 {
			t.Fatal("oversized request must not reserve an attempt")
		}
	})
	t.Run("20 MiB inline image and 24 MiB request boundaries", func(t *testing.T) {
		provider, _, _, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", nil)
		// base64 grows 4/3; just over 15 MiB raw exceeds 20 MiB data URI.
		if _, err := provider.buildRequest(OCRPageInput{Data: make([]byte, 15*1024*1024+1024), Format: "png", Filename: "big.png"}); err == nil {
			t.Fatal("expected inline image cap rejection")
		}
	})
}

func TestNeuralwattOCRProviderConstructorValidation(t *testing.T) {
	base := func() NeuralwattOCRProviderConfig {
		return NeuralwattOCRProviderConfig{
			BaseURL: "https://api.neuralwatt.com", APIKey: "test-key", Environment: "production",
			ServiceTier: OCRServiceTierFlex35, PageTimeout: 6 * time.Minute,
			RateCard: neuralwattTestRateCard(),
		}
	}
	if provider, err := NewNeuralwattOCRProvider(base()); err != nil || provider == nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	transportProvider, err := NewNeuralwattOCRProvider(base())
	if err != nil {
		t.Fatal(err)
	}
	transport, ok := transportProvider.client.Transport.(*http.Transport)
	if !ok || transport.ResponseHeaderTimeout != 6*time.Minute || transport.TLSHandshakeTimeout != 5*time.Second ||
		transport.TLSClientConfig == nil || transport.TLSClientConfig.MinVersion != 0x0303 || transport.Proxy != nil {
		t.Fatalf("transport = %+v", transport)
	}
	if transportProvider.client.CheckRedirect == nil {
		t.Fatal("redirect policy missing")
	}
	if transport.DialContext == nil {
		t.Fatal("dial timeout missing")
	}

	cases := []struct {
		name   string
		mutate func(*NeuralwattOCRProviderConfig)
		want   string
	}{
		{"missing key", func(c *NeuralwattOCRProviderConfig) { c.APIKey = " " }, "KNOWLEDGE_OCR_API_KEY"},
		{"cross provider base url", func(c *NeuralwattOCRProviderConfig) { c.BaseURL = "https://api.deepseek.com" }, "allowlisted"},
		{"plain http production", func(c *NeuralwattOCRProviderConfig) { c.BaseURL = "http://api.neuralwatt.com" }, "https"},
		{"loopback production", func(c *NeuralwattOCRProviderConfig) { c.BaseURL = "http://127.0.0.1:18081" }, "https"},
		{"base url path", func(c *NeuralwattOCRProviderConfig) { c.BaseURL = "https://api.neuralwatt.com/v1" }, "path"},
		{"base url credentials", func(c *NeuralwattOCRProviderConfig) { c.BaseURL = "https://u:p@api.neuralwatt.com" }, "credentials"},
		{"bad model alias", func(c *NeuralwattOCRProviderConfig) { c.Model = "deepseek-v4.1-flash-flex-speed" }, "KNOWLEDGE_OCR_MODEL"},
		{"unsupported tier", func(c *NeuralwattOCRProviderConfig) { c.ServiceTier = "flex-50" }, "SERVICE_TIER"},
		{"max response over cap", func(c *NeuralwattOCRProviderConfig) { c.MaxResponseBytes = DefaultOCRMaxResponseBytes + 1 }, "MAX_RESPONSE_BYTES"},
		{"max output tokens over cap", func(c *NeuralwattOCRProviderConfig) { c.MaxOutputTokens = LimitOCRMaxOutputTokens + 1 }, "MAX_OUTPUT_TOKENS"},
		{"inline image over cap", func(c *NeuralwattOCRProviderConfig) { c.InlineImageMaxBytes = LimitOCRInlineImageMaxBytes + 1 }, "INLINE_IMAGE_MAX_BYTES"},
		{"request bytes over cap", func(c *NeuralwattOCRProviderConfig) { c.MaxRequestBytes = NeuralwattOCRMaxRequestBytes + 1 }, "request JSON"},
		{"rate multiplier over one", func(c *NeuralwattOCRProviderConfig) { c.RateCard.FlexMultiplier = "1.1" }, "FLEX_MULTIPLIER"},
		{"rate exponent decimal", func(c *NeuralwattOCRProviderConfig) { c.RateCard.InputUSDPerMillion = "1e-2" }, "plain decimal"},
		{"negative rate", func(c *NeuralwattOCRProviderConfig) { c.RateCard.OutputUSDPerMillion = "-1" }, "non-negative"},
		{"zero cap", func(c *NeuralwattOCRProviderConfig) { c.RateCard.MonthlyCostCapUSD = "0" }, "MONTHLY_COST_CAP_USD"},
		{"missing rate", func(c *NeuralwattOCRProviderConfig) { c.RateCard.EnergyUSDPerKWh = "" }, "ENERGY_USD_PER_KWH"},
		{"zero page timeout", func(c *NeuralwattOCRProviderConfig) { c.PageTimeout = -1 }, "PAGE_TIMEOUT"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			cfg := base()
			test.mutate(&cfg)
			_, err := NewNeuralwattOCRProvider(cfg)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
	t.Run("zero page timeout defaults per tier", func(t *testing.T) {
		cfg := base()
		cfg.PageTimeout = 0
		provider, err := NewNeuralwattOCRProvider(cfg)
		if err != nil || provider.PageTimeoutValue() != DefaultOCRNeuralwattFlex35Page {
			t.Fatalf("provider page timeout = %v err=%v", provider.PageTimeoutValue(), err)
		}
		cfg.ServiceTier = OCRServiceTierFlex10
		provider, err = NewNeuralwattOCRProvider(cfg)
		if err != nil || provider.PageTimeoutValue() != DefaultOCRNeuralwattFlex10Page {
			t.Fatalf("flex-10 page timeout = %v err=%v", provider.PageTimeoutValue(), err)
		}
	})
	t.Run("test environment allows loopback http", func(t *testing.T) {
		cfg := base()
		cfg.Environment = "test"
		cfg.BaseURL = "http://127.0.0.1:18081"
		if _, err := NewNeuralwattOCRProvider(cfg); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCleanupNeuralwattOCRText(t *testing.T) {
	valid := []struct {
		name string
		in   string
		want string
	}{
		{"plain text", "Baris pertama\nBaris kedua", "Baris pertama\nBaris kedua"},
		{"crlf and cr normalize", "a\r\nb\rc", "a\nb\nc"},
		{"trailing whitespace and blank collapse", "a   \n\n\n\n b\t \n\n\n", "a\n\n\n b"},
		{"outer ```text fence", "```text\nHalo dunia\n```", "Halo dunia"},
		{"outer ``` fence", "```\nHalo dunia\n```", "Halo dunia"},
		{"outer ~~~txt fence", "~~~txt\nHalo\n~~~", "Halo"},
		{"outer plain fence", "```plain\nHalo\n```", "Halo"},
		{"zero width removal", "Ha\u200blo\u200c\u200d\ufeff", "Halo"},
		{"ref unwrap fullwidth", "A <｜ref｜>catatan<｜/ref｜> B", "A catatan B"},
		{"ref unwrap ascii", "A <|ref|>catatan<|/ref|> B", "A catatan B"},
		{"box drop with coords", "Teks <｜box｜>[[10,20,30,40]]<｜/box｜> lanjut", "Teks  lanjut"},
		{"layout tokens", "<｜quad｜>satu<｜/quad｜><｜det｜><|grounding|>dua", "satudua"},
		{"json text wrapper", `{"text": "Isi OCR"}`, "Isi OCR"},
		{"legitimate angle brackets", "Nilai 2 < 3 dan 5 > 4, gunakan <garis> literal", "Nilai 2 < 3 dan 5 > 4, gunakan <garis> literal"},
	}
	for _, test := range valid {
		t.Run(test.name, func(t *testing.T) {
			got, err := CleanupNeuralwattOCRText(test.in)
			if err != nil || got != test.want {
				t.Fatalf("got %q err=%v, want %q", got, err, test.want)
			}
		})
	}
	// The angle bracket fixture above starts with plain text so it is never a
	// full-document XML wrapper; the wrapper and tag-only cases below fail.
	rejected := []struct {
		name string
		in   string
	}{
		{"invalid utf8", string([]byte{0xff, 0xfe})},
		{"nul control", "a\x00b"},
		{"vertical tab", "a\x0bb"},
		{"del control", "a\x7fb"},
		{"c1 control", "a\u0085b"},
		{"residual fullwidth token", "Teks <｜unknown｜> sisa"},
		{"residual ascii token", "Teks <|unknown|> sisa"},
		{"unclosed fence", "```\nTeks"},
		{"fence wrong info", "```json\nTeks\n```"},
		{"residual closing fence", "Teks\n```"},
		{"json extra key", `{"text":"x","other":"y"}`},
		{"json non-string", `{"text":5}`},
		{"json array", `["x"]`},
		{"json trailing garbage", `{"text":"x"} tail`},
		{"json wrong key", `{"value":"x"}`},
		{"json nested object rejected", `{"text":"{\"value\":1}"}`},
		{"xml wrapper same tags", "<text>Halo</text>"},
		{"xml wrapper different tags", "<wrapper><inner>Halo</inner></wrapper>"},
		{"xml declaration wrapper", "<?xml version=\"1.0\"?><doc>Halo</doc>"},
		{"html div", "<div>Halo</div>"},
		{"html doctype", "<!DOCTYPE html><p>Halo</p>"},
		{"tag-only rejected", "<b>Halo</b>"},
	}
	for _, test := range rejected {
		t.Run(test.name, func(t *testing.T) {
			if got, err := CleanupNeuralwattOCRText(test.in); err == nil {
				t.Fatalf("cleanup accepted %q -> %q", test.in, got)
			}
		})
	}
	t.Run("empty after cleanup", func(t *testing.T) {
		for _, raw := range []string{"", "   \n\n", "<｜quad｜>", `{"text":""}`} {
			got, err := CleanupNeuralwattOCRText(raw)
			if err != nil || got != "" {
				t.Fatalf("raw %q -> got=%q err=%v", raw, got, err)
			}
		}
	})
}

func TestNeuralwattOCRProviderFailureMapping(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		headers     map[string]string
		wantCode    string
		wantHits    int
		wantSleeps  []time.Duration
		wantOutcome string
		wantCost    int64
	}{
		{"400 invalid", 400, `{"error":{"message":"invalid request"}}`, nil, FailureOCRRequestRejected, 1, nil, "request_rejected", 0},
		{"400 content policy", 400, `{"error":{"message":"Content policy violation"}}`, nil, FailureOCRContentBlocked, 1, nil, "content_blocked", 0},
		{"400 internal routing retry exhausted", 400, `{"error":{"code":"internal_routing_error"}}`, nil, FailureOCRUpstream, 3, []time.Duration{time.Second, 4 * time.Second}, "upstream_unavailable", 0},
		{"401 auth", 401, `{}`, nil, FailureOCRAuthFailed, 1, nil, "auth_failed", 0},
		{"402 balance", 402, `{}`, nil, FailureOCRAuthFailed, 1, nil, "auth_failed", 0},
		{"403 forbidden", 403, `{}`, nil, FailureOCRAuthFailed, 1, nil, "auth_failed", 0},
		{"404 model", 404, `{}`, nil, FailureOCRRequestRejected, 1, nil, "request_rejected", 0},
		{"408 timeout no retry", 408, `{}`, nil, FailureOCRTimeout, 1, nil, "timeout", 0},
		{"413 rejected", 413, `{}`, nil, FailureOCRRequestRejected, 1, nil, "request_rejected", 0},
		{"415 rejected", 415, `{}`, nil, FailureOCRRequestRejected, 1, nil, "request_rejected", 0},
		{"422 rejected", 422, `{}`, nil, FailureOCRRequestRejected, 1, nil, "request_rejected", 0},
		{"429 non retryable", 429, `{"error":{"code":"overloaded","retryable":false}}`, nil, FailureOCRRateLimited, 1, nil, "rate_limited", 0},
		{"429 retry strategy none", 429, `{"error":{"retryable":true,"retry_strategy":{"type":"none"}}}`, nil, FailureOCRRateLimited, 1, nil, "rate_limited", 0},
		{"429 too large", 429, `{"error":{"code":"tpm_uncached_request_too_large","retryable":true}}`, nil, FailureOCRRequestRejected, 1, nil, "request_rejected", 0},
		{"429 retryable exhausted", 429, `{"error":{"retryable":true}}`, nil, FailureOCRRateLimited, 3, []time.Duration{time.Second, 4 * time.Second}, "rate_limited", 0},
		{"500 retry exhausted", 500, `{"error":{"message":"internal"}}`, nil, FailureOCRUpstream, 3, []time.Duration{time.Second, 4 * time.Second}, "upstream_unavailable", 0},
		{"502 retry exhausted", 502, `{}`, nil, FailureOCRUpstream, 3, []time.Duration{time.Second, 4 * time.Second}, "upstream_unavailable", 0},
		{"503 retry exhausted", 503, `{"error":{"code":"fleet_capacity"}}`, nil, FailureOCRUpstream, 3, []time.Duration{time.Second, 4 * time.Second}, "upstream_unavailable", 0},
		{"503 explicit non retry guidance", 503, `{"error":{"retryable":false}}`, nil, FailureOCRUpstream, 1, nil, "upstream_unavailable", 0},
		{"504 timeout no retry", 504, `{}`, nil, FailureOCRTimeout, 1, nil, "timeout", 0},
		{"501 other 5xx non retry", 501, `{}`, nil, FailureOCRUpstream, 1, nil, "upstream_unavailable", 0},
		{"other status response invalid", 418, `{}`, nil, FailureOCRResponseInvalid, 1, nil, "response_invalid", 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			hits := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				_, _ = io.ReadAll(r.Body)
				for key, value := range test.headers {
					w.Header().Set(key, value)
				}
				writeNWResponse(w, http.Header{}, test.status, test.body)
			}))
			defer server.Close()
			provider, sleeps, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
			_, err := provider.RecognizePage(context.Background(), neuralwattInput())
			code, ok := FailureCodeOf(err)
			if !ok || code != test.wantCode {
				t.Fatalf("code=%q ok=%v err=%v want=%q", code, ok, err, test.wantCode)
			}
			if hits != test.wantHits {
				t.Fatalf("hits=%d want=%d", hits, test.wantHits)
			}
			if test.wantSleeps == nil {
				if len(*sleeps) != 0 {
					t.Fatalf("sleeps=%v want none", *sleeps)
				}
			} else if fmt.Sprint(*sleeps) != fmt.Sprint(test.wantSleeps) {
				t.Fatalf("sleeps=%v want=%v", *sleeps, test.wantSleeps)
			}
			rows := ledger.snapshot()
			if len(rows) != test.wantHits {
				t.Fatalf("ledger rows=%d want=%d", len(rows), test.wantHits)
			}
			for _, row := range rows {
				if row.state != "finalized" || row.finalize == nil || row.finalize.Outcome != test.wantOutcome ||
					row.finalize.EstimatedCostUSD != test.wantCost || row.finalize.CostBasis != "rejected" {
					t.Fatalf("row=%+v fin=%+v", row, row.finalize)
				}
			}
			if strings.Contains(err.Error(), "test-key") || strings.Contains(err.Error(), "Bearer") {
				t.Fatalf("error leaked credentials: %v", err)
			}
			_ = metrics
		})
	}

	t.Run("429 recovery honors guidance and cap", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = io.ReadAll(r.Body)
			if hits == 1 {
				writeNWResponse(w, http.Header{"Retry-After": []string{"5"}}, http.StatusTooManyRequests,
					`{"error":{"retryable":true,"retry_strategy":{"suggested_initial_delay_s":70,"max_delay_s":90}}}`)
				return
			}
			writeNWSuccess(w, nwDefaultResponse("ok"))
		}))
		defer server.Close()
		provider, sleeps, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil || result.Text != "ok" || result.Attempts != 2 || hits != 2 {
			t.Fatalf("result=%+v err=%v hits=%d", result, err, hits)
		}
		if fmt.Sprint(*sleeps) != fmt.Sprint([]time.Duration{60 * time.Second}) {
			t.Fatalf("delay = %v, want provider guidance capped at 60s", *sleeps)
		}
		rows := ledger.snapshot()
		if len(rows) != 2 || rows[0].finalize.Outcome != "rate_limited" || rows[0].finalize.EstimatedCostUSD != 0 ||
			rows[1].finalize.Outcome != "success" || rows[1].finalize.EstimatedCostUSD <= 0 {
			t.Fatalf("rows = %+v %+v", rows[0].finalize, rows[1].finalize)
		}
	})

	t.Run("503 then success retries with backoff", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = io.ReadAll(r.Body)
			if hits <= 2 {
				writeNWResponse(w, http.Header{}, http.StatusServiceUnavailable, `{"error":{"code":"fleet_capacity"}}`)
				return
			}
			writeNWSuccess(w, nwDefaultResponse("ok"))
		}))
		defer server.Close()
		provider, sleeps, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil || result.Attempts != 3 || hits != 3 {
			t.Fatalf("result=%+v err=%v hits=%d", result, err, hits)
		}
		if fmt.Sprint(*sleeps) != fmt.Sprint([]time.Duration{time.Second, 4 * time.Second}) {
			t.Fatalf("sleeps = %v", *sleeps)
		}
		rows := ledger.snapshot()
		if len(rows) != 3 || rows[0].finalize.EstimatedCostUSD != 0 || rows[1].finalize.EstimatedCostUSD != 0 || rows[2].finalize.Outcome != "success" {
			t.Fatalf("rows = %+v", rows)
		}
	})
}

func TestNeuralwattOCRProviderConnectionAndAmbiguousFailures(t *testing.T) {
	t.Run("dial failure before body retries", func(t *testing.T) {
		var calls atomic.Int32
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return nil, errors.New("dial tcp: connection refused")
		})
		provider, sleeps, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.HTTPClient = &http.Client{Transport: transport}
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRUpstream {
			t.Fatalf("err=%v", err)
		}
		if calls.Load() != 3 || fmt.Sprint(*sleeps) != fmt.Sprint([]time.Duration{time.Second, 4 * time.Second}) {
			t.Fatalf("calls=%d sleeps=%v", calls.Load(), *sleeps)
		}
		rows := ledger.snapshot()
		if len(rows) != 3 {
			t.Fatalf("rows=%d", len(rows))
		}
		for _, row := range rows {
			if row.state != "finalized" || row.finalize.Outcome != "connection_failed" || row.finalize.EstimatedCostUSD != 0 {
				t.Fatalf("row=%+v fin=%+v", row, row.finalize)
			}
		}
	})

	t.Run("disconnect after body uncertain no retry", func(t *testing.T) {
		var calls atomic.Int32
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			_, _ = io.Copy(io.Discard, req.Body)
			return nil, errors.New("connection reset by peer")
		})
		provider, sleeps, ledger, metrics := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.HTTPClient = &http.Client{Transport: transport}
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRUpstream {
			t.Fatalf("err=%v", err)
		}
		if calls.Load() != 1 || len(*sleeps) != 0 {
			t.Fatalf("calls=%d sleeps=%v", calls.Load(), *sleeps)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize == nil ||
			rows[0].finalize.Outcome != "disconnect" || rows[0].finalize.EstimatedCostUSD != rows[0].finalize.ReservedCostUSD ||
			rows[0].finalize.ReservedCostUSD <= 0 {
			t.Fatalf("rows=%+v", rows)
		}
		if metrics.uncertainReqs != 1 || metrics.capExceeded {
			t.Fatalf("metrics=%+v", metrics)
		}
	})

	t.Run("client timeout after body uncertain no retry", func(t *testing.T) {
		var calls atomic.Int32
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			_, _ = io.Copy(io.Discard, req.Body)
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		provider, sleeps, ledger, metrics := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.PageTimeout = 10 * time.Millisecond
			cfg.HTTPClient = &http.Client{Transport: transport}
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRTimeout {
			t.Fatalf("err=%v", err)
		}
		if calls.Load() != 1 || len(*sleeps) != 0 {
			t.Fatalf("calls=%d sleeps=%v", calls.Load(), *sleeps)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "timeout" {
			t.Fatalf("rows=%+v", rows)
		}
		if metrics.uncertainReqs != 1 {
			t.Fatalf("metrics=%+v", metrics)
		}
	})

	t.Run("timeout before body fails closed without retry", func(t *testing.T) {
		var calls atomic.Int32
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		provider, sleeps, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.PageTimeout = 10 * time.Millisecond
			cfg.HTTPClient = &http.Client{Transport: transport}
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRTimeout {
			t.Fatalf("err=%v", err)
		}
		if calls.Load() != 1 || len(*sleeps) != 0 {
			t.Fatalf("calls=%d sleeps=%v", calls.Load(), *sleeps)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "timeout" || rows[0].finalize.EstimatedCostUSD != 0 {
			t.Fatalf("rows=%+v", rows)
		}
	})

	t.Run("connection refused to closed loopback port retries then fails", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		url := server.URL
		server.Close()
		provider, sleeps, ledger, _ := newTestNeuralwattProvider(t, url, func(cfg *NeuralwattOCRProviderConfig) {
			cfg.PageTimeout = 2 * time.Second
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRUpstream {
			t.Fatalf("err=%v", err)
		}
		if len(*sleeps) != 2 {
			t.Fatalf("sleeps=%v", *sleeps)
		}
		if len(ledger.snapshot()) != 3 {
			t.Fatalf("rows=%d", len(ledger.snapshot()))
		}
	})

	t.Run("partial response body read error uncertain", func(t *testing.T) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     nwHeaders(OCRServiceTierFlex35),
				Body:       io.NopCloser(errReader{err: errors.New("unexpected eof mid response")}),
			}, nil
		})
		provider, _, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.HTTPClient = &http.Client{Transport: transport}
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRUpstream {
			t.Fatalf("err=%v", err)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "read_error" {
			t.Fatalf("rows=%+v", rows)
		}
	})

	t.Run("truncated response body too large uncertain", func(t *testing.T) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     nwHeaders(OCRServiceTierFlex35),
				Body:       io.NopCloser(strings.NewReader(strings.Repeat("a", 128))),
			}, nil
		})
		provider, _, ledger, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", func(cfg *NeuralwattOCRProviderConfig) {
			cfg.MaxResponseBytes = 64
			cfg.HTTPClient = &http.Client{Transport: transport}
		})
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRResponseTooLarge {
			t.Fatalf("err=%v", err)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "response_too_large" {
			t.Fatalf("rows=%+v", rows)
		}
	})
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestNeuralwattOCRProviderResponseValidationAndCosts(t *testing.T) {
	t.Run("vector C image success measured energy", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("Isi gambar")
			resp.Usage = &nwTestUsage{
				PromptTokens: nwInt64(500), CompletionTokens: nwInt64(50), TotalTokens: nwInt64(550),
			}
			resp.Energy = &nwTestEnergy{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(120)}
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil {
			t.Fatal(err)
		}
		if result.EstimatedCostUSDScaled != 682500 || result.CostBasis != "token_ceiling" ||
			result.EstimatedCostUSD == nil || *result.EstimatedCostUSD != 0.00006825 ||
			result.EnergyJoules == nil || *result.EnergyJoules != 120 || !result.EnergyMeasured {
			t.Fatalf("result = %+v", result)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].finalize.EstimatedCostUSD != 682500 || rows[0].finalize.CostBasis != "token_ceiling" {
			t.Fatalf("rows = %+v", rows[0].finalize)
		}
	})

	t.Run("vector A page cost math with energy over token ceiling", func(t *testing.T) {
		provider, _, _, _ := newTestNeuralwattProvider(t, "https://api.neuralwatt.com", nil)
		// Page 2: input=1000, cached=200, output=100, energy=300J.
		units, basis, err := provider.estimateCost(1000, 200, 100, nwFloat(300), true)
		if err != nil || units != 1_189_500 || basis != "token_ceiling" {
			t.Fatalf("page2 cost = %d basis=%q err=%v", units, basis, err)
		}
		// page2 energy estimate = 300/3.6e6*10*0.65 = 0.000541666... > token ceiling
		units, basis, err = provider.estimateCost(800, 0, 80, nil, false)
		if err != nil || units != 1_092_000 || basis != "token_ceiling_unmeasured" {
			t.Fatalf("page3 cost = %d basis=%q err=%v", units, basis, err)
		}
		// Energy lower than token ceiling wins.
		units, basis, err = provider.estimateCost(500, 0, 50, nwFloat(1), true)
		if err != nil || basis != "energy_estimate" || units != 18_056 {
			// 1/3.6e6*10*0.65 = 0.000001805555... -> 18056 units at 1e-10
			t.Fatalf("energy-lower cost = %d basis=%q err=%v", units, basis, err)
		}
	})

	t.Run("energy unavailable accepted and metadata omits measurement", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			energy *nwTestEnergy
		}{
			{"missing", nil},
			{"measurement false absent", &nwTestEnergy{MeasurementAvailable: nwBool(false)}},
			{"measurement omitted absent", &nwTestEnergy{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.ReadAll(r.Body)
					resp := nwDefaultResponse("ok")
					resp.Energy = tc.energy
					writeNWSuccess(w, resp)
				}))
				defer server.Close()
				provider, _, _, _ := newTestNeuralwattProvider(t, server.URL, nil)
				result, err := provider.RecognizePage(context.Background(), neuralwattInput())
				if err != nil || result.EnergyMeasured || result.EnergyJoules != nil || result.CostBasis != "token_ceiling_unmeasured" {
					t.Fatalf("result=%+v err=%v", result, err)
				}
			})
		}
	})

	t.Run("energy kWh conversion and invalid shapes", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("ok")
			resp.Energy = &nwTestEnergy{MeasurementAvailable: nwBool(true), EnergyKWh: nwFloat(0.01)}
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, _, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil || result.EnergyJoules == nil || *result.EnergyJoules != 36000 || !result.EnergyMeasured {
			t.Fatalf("result=%+v err=%v", result, err)
		}

		invalid := []*nwTestEnergy{
			{MeasurementAvailable: nwBool(false), EnergyJoules: nwFloat(10)},
			{MeasurementAvailable: nwBool(true)},
			{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(10), EnergyKWh: nwFloat(0.01)},
			{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(-1)},
			{MeasurementAvailable: nwBool(true), EnergyJoules: nwFloat(1_000_001)},
		}
		for _, energy := range invalid {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				resp := nwDefaultResponse("ok")
				resp.Energy = energy
				writeNWSuccess(w, resp)
			}))
			provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
			_, err := provider.RecognizePage(context.Background(), neuralwattInput())
			server.Close()
			if code, _ := FailureCodeOf(err); code != FailureOCRResponseInvalid {
				t.Fatalf("energy=%+v err=%v", energy, err)
			}
			rows := ledger.snapshot()
			if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "invalid_energy" {
				t.Fatalf("rows=%+v", rows)
			}
		}
	})

	t.Run("usage bounds and missing usage uncertain", func(t *testing.T) {
		cases := []struct {
			name  string
			usage *nwTestUsage
		}{
			{"missing", nil},
			{"missing prompt", &nwTestUsage{CompletionTokens: nwInt64(1)}},
			{"missing completion", &nwTestUsage{PromptTokens: nwInt64(1)}},
			{"negative", &nwTestUsage{PromptTokens: nwInt64(-1), CompletionTokens: nwInt64(1)}},
			{"page total exceeds bound", &nwTestUsage{PromptTokens: nwInt64(10_000_001), CompletionTokens: nwInt64(1)}},
			{"combined exceeds bound", &nwTestUsage{PromptTokens: nwInt64(9_000_000), CompletionTokens: nwInt64(2_000_000)}},
			{"total tokens exceeds bound", &nwTestUsage{PromptTokens: nwInt64(10), CompletionTokens: nwInt64(10), TotalTokens: nwInt64(10_000_001)}},
			{"cached exceeds prompt", &nwTestUsage{PromptTokens: nwInt64(10), CompletionTokens: nwInt64(10), PromptTokensDetails: &struct {
				CachedTokens *int64 `json:"cached_tokens,omitempty"`
			}{CachedTokens: nwInt64(11)}}},
			{"cached negative", &nwTestUsage{PromptTokens: nwInt64(10), CompletionTokens: nwInt64(10), PromptTokensDetails: &struct {
				CachedTokens *int64 `json:"cached_tokens,omitempty"`
			}{CachedTokens: nwInt64(-1)}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.ReadAll(r.Body)
					resp := nwDefaultResponse("ok")
					resp.Usage = tc.usage
					writeNWSuccess(w, resp)
				}))
				provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
				_, err := provider.RecognizePage(context.Background(), neuralwattInput())
				server.Close()
				if code, _ := FailureCodeOf(err); code != FailureOCRResponseInvalid {
					t.Fatalf("err=%v", err)
				}
				rows := ledger.snapshot()
				if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "invalid_usage" {
					t.Fatalf("rows=%+v", rows)
				}
			})
		}
	})

	t.Run("cached tokens normalize and cost", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("ok")
			resp.Usage = &nwTestUsage{
				PromptTokens: nwInt64(1000), CompletionTokens: nwInt64(100),
				PromptTokensDetails: &struct {
					CachedTokens *int64 `json:"cached_tokens,omitempty"`
				}{CachedTokens: nwInt64(200)},
			}
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil || result.CachedInputTokens != 200 || result.EstimatedCostUSDScaled != 1_189_500 {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		row := ledger.snapshot()[0]
		if row.finalize.CachedInputTokens != 200 || row.finalize.EstimatedCostUSD != 1_189_500 {
			t.Fatalf("row=%+v", row.finalize)
		}
	})

	t.Run("length truncation finalized token cost", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("partial")
			resp.Choices[0].FinishReason = nwString("length")
			resp.Choices[0].Message.Content = nwRawJSON("null")
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRTextTruncated {
			t.Fatalf("err=%v", err)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "text_truncated" ||
			rows[0].finalize.EstimatedCostUSD <= 0 || rows[0].finalize.ResolvedModel == "" ||
			rows[0].finalize.InputTokens != 12 || rows[0].finalize.OutputTokens != 7 {
			t.Fatalf("row=%+v", rows[0].finalize)
		}
	})

	t.Run("content filter finalized token cost with resolved model", func(t *testing.T) {
		for _, finish := range []string{"content_filter", "content_policy"} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				resp := nwDefaultResponse("")
				resp.Choices[0].FinishReason = nwString(finish)
				resp.Choices[0].Message.Content = nwRawJSON("null")
				writeNWSuccess(w, resp)
			}))
			provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
			_, err := provider.RecognizePage(context.Background(), neuralwattInput())
			server.Close()
			if code, _ := FailureCodeOf(err); code != FailureOCRContentBlocked {
				t.Fatalf("%s err=%v", finish, err)
			}
			rows := ledger.snapshot()
			if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "content_blocked" ||
				rows[0].finalize.EstimatedCostUSD <= 0 || rows[0].finalize.ResolvedModel != "deepseek-v4.1-flash-flex-resolved" {
				t.Fatalf("%s row=%+v", finish, rows[0].finalize)
			}
		}
	})

	t.Run("stop requires string content; null rejected uncertain", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("ok")
			resp.Choices[0].Message.Content = nwRawJSON("null")
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRResponseInvalid {
			t.Fatalf("err=%v", err)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "response_invalid" {
			t.Fatalf("rows=%+v", rows)
		}
	})

	t.Run("empty stop content succeeds with empty text", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			writeNWSuccess(w, nwDefaultResponse(""))
		}))
		defer server.Close()
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil || result.Text != "" {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		if rows := ledger.snapshot(); len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "success" {
			t.Fatalf("rows=%+v", rows)
		}
	})

	t.Run("malformed response shapes uncertain", func(t *testing.T) {
		cases := []struct {
			name    string
			payload string
		}{
			{"empty", ""},
			{"invalid json", "{"},
			{"trailing json", `{"model":"deepseek-v4.1-flash-flex","service_tier":"flex","choices":[]}{}`},
			{"array", `[]`},
			{"choices empty", `{"model":"deepseek-v4.1-flash-flex","service_tier":"flex","choices":[]}`},
			{"wrong role", `{"model":"deepseek-v4.1-flash-flex","service_tier":"flex","choices":[{"message":{"role":"user","content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`},
			{"unknown finish reason", `{"model":"deepseek-v4.1-flash-flex","service_tier":"flex","choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"weird"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`},
			{"missing finish reason", `{"model":"deepseek-v4.1-flash-flex","service_tier":"flex","choices":[{"message":{"role":"assistant","content":"x"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`},
			{"non zero index", `{"model":"deepseek-v4.1-flash-flex","service_tier":"flex","choices":[{"index":1,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.ReadAll(r.Body)
					writeNWResponse(w, nwHeaders(OCRServiceTierFlex35), http.StatusOK, tc.payload)
				}))
				provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
				_, err := provider.RecognizePage(context.Background(), neuralwattInput())
				server.Close()
				if code, _ := FailureCodeOf(err); code != FailureOCRResponseInvalid {
					t.Fatalf("err=%v", err)
				}
				rows := ledger.snapshot()
				if len(rows) != 1 || rows[0].state != "uncertain" {
					t.Fatalf("rows=%+v", rows)
				}
			})
		}
	})

	t.Run("cleanup invalid output uncertain", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			writeNWSuccess(w, nwDefaultResponse("<wrapper><inner>Halo</inner></wrapper>"))
		}))
		defer server.Close()
		provider, _, ledger, _ := newTestNeuralwattProvider(t, server.URL, nil)
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRResponseInvalid {
			t.Fatalf("err=%v", err)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "uncertain" || rows[0].finalize.Outcome != "cleanup_invalid" {
			t.Fatalf("rows=%+v", rows)
		}
	})

	t.Run("cleanup applies before result text", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			writeNWSuccess(w, nwDefaultResponse("```text\r\nBaris 1  \r\n\r\n\r\n\r\nBaris 2\r\n```"))
		}))
		defer server.Close()
		provider, _, _, _ := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil || result.Text != "Baris 1\n\n\nBaris 2" {
			t.Fatalf("text=%q err=%v", result.Text, err)
		}
	})

	t.Run("model mismatch finalized standard worst case", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("ok")
			resp.Model = "deepseek-v4.1-flash-flex-speed"
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
		_, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRResponseInvalid {
			t.Fatalf("err=%v", err)
		}
		rows := ledger.snapshot()
		if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "model_mismatch" ||
			rows[0].finalize.CostBasis != "standard_worst_case" || rows[0].finalize.TierMismatch ||
			rows[0].finalize.EstimatedCostUSD != provider.standardWorstUnits {
			t.Fatalf("row=%+v", rows[0].finalize)
		}
		if metrics.tierMismatch != 0 {
			t.Fatalf("model mismatch must not increment tier mismatch metric: %+v", metrics)
		}
	})

	t.Run("tier mismatch terminal standard worst case no retry", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*nwTestResponse, http.Header)
		}{
			{"body standard", func(r *nwTestResponse, _ http.Header) { r.ServiceTier = "standard" }},
			{"body missing", func(r *nwTestResponse, _ http.Header) { r.ServiceTier = "" }},
			{"header service missing", func(_ *nwTestResponse, h http.Header) { h.Del("X-NW-Service-Tier") }},
			{"header service standard", func(_ *nwTestResponse, h http.Header) { h.Set("X-NW-Service-Tier", "standard") }},
			{"header flex tier wrong", func(_ *nwTestResponse, h http.Header) { h.Set("X-NW-Flex-Tier", "flex-10") }},
			{"header flex tier missing", func(_ *nwTestResponse, h http.Header) { h.Del("X-NW-Flex-Tier") }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				hits := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits++
					_, _ = io.ReadAll(r.Body)
					resp := nwDefaultResponse("FULL SECRET TEXT")
					headers := nwHeaders(OCRServiceTierFlex35)
					tc.mutate(&resp, headers)
					raw, _ := json.Marshal(resp)
					writeNWResponse(w, headers, http.StatusOK, string(raw))
				}))
				defer server.Close()
				provider, asleep, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
				result, err := provider.RecognizePage(context.Background(), neuralwattInput())
				if code, _ := FailureCodeOf(err); code != FailureOCRTierMismatch {
					t.Fatalf("err=%v", err)
				}
				if hits != 1 || len(*asleep) != 0 || result.Text != "" {
					t.Fatalf("hits=%d sleeps=%v result=%+v", hits, *asleep, result)
				}
				rows := ledger.snapshot()
				if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize.Outcome != "tier_mismatch" ||
					!rows[0].finalize.TierMismatch || rows[0].finalize.CostBasis != "standard_worst_case" ||
					rows[0].finalize.EstimatedCostUSD != provider.standardWorstUnits ||
					rows[0].finalize.InputTokens != 0 || rows[0].finalize.OutputTokens != 0 {
					t.Fatalf("row=%+v", rows[0].finalize)
				}
				if metrics.tierMismatch != 1 || metrics.uncertainReqs != 1 {
					t.Fatalf("metrics=%+v", metrics)
				}
			})
		}
	})

	t.Run("flex-10 configured tier echoed stays accepted", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("ok")
			resp.ServiceTier = "flex"
			raw, _ := json.Marshal(resp)
			writeNWResponse(w, nwHeaders(OCRServiceTierFlex10), http.StatusOK, string(raw))
		}))
		defer server.Close()
		provider, _, _, _ := newTestNeuralwattProvider(t, server.URL, func(cfg *NeuralwattOCRProviderConfig) {
			cfg.ServiceTier = OCRServiceTierFlex10
		})
		if _, err := provider.RecognizePage(context.Background(), neuralwattInput()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestNeuralwattOCRProviderCostLimitAndLedgerFailures(t *testing.T) {
	t.Run("nil ledger fails closed without provider call", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			writeNWSuccess(w, nwDefaultResponse("ok"))
		}))
		defer server.Close()
		provider, _, _, metrics := newTestNeuralwattProvider(t, server.URL, func(cfg *NeuralwattOCRProviderConfig) {
			cfg.Ledger = nil
		})
		_, err := provider.RecognizePage(withOCRJobScope(context.Background(), uuid.New(), uuid.New()), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRCostLimit {
			t.Fatalf("err=%v", err)
		}
		if hits != 0 || !metrics.capExceeded {
			t.Fatalf("hits=%d metrics=%+v", hits, metrics)
		}
	})

	t.Run("reservation failure records audit row and blocks provider call", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			writeNWSuccess(w, nwDefaultResponse("ok"))
		}))
		defer server.Close()
		provider, _, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
		ledger.reserveErr = errors.New("monthly cap exceeded")
		jobID, versionID := uuid.New(), uuid.New()
		_, err := provider.RecognizePage(withOCRJobScope(context.Background(), jobID, versionID), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRCostLimit {
			t.Fatalf("err=%v", err)
		}
		if hits != 0 || !metrics.capExceeded || metrics.uncertainReqs != 0 {
			t.Fatalf("hits=%d metrics=%+v", hits, metrics)
		}
		audits := ledger.auditSnapshot()
		if len(audits) != 1 || audits[0].JobID != jobID || audits[0].VersionID != versionID ||
			audits[0].PageIndex != 2 || audits[0].Provider != OCRProviderNameNeuralwatt {
			t.Fatalf("audits=%+v", audits)
		}
		if rows := ledger.snapshot(); len(rows) != 0 {
			t.Fatalf("attempt rows=%d", len(rows))
		}
	})

	t.Run("finalize failure returns cost limit and records audit", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = io.ReadAll(r.Body)
			writeNWSuccess(w, nwDefaultResponse("ok"))
		}))
		defer server.Close()
		provider, _, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
		ledger.finalizeErr = errors.New("ledger unavailable")
		jobID := uuid.New()
		_, err := provider.RecognizePage(withOCRJobScope(context.Background(), jobID, uuid.New()), neuralwattInput())
		if code, _ := FailureCodeOf(err); code != FailureOCRCostLimit {
			t.Fatalf("err=%v", err)
		}
		if hits != 1 || !metrics.capExceeded {
			t.Fatalf("hits=%d metrics=%+v", hits, metrics)
		}
		audits := ledger.auditSnapshot()
		if len(audits) != 1 || audits[0].JobID != jobID {
			t.Fatalf("audits=%+v", audits)
		}
	})

	t.Run("actual over reservation flags alerts without retry", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = io.ReadAll(r.Body)
			resp := nwDefaultResponse("ok")
			resp.Usage = &nwTestUsage{
				PromptTokens: nwInt64(1_000_000), CompletionTokens: nwInt64(9_000_000), TotalTokens: nwInt64(10_000_000),
			}
			writeNWSuccess(w, resp)
		}))
		defer server.Close()
		provider, _, ledger, metrics := newTestNeuralwattProvider(t, server.URL, nil)
		result, err := provider.RecognizePage(context.Background(), neuralwattInput())
		if err != nil {
			t.Fatal(err)
		}
		if result.EstimatedCostUSDScaled <= provider.reservedCostUnits {
			t.Fatalf("cost=%d reservation=%d", result.EstimatedCostUSDScaled, provider.reservedCostUnits)
		}
		if hits != 1 || !metrics.capExceeded || metrics.uncertainReqs != 0 {
			t.Fatalf("hits=%d metrics=%+v", hits, metrics)
		}
		if rows := ledger.snapshot(); len(rows) != 1 || rows[0].finalize.EstimatedCostUSD != result.EstimatedCostUSDScaled {
			t.Fatalf("rows=%+v", rows)
		}
	})
}

func TestNeuralwattOCRProviderHeldHeadersBeyondLegacyCutoffSucceed(t *testing.T) {
	if testing.Short() {
		t.Skip("exercises a real 10+ second response-header hold")
	}
	const (
		hold        = 10100 * time.Millisecond
		pageTimeout = 15 * time.Second
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		time.Sleep(hold)
		resp := nwDefaultResponse("Held header OCR")
		resp.Usage = &nwTestUsage{PromptTokens: nwInt64(500), CompletionTokens: nwInt64(50)}
		writeNWSuccess(w, resp)
	}))
	defer server.Close()
	provider, sleeps, ledger, metrics := newTestNeuralwattProvider(t, server.URL, func(cfg *NeuralwattOCRProviderConfig) {
		cfg.PageTimeout = pageTimeout
	})
	transport, ok := provider.client.Transport.(*http.Transport)
	if !ok || transport.ResponseHeaderTimeout != pageTimeout {
		t.Fatalf("ResponseHeaderTimeout = %v, want pageTimeout %v", transport.ResponseHeaderTimeout, pageTimeout)
	}
	if transport.ResponseHeaderTimeout <= 10*time.Second {
		t.Fatalf("page timeout must exceed legacy 10s cutoff: %v", transport.ResponseHeaderTimeout)
	}
	start := time.Now()
	result, err := provider.RecognizePage(context.Background(), neuralwattInput())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("held header beyond 10s failed: %v (elapsed=%v)", err, elapsed)
	}
	if elapsed < hold {
		t.Fatalf("server did not hold headers past legacy cutoff: elapsed=%v", elapsed)
	}
	if result.Text != "Held header OCR" || result.Attempts != 1 || len(*sleeps) != 0 {
		t.Fatalf("result=%+v sleeps=%v", result, *sleeps)
	}
	rows := ledger.snapshot()
	if len(rows) != 1 || rows[0].state != "finalized" || rows[0].finalize == nil ||
		rows[0].finalize.Outcome != "success" || rows[0].finalize.EstimatedCostUSD <= 0 {
		t.Fatalf("ledger rows=%+v", rows)
	}
	if metrics.uncertainReqs != 0 || metrics.tierMismatch != 0 {
		t.Fatalf("metrics=%+v", metrics)
	}
}

func TestNeuralwattOCRProviderErrorBodiesNeverLeakCredentials(t *testing.T) {
	const sentinel = "UPSTREAM_BODY_SENTINEL_9f3a"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		writeNWResponse(w, http.Header{}, http.StatusUnauthorized,
			fmt.Sprintf(`{"error":{"message":"bad key test-key %s"}}`, sentinel))
	}))
	defer server.Close()
	provider, _, _, _ := newTestNeuralwattProvider(t, server.URL, nil)
	_, err := provider.RecognizePage(context.Background(), neuralwattInput())
	if code, ok := FailureCodeOf(err); !ok || code != FailureOCRAuthFailed {
		t.Fatalf("err=%v", err)
	}
	if err != nil && (strings.Contains(err.Error(), "test-key") || strings.Contains(err.Error(), "Bearer") ||
		strings.Contains(err.Error(), sentinel)) {
		t.Fatalf("err leaked provider body or credentials: %v", err)
	}
}
