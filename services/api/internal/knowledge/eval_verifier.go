package knowledge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
)

const EvalVerifierCacheVersion = "1"

const (
	CodeVerifierCacheMiss = "VERIFIER_CACHE_MISS"

	EvalVerifierSourceInjected = "injected"
	EvalVerifierSourceCached   = "cached"
)

// EvalVerifierCache stores only deterministic verdict mappings keyed by a hash
// of the verifier input. It never stores query text, candidate titles/content,
// prompts, responses, endpoints, or credentials.
type EvalVerifierCache struct {
	CacheVersion  string                   `json:"cache_version"`
	Provider      string                   `json:"provider"`
	Model         string                   `json:"model"`
	PromptVersion string                   `json:"prompt_version"`
	Entries       []EvalVerifierCacheEntry `json:"entries"`
}

type EvalVerifierCacheEntry struct {
	RequestSHA256 string `json:"request_sha256"`
	Verdict       string `json:"verdict"`
}

func DecodeEvalVerifierCache(raw []byte) (EvalVerifierCache, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var cache EvalVerifierCache
	if err := decoder.Decode(&cache); err != nil {
		return EvalVerifierCache{}, errors.New("decode verifier cache: invalid JSON")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return EvalVerifierCache{}, errors.New("decode verifier cache: trailing content")
	}
	if err := ValidateEvalVerifierCache(&cache); err != nil {
		return EvalVerifierCache{}, err
	}
	return cache, nil
}

func ValidateEvalVerifierCache(cache *EvalVerifierCache) error {
	if cache == nil {
		return errors.New("verifier cache is required")
	}
	if cache.CacheVersion != EvalVerifierCacheVersion {
		return errors.New("unsupported verifier cache version")
	}
	if strings.TrimSpace(cache.Provider) == "" || strings.TrimSpace(cache.Model) == "" {
		return errors.New("verifier cache provider and model are required")
	}
	if cache.PromptVersion != VerifierPromptVersion {
		return errors.New("verifier cache prompt version must be " + VerifierPromptVersion)
	}
	seen := make(map[string]bool, len(cache.Entries))
	for _, entry := range cache.Entries {
		decoded, err := hex.DecodeString(entry.RequestSHA256)
		if err != nil || len(decoded) != sha256.Size {
			return errors.New("verifier cache request hash must be a 64-character hex SHA-256")
		}
		switch VerifierVerdict(entry.Verdict) {
		case VerdictSufficient, VerdictInsufficient:
		default:
			return errors.New("verifier cache verdict must be sufficient or insufficient")
		}
		if seen[entry.RequestSHA256] {
			return errors.New("verifier cache contains duplicate request hash")
		}
		seen[entry.RequestSHA256] = true
	}
	return nil
}

// VerifierRequestSHA256 returns the deterministic cache key for one verifier
// request. Only the hash is persisted; input content is never written.
func VerifierRequestSHA256(input VerifierInput, promptVersion string) string {
	if promptVersion == "" {
		promptVersion = VerifierPromptVersion
	}
	type hashCandidate struct {
		ChunkID string `json:"chunk_id"`
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	payload := struct {
		PromptVersion string          `json:"prompt_version"`
		Query         string          `json:"query"`
		Candidates    []hashCandidate `json:"candidates"`
	}{PromptVersion: promptVersion, Query: input.Query}
	for _, candidate := range input.Candidates {
		payload.Candidates = append(payload.Candidates, hashCandidate{
			ChunkID: candidate.ChunkID.String(),
			Title:   truncateRunes(candidate.Title, 300),
			Content: truncateRunes(candidate.Content, MaxContentRunes),
		})
	}
	encoded, _ := json.Marshal(payload)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// CachedVerifier replays deterministic verdicts from an EvalVerifierCache
// without making any provider network calls. Missing entries fail closed.
type CachedVerifier struct {
	mu            sync.Mutex
	promptVersion string
	entries       map[string]VerifierVerdict
	calls         int
	misses        int
}

func NewCachedVerifier(cache *EvalVerifierCache) (*CachedVerifier, error) {
	if err := ValidateEvalVerifierCache(cache); err != nil {
		return nil, err
	}
	entries := make(map[string]VerifierVerdict, len(cache.Entries))
	for _, entry := range cache.Entries {
		entries[entry.RequestSHA256] = VerifierVerdict(entry.Verdict)
	}
	return &CachedVerifier{promptVersion: cache.PromptVersion, entries: entries}, nil
}

func (c *CachedVerifier) Verify(ctx context.Context, input VerifierInput) (VerifierResult, error) {
	if err := ctx.Err(); err != nil {
		return VerifierResult{}, contextVerifierError(err)
	}
	if strings.TrimSpace(input.Query) == "" || len(input.Candidates) == 0 || len(input.Candidates) > MaxVerifierTopN {
		return VerifierResult{}, &VerifierError{Code: CodeVerifierInvalidInput}
	}
	key := VerifierRequestSHA256(input, c.promptVersion)
	c.mu.Lock()
	c.calls++
	verdict, ok := c.entries[key]
	if !ok {
		c.misses++
	}
	c.mu.Unlock()
	if !ok {
		return VerifierResult{}, &VerifierError{Code: CodeVerifierCacheMiss}
	}
	return VerifierResult{Verdict: verdict}, nil
}

func (c *CachedVerifier) CallCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *CachedVerifier) MissCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.misses
}
