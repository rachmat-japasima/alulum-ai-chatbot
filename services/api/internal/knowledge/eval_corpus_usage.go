package knowledge

import (
	"sort"
	"sync"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const evalProviderCostBasis = "provider token usage recorded; monetary cost not calculated because no authoritative pricing is embedded"

type evalProviderUsageState struct {
	inputTokens    int64
	totalTokens    int64
	latencyMS      float64
	responseModels map[string]bool
}

type evalProviderInputState struct {
	documentInputs       int
	documentBatches      int
	queryRequests        int
	estimatedInputTokens int64
}

// EvalProviderUsageRecorder is safe to attach to embedding.ProviderConfig as
// its ResponseObserver. It records only metadata emitted by the adapter.
type EvalProviderUsageRecorder struct {
	mu        sync.Mutex
	responses map[string]*evalProviderUsageState
	inputs    map[string]*evalProviderInputState
}

func NewEvalProviderUsageRecorder() *EvalProviderUsageRecorder {
	return &EvalProviderUsageRecorder{
		responses: map[string]*evalProviderUsageState{},
		inputs:    map[string]*evalProviderInputState{},
	}
}

func (r *EvalProviderUsageRecorder) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.responses = map[string]*evalProviderUsageState{}
	r.inputs = map[string]*evalProviderInputState{}
}

func (r *EvalProviderUsageRecorder) ObserveProviderResponse(metadata embedding.ResponseMetadata) {
	if r == nil || metadata.ProfileID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.responses[metadata.ProfileID]
	if state == nil {
		state = &evalProviderUsageState{responseModels: map[string]bool{}}
		r.responses[metadata.ProfileID] = state
	}
	state.inputTokens += int64(metadata.InputTokens)
	state.totalTokens += int64(metadata.TotalTokens)
	state.latencyMS += metadata.DurationMS
	if metadata.ResponseModel != "" {
		state.responseModels[metadata.ResponseModel] = true
	}
}

func (r *EvalProviderUsageRecorder) RecordInputs(profileID string, documents, batches, queries int, estimatedTokens int64) {
	if r == nil || profileID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inputs[profileID] = &evalProviderInputState{
		documentInputs: documents, documentBatches: batches,
		queryRequests: queries, estimatedInputTokens: estimatedTokens,
	}
}

func (r *EvalProviderUsageRecorder) modelsFor(profileID string) []string {
	if r == nil {
		return []string{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.responses[profileID]
	if state == nil {
		return []string{}
	}
	return sortedStringSet(state.responseModels)
}

func (r *EvalProviderUsageRecorder) snapshot(profiles []embedding.Profile, frozenModels map[string][]string) []EvalProviderUsage {
	result := make([]EvalProviderUsage, 0, len(profiles))
	for _, profile := range profiles {
		usage := EvalProviderUsage{
			ProfileID: profile.ID, Provider: profile.Provider, Model: profile.Model,
			AdapterVersion: profile.AdapterVersion,
			Cost:           EvalProviderCost{Currency: "USD", Amount: nil, Basis: evalProviderCostBasis},
			ResponseModels: []string{},
		}
		if r != nil {
			r.mu.Lock()
			response := r.responses[profile.ID]
			if response != nil {
				usage.ObservedInputTokens = response.inputTokens
				usage.ObservedTotalTokens = response.totalTokens
				usage.ProviderLatencyMS = response.latencyMS
				usage.ResponseModels = sortedStringSet(response.responseModels)
			}
			input := r.inputs[profile.ID]
			if input != nil {
				usage.DocumentInputs = input.documentInputs
				usage.DocumentBatches = input.documentBatches
				usage.QueryRequests = input.queryRequests
				usage.EstimatedInputTokens = input.estimatedInputTokens
			}
			r.mu.Unlock()
		}
		if len(usage.ResponseModels) == 0 {
			usage.ResponseModels = append([]string(nil), frozenModels[profile.ID]...)
			sort.Strings(usage.ResponseModels)
		}
		result = append(result, usage)
	}
	return result
}

type EvalVerifierUsage struct {
	Mode           string           `json:"mode"`
	ProfileID      string           `json:"profile_id"`
	Provider       string           `json:"provider"`
	Model          string           `json:"model"`
	PromptVersion  string           `json:"prompt_version"`
	Source         string           `json:"source"`
	Calls          int              `json:"calls"`
	Sufficient     int              `json:"sufficient"`
	Insufficient   int              `json:"insufficient"`
	Errors         int              `json:"errors"`
	Fallbacks      int              `json:"fallbacks"`
	InputTokens    int64            `json:"observed_input_tokens"`
	OutputTokens   int64            `json:"observed_output_tokens"`
	TotalTokens    int64            `json:"observed_total_tokens"`
	LatencyMS      float64          `json:"verifier_latency_ms"`
	ResponseModels []string         `json:"response_models"`
	Cost           EvalProviderCost `json:"cost"`
}

// EvalVerifierUsageRecorder implements VerifierObserver and stores only
// metadata. It never keeps queries, candidate text, prompts, or responses.
type EvalVerifierUsageRecorder struct {
	mu             sync.Mutex
	calls          int
	sufficient     int
	insufficient   int
	errors         int
	fallbacks      int
	inputTokens    int64
	outputTokens   int64
	totalTokens    int64
	latencyMS      float64
	responseModels map[string]bool
}

func NewEvalVerifierUsageRecorder() *EvalVerifierUsageRecorder {
	return &EvalVerifierUsageRecorder{responseModels: map[string]bool{}}
}

func (r *EvalVerifierUsageRecorder) ObserveVerifierResponse(metadata VerifierMetadata) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	switch VerifierOutcome(metadata.Outcome) {
	case VerifierOutcomeSufficient:
		r.sufficient++
	case VerifierOutcomeInsufficient:
		r.insufficient++
	default:
		r.errors++
	}
	if metadata.Fallback {
		r.fallbacks++
	}
	r.inputTokens += int64(metadata.InputTokens)
	r.outputTokens += int64(metadata.OutputTokens)
	r.totalTokens += int64(metadata.TotalTokens)
	r.latencyMS += metadata.LatencyMS
	if model := sanitizeVerifierResponseModel(metadata.ResponseModel); model != "" {
		r.responseModels[model] = true
	}
}

func (r *EvalVerifierUsageRecorder) snapshot(mode, profileID string, identity VerifierIdentity, source string) EvalVerifierUsage {
	usage := EvalVerifierUsage{
		Mode: mode, ProfileID: profileID,
		Provider: identity.Provider, Model: identity.Model,
		PromptVersion: identity.PromptVersion, Source: source,
		ResponseModels: []string{},
		Cost:           EvalProviderCost{Currency: "USD", Amount: nil, Basis: evalProviderCostBasis},
	}
	if r == nil {
		return usage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	usage.Calls = r.calls
	usage.Sufficient = r.sufficient
	usage.Insufficient = r.insufficient
	usage.Errors = r.errors
	usage.Fallbacks = r.fallbacks
	usage.InputTokens = r.inputTokens
	usage.OutputTokens = r.outputTokens
	usage.TotalTokens = r.totalTokens
	usage.LatencyMS = r.latencyMS
	usage.ResponseModels = sortedStringSet(r.responseModels)
	return usage
}

func sortedStringSet(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
