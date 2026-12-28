package observability

// VerifierCounts is the metadata-only aggregate contract exported by the
// knowledge verifier observer. It intentionally carries no provider, model,
// prompt, query, evidence, response, endpoint, or secret values.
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

// VerifierSamples converts verifier counters into bounded Prometheus series
// for the backend-only /internal/metrics endpoint.
func VerifierSamples(counts VerifierCounts, enabled bool) []Sample {
	return []Sample{
		{Name: "alulum_knowledge_verifier_enabled", Value: boolValue(enabled)},
		{Name: "alulum_knowledge_verifier_calls", Value: float64(counts.Calls)},
		{Name: "alulum_knowledge_verifier_verdicts", Labels: []Label{{Name: "verdict", Value: "sufficient"}}, Value: float64(counts.Sufficient)},
		{Name: "alulum_knowledge_verifier_verdicts", Labels: []Label{{Name: "verdict", Value: "insufficient"}}, Value: float64(counts.Insufficient)},
		{Name: "alulum_knowledge_verifier_failures", Value: float64(counts.Errors)},
		{Name: "alulum_knowledge_verifier_fallbacks", Value: float64(counts.Fallbacks)},
		{Name: "alulum_knowledge_verifier_input_tokens", Value: float64(counts.InputTokens)},
		{Name: "alulum_knowledge_verifier_output_tokens", Value: float64(counts.OutputTokens)},
		{Name: "alulum_knowledge_verifier_total_tokens", Value: float64(counts.TotalTokens)},
		{Name: "alulum_knowledge_verifier_latency_ms", Value: counts.LatencyMS},
	}
}
