package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

type Service struct {
	store   Store
	access  PrincipalLoader
	options ServiceOptions
}

func NewService(store Store, accessService PrincipalLoader) *Service {
	return NewServiceWithOptions(store, accessService, ServiceOptions{})
}

func NewServiceWithOptions(store Store, accessService PrincipalLoader, options ServiceOptions) *Service {
	if options.VectorBudget <= 0 {
		options.VectorBudget = DefaultVectorBudget
	}
	weights := normalizeRRFWeights(options.RRFWeights)
	options.RRFWeights = &weights
	return &Service{store: store, access: accessService, options: options}
}

func (s *Service) verifierRun() verifierRun {
	return verifierRun{
		Enabled:  s.options.VerifierEnabled,
		Verifier: s.options.Verifier,
		TopN:     s.options.VerifierTopN,
		Timeout:  s.options.VerifierTimeout,
		Identity: s.options.VerifierIdentity,
		Observer: s.options.VerifierObserver,
	}
}

func (s *Service) Search(ctx context.Context, request SearchRequest) (SearchResponse, error) {
	request.Query = strings.TrimSpace(request.Query)
	if !validRequestID(request.RequestID) {
		return SearchResponse{}, fmt.Errorf("%w: request_id must contain 1 to 128 characters without leading or trailing whitespace", ErrInvalidRequest)
	}
	if request.Query == "" || utf8.RuneCountInString(request.Query) > MaxQueryRunes {
		return SearchResponse{}, fmt.Errorf("%w: query is required and must not exceed %d characters", ErrInvalidRequest, MaxQueryRunes)
	}
	if request.Limit < 1 || request.Limit > MaxResults {
		return SearchResponse{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidRequest, MaxResults)
	}

	execution, err := s.store.LoadExecutionContext(ctx, request.RequestID)
	if err != nil {
		return SearchResponse{}, err
	}
	if execution.ExecutionStatus != "running" {
		return SearchResponse{}, ErrRunNotActive
	}
	if execution.ConversationStatus != "active" {
		return SearchResponse{}, ErrScopeForbidden
	}
	if !containsTool(execution.AllowedTools, SearchTool) {
		return SearchResponse{}, ErrToolNotAllowed
	}

	var results []Result
	switch {
	case execution.ChannelKey == "web" && execution.ChannelType == "web":
		if execution.OwnerUserID == nil || execution.EducationUnitID == nil {
			return SearchResponse{}, ErrScopeForbidden
		}
		principal, err := s.access.Principal(ctx, *execution.OwnerUserID)
		if err != nil || principal.UserID != *execution.OwnerUserID {
			return SearchResponse{}, ErrScopeForbidden
		}
		if !principal.AllowsUnit(PermissionRead, *execution.EducationUnitID) {
			return SearchResponse{}, ErrScopeForbidden
		}
		results, err = s.searchScoped(ctx, *execution.EducationUnitID, request.Query, request.Limit)
		if err != nil {
			return SearchResponse{}, err
		}
	case execution.ChannelKey == "whatsapp" && execution.ChannelType == "whatsapp" && execution.ChannelProvider == "waha":
		if execution.OwnerUserID != nil || execution.EducationUnitID != nil || execution.ContactID == nil {
			return SearchResponse{}, ErrScopeForbidden
		}
		if !validatedAllUnits(execution.RunMetadata) {
			return SearchResponse{}, ErrScopeForbidden
		}
		results, err = s.searchScoped(ctx, uuid.Nil, request.Query, request.Limit)
		if err != nil {
			return SearchResponse{}, err
		}
	default:
		return SearchResponse{}, ErrScopeForbidden
	}
	if len(results) > request.Limit {
		results = results[:request.Limit]
	}
	for index := range results {
		results[index].Content = truncateRunes(results[index].Content, MaxContentRunes)
		results[index].Title = truncateRunes(results[index].Title, 300)
	}
	return SearchResponse{Results: results}, nil
}

func validatedAllUnits(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var metadata struct {
		ValidatedScope struct {
			Type string `json:"type"`
		} `json:"validated_scope"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return false
	}
	return metadata.ValidatedScope.Type == "all_units"
}

func validRequestID(value string) bool {
	if value == "" || utf8.RuneCountInString(value) > 128 {
		return false
	}
	first, _ := utf8.DecodeRuneInString(value)
	last, _ := utf8.DecodeLastRuneInString(value)
	return !unicode.IsSpace(first) && !unicode.IsSpace(last)
}

func containsTool(tools []string, target string) bool {
	for _, tool := range tools {
		if tool == target {
			return true
		}
	}
	return false
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

func (s *Service) searchScoped(ctx context.Context, scope uuid.UUID, query string, limit int) ([]Result, error) {
	run := s.verifierRun()
	fetchLimit := run.candidateLimit(limit)
	var results []Result
	var err error
	if !s.options.EmbeddingEnabled {
		results, err = s.searchFTS(ctx, scope, query, fetchLimit)
	} else if hybridStore, ok := s.store.(HybridStore); !ok {
		results, err = s.searchFTS(ctx, scope, query, fetchLimit)
	} else {
		var unitID *uuid.UUID
		if scope != uuid.Nil {
			unitID = &scope
		}
		results, err = s.searchHybrid(ctx, hybridStore, scope, unitID, query, fetchLimit)
	}
	if err != nil {
		return nil, err
	}
	// When the semantic verifier is enabled every retrieval path passes
	// through it before final truncation; failures are fail-closed empty and
	// never fall back to unfiltered FTS or hybrid candidates.
	return run.apply(ctx, query, results, limit), nil
}

func (s *Service) searchFTS(ctx context.Context, scope uuid.UUID, query string, limit int) ([]Result, error) {
	if scope == uuid.Nil {
		return s.store.SearchPublishedChunksAllUnits(ctx, query, limit)
	}
	return s.store.SearchPublishedChunks(ctx, scope, query, limit)
}

type ftsSearchResult struct {
	candidates []ftsCandidate
	err        error
}

func (s *Service) searchHybrid(ctx context.Context, store HybridStore, scope uuid.UUID, unitID *uuid.UUID, query string, limit int) ([]Result, error) {
	ftsChannel := make(chan ftsSearchResult, 1)
	go func() {
		candidates, err := store.SearchPublishedChunksRanked(ctx, unitID, query, EmbeddingCandidatePool)
		ftsChannel <- ftsSearchResult{candidates: candidates, err: err}
	}()

	vectorCandidates := s.queryVectorCandidates(ctx, store, unitID, query)
	fts := <-ftsChannel
	if fts.err != nil {
		return nil, fts.err
	}
	results, _ := hybridResultsWithWeights(ctx, store, unitID, fts.candidates, vectorCandidates, limit, normalizeRRFWeights(s.options.RRFWeights))
	return results, nil
}

func (s *Service) queryVectorCandidates(ctx context.Context, store HybridStore, unitID *uuid.UUID, query string) []vectorCandidate {
	if s.options.Providers == nil {
		return nil
	}
	profiles, err := store.ActiveEmbeddingProfiles(ctx)
	if err != nil || len(profiles) == 0 {
		return nil
	}
	budgetCtx, cancel := context.WithTimeout(ctx, s.options.VectorBudget)
	defer cancel()
	for _, profile := range profiles {
		if budgetCtx.Err() != nil {
			return nil
		}
		embedder, err := s.options.Providers.ForProfile(profile)
		if err != nil {
			continue
		}
		vector, err := embedder.EmbedQuery(budgetCtx, query)
		if err != nil {
			continue
		}
		normalized, err := embedding.ValidateVector(vector)
		if err != nil {
			continue
		}
		candidates, err := store.SearchPublishedChunkVectors(budgetCtx, unitID, profile, normalized, EmbeddingCandidatePool)
		if err != nil {
			return nil
		}
		if len(candidates) == 0 {
			return nil
		}
		return candidates
	}
	return nil
}
