package knowledge

import (
	"context"
	"time"
)

// verifierRun is shared by runtime retrieval and the real-corpus evaluator.
// When enabled every non-success outcome is fail-closed: the caller receives
// no evidence, never an unfiltered FTS or hybrid fallback.
type verifierRun struct {
	Enabled  bool
	Verifier EvidenceVerifier
	TopN     int
	Timeout  time.Duration
	Identity VerifierIdentity
	Observer VerifierObserver
}

func (r verifierRun) normalized() verifierRun {
	if r.TopN < MinVerifierTopN || r.TopN > MaxVerifierTopN {
		r.TopN = DefaultVerifierTopN
	}
	if r.Timeout <= 0 {
		r.Timeout = DefaultVerifierTimeout
	}
	if r.Identity.PromptVersion == "" {
		r.Identity.PromptVersion = VerifierPromptVersion
	}
	return r
}

func (r verifierRun) candidateLimit(limit int) int {
	if !r.Enabled {
		return limit
	}
	r = r.normalized()
	if r.TopN > limit {
		return r.TopN
	}
	return limit
}

func (r verifierRun) apply(ctx context.Context, query string, results []Result, limit int) []Result {
	r = r.normalized()
	if !r.Enabled {
		if len(results) > limit {
			return results[:limit]
		}
		return results
	}
	if len(results) == 0 {
		return results
	}
	metadata := VerifierMetadata{
		Provider: r.Identity.Provider, RequestedModel: r.Identity.Model,
		PromptVersion: r.Identity.PromptVersion,
	}
	if r.Verifier == nil {
		metadata.Outcome = string(VerifierOutcomeError)
		metadata.ErrorCode = CodeVerifierNotConfigured
		metadata.Fallback = true
		observeVerifier(r.Observer, metadata)
		return []Result{}
	}
	candidateCount := len(results)
	if candidateCount > r.TopN {
		candidateCount = r.TopN
	}
	candidates := make([]VerifierCandidate, 0, candidateCount)
	for _, result := range results[:candidateCount] {
		candidates = append(candidates, VerifierCandidate{
			ChunkID: result.ChunkID, Title: truncateRunes(result.Title, 300),
			Content: truncateRunes(result.Content, MaxContentRunes),
		})
	}
	started := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, r.Timeout)
	result, err := r.Verifier.Verify(callCtx, VerifierInput{Query: query, Candidates: candidates})
	cancel()
	metadata.LatencyMS = float64(time.Since(started).Microseconds()) / 1000
	metadata.ResponseModel = result.ResponseModel
	metadata.InputTokens = result.InputTokens
	metadata.OutputTokens = result.OutputTokens
	metadata.TotalTokens = result.TotalTokens
	metadata.StatusCode = result.StatusCode
	metadata.Attempts = result.Attempts
	if err != nil {
		metadata.Outcome = string(VerifierOutcomeError)
		metadata.ErrorCode = VerifierErrorCode(err)
		metadata.Fallback = true
		if verifierErr := VerifierErrorMetadata(err); verifierErr != nil {
			metadata.StatusCode = verifierErr.StatusCode
			metadata.ResponseModel = verifierErr.ResponseModel
			metadata.InputTokens = verifierErr.InputTokens
			metadata.OutputTokens = verifierErr.OutputTokens
			metadata.TotalTokens = verifierErr.TotalTokens
			metadata.Attempts = verifierErr.Attempts
		} else if metadata.ErrorCode == CodeVerifierTimeout || metadata.ErrorCode == CodeVerifierCanceled {
			metadata.StatusCode = 0
		}
		observeVerifier(r.Observer, metadata)
		return []Result{}
	}
	metadata.Verdict = string(result.Verdict)
	switch result.Verdict {
	case VerdictSufficient:
		metadata.Outcome = string(VerifierOutcomeSufficient)
		metadata.Fallback = false
		observeVerifier(r.Observer, metadata)
		verified := results[:candidateCount]
		if len(verified) > limit {
			verified = verified[:limit]
		}
		return verified
	case VerdictInsufficient:
		metadata.Outcome = string(VerifierOutcomeInsufficient)
		metadata.Fallback = false
		observeVerifier(r.Observer, metadata)
		return []Result{}
	default:
		metadata.Outcome = string(VerifierOutcomeError)
		metadata.ErrorCode = CodeVerifierInvalidResponse
		metadata.Fallback = true
		observeVerifier(r.Observer, metadata)
		return []Result{}
	}
}

func observeVerifier(observer VerifierObserver, metadata VerifierMetadata) {
	if observer != nil {
		observer.ObserveVerifierResponse(metadata)
	}
}
