package knowledge

import (
	"log/slog"
	"sync"
)

type VerifierCounts struct {
	Calls        int
	Sufficient   int
	Insufficient int
	Errors       int
	Fallbacks    int
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	LatencyMS    float64
}

// VerifierMetricsRecorder accumulates metadata-only counters for provider
// observability. It never stores queries, evidence, prompts, or responses.
type VerifierMetricsRecorder struct {
	mu     sync.Mutex
	counts VerifierCounts
}

func NewVerifierMetricsRecorder() *VerifierMetricsRecorder {
	return &VerifierMetricsRecorder{}
}

func (r *VerifierMetricsRecorder) ObserveVerifierResponse(metadata VerifierMetadata) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counts.Calls++
	switch VerifierOutcome(metadata.Outcome) {
	case VerifierOutcomeSufficient:
		r.counts.Sufficient++
	case VerifierOutcomeInsufficient:
		r.counts.Insufficient++
	default:
		r.counts.Errors++
	}
	if metadata.Fallback {
		r.counts.Fallbacks++
	}
	r.counts.InputTokens += int64(metadata.InputTokens)
	r.counts.OutputTokens += int64(metadata.OutputTokens)
	r.counts.TotalTokens += int64(metadata.TotalTokens)
	r.counts.LatencyMS += metadata.LatencyMS
}

func (r *VerifierMetricsRecorder) Snapshot() VerifierCounts {
	if r == nil {
		return VerifierCounts{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts
}

// VerifierLogObserver emits one metadata-only structured log entry per
// verification attempt. Caller-provided query, titles, content, prompts,
// provider responses, endpoints, and credentials are never included.
type VerifierLogObserver struct {
	logger *slog.Logger
}

func NewVerifierLogObserver(logger *slog.Logger) *VerifierLogObserver {
	if logger == nil {
		logger = slog.Default()
	}
	return &VerifierLogObserver{logger: logger}
}

func (o *VerifierLogObserver) ObserveVerifierResponse(metadata VerifierMetadata) {
	if o == nil || o.logger == nil {
		return
	}
	o.logger.Info("knowledge_verifier",
		"provider", metadata.Provider,
		"requested_model", metadata.RequestedModel,
		"response_model", sanitizeVerifierResponseModel(metadata.ResponseModel),
		"prompt_version", metadata.PromptVersion,
		"verdict", metadata.Verdict,
		"outcome", metadata.Outcome,
		"fallback", metadata.Fallback,
		"error_code", metadata.ErrorCode,
		"status_code", metadata.StatusCode,
		"input_tokens", metadata.InputTokens,
		"output_tokens", metadata.OutputTokens,
		"total_tokens", metadata.TotalTokens,
		"latency_ms", metadata.LatencyMS,
		"attempts", metadata.Attempts,
	)
}
