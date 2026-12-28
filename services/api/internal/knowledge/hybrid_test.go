package knowledge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

type fakeHybridStore struct {
	mu           sync.Mutex
	profiles     []embedding.Profile
	fts          []ftsCandidate
	vectors      []vectorCandidate
	rows         []Result
	ftsErr       error
	vectorErr    error
	fetchErr     error
	vectorCalled int
	fetchIDs     []uuid.UUID
	searchLimit  int
}

func (s *fakeHybridStore) LoadExecutionContext(context.Context, string) (ExecutionContext, error) {
	return ExecutionContext{}, nil
}

func (s *fakeHybridStore) SearchPublishedChunks(context.Context, uuid.UUID, string, int) ([]Result, error) {
	return nil, nil
}

func (s *fakeHybridStore) SearchPublishedChunksAllUnits(context.Context, string, int) ([]Result, error) {
	return nil, nil
}

func (s *fakeHybridStore) ActiveEmbeddingProfiles(context.Context) ([]embedding.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]embedding.Profile(nil), s.profiles...), nil
}

func (s *fakeHybridStore) SearchPublishedChunksRanked(_ context.Context, _ *uuid.UUID, _ string, limit int) ([]ftsCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.searchLimit = limit
	return append([]ftsCandidate(nil), s.fts...), s.ftsErr
}

func (s *fakeHybridStore) SearchPublishedChunkVectors(_ context.Context, _ *uuid.UUID, profile embedding.Profile, _ []float32, _ int) ([]vectorCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vectorCalled++
	if s.vectorErr != nil {
		return nil, s.vectorErr
	}
	for _, candidate := range s.vectors {
		if candidate.ChunkID != uuid.Nil {
			return append([]vectorCandidate(nil), s.vectors...), nil
		}
	}
	_ = profile
	return nil, nil
}

func (s *fakeHybridStore) FetchPublishedChunksByIDs(_ context.Context, _ *uuid.UUID, ids []uuid.UUID) ([]Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetchIDs = append([]uuid.UUID(nil), ids...)
	if s.fetchErr != nil {
		return nil, s.fetchErr
	}
	return append([]Result(nil), s.rows...), nil
}

func testHybridProfile(id, provider, model, role string) embedding.Profile {
	return embedding.Profile{
		ID: id, Provider: provider, Model: model, Dimension: embedding.Dimensions,
		Role: role, AdapterVersion: embedding.AdapterVersion,
	}
}

func constantVector() []float32 {
	vector := make([]float32, embedding.Dimensions)
	vector[0] = 1
	return vector
}

func TestFuseRRFEqualWeightDeterministicTiesAndLimit(t *testing.T) {
	idA, idB, idC := uuid.New(), uuid.New(), uuid.New()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	fts := []ftsCandidate{
		{ChunkID: idA, PublishedAt: now, Sequence: 1},
		{ChunkID: idB, PublishedAt: now, Sequence: 2},
	}
	vec := []vectorCandidate{
		{ChunkID: idB, PublishedAt: now, Sequence: 2},
		{ChunkID: idC, PublishedAt: now, Sequence: 3},
	}
	fused := FuseRRF(fts, vec, 10)
	if len(fused) != 3 {
		t.Fatalf("fused = %+v", fused)
	}
	// A: 1/61, B: 1/62 + 1/61, C: 1/62 -> B first.
	if fused[0].ChunkID != idB || fused[1].ChunkID != idA || fused[2].ChunkID != idC {
		t.Fatalf("fused order = %+v", fused)
	}
	if fused[0].FTSRank != 2 || fused[0].VecRank != 1 || fused[1].FTSRank != 1 || fused[1].VecRank != 0 {
		t.Fatalf("fused ranks = %+v", fused)
	}
	wantB := 1.0/61.0 + 1.0/62.0
	if diff := fused[0].Score - wantB; diff < -1e-12 || diff > 1e-12 {
		t.Fatalf("RRF score = %v want %v", fused[0].Score, wantB)
	}
	// Equal scores tie-break deterministically on FTS rank, vector rank,
	// published time, sequence, and chunk ID.
	firstID, secondID := uuid.MustParse("00000000-0000-0000-0000-000000000001"), uuid.MustParse("00000000-0000-0000-0000-000000000002")
	tieFTS := []ftsCandidate{{ChunkID: secondID, PublishedAt: now, Sequence: 2}, {ChunkID: firstID, PublishedAt: now, Sequence: 1}}
	tieVec := []vectorCandidate{{ChunkID: firstID, PublishedAt: now, Sequence: 1}, {ChunkID: secondID, PublishedAt: now, Sequence: 2}}
	for iteration := 0; iteration < 10; iteration++ {
		tied := FuseRRF(tieFTS, tieVec, 10)
		if len(tied) != 2 || tied[0].ChunkID != secondID || tied[1].ChunkID != firstID {
			t.Fatalf("tie order iteration %d = %+v", iteration, tied)
		}
	}
	limited := FuseRRF(fts, vec, 1)
	if len(limited) != 1 || limited[0].ChunkID != idB {
		t.Fatalf("limited = %+v", limited)
	}
	if empty := FuseRRF(nil, nil, 5); len(empty) != 0 {
		t.Fatalf("empty fused = %+v", empty)
	}
}

func TestHybridSearchFallbackTimeoutAndFloor(t *testing.T) {
	primary := testHybridProfile(embPrimaryID, "voyage", embedding.VoyageLiteModel, embedding.RolePrimary)
	fallback := testHybridProfile(embFallbackID, "neuralwatt", embedding.QwenFallbackModel, embedding.RoleFallback)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ftsID, vectorID := uuid.New(), uuid.New()
	fts := []ftsCandidate{{ChunkID: ftsID, DocumentID: uuid.New(), Title: "FTS", Content: "fts", Score: 0.9, PublishedAt: now, Sequence: 1}}
	rows := []Result{{ChunkID: ftsID, Title: "FTS", Content: "fts", Score: 0.9}, {ChunkID: vectorID, Title: "Vec", Content: "vec"}}

	newStore := func() *fakeHybridStore {
		return &fakeHybridStore{
			profiles: []embedding.Profile{primary, fallback},
			fts:      fts,
			vectors:  []vectorCandidate{{ChunkID: vectorID, Distance: 0.1, PublishedAt: now, Sequence: 2}},
			rows:     rows,
		}
	}
	queryCalls := map[string]int{}
	providersWith := func(primaryErr error, fallbackErr error, blockPrimary bool, blockFallback bool) embedding.ProviderFactory {
		queryCalls = map[string]int{}
		return embedding.NewFakeProviders(map[string]embedding.Embedder{
			embPrimaryID: &embedding.FakeEmbedder{ProfileValue: primary, Query: func(ctx context.Context, _ string) ([]float32, error) {
				queryCalls[embPrimaryID]++
				if blockPrimary {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				if primaryErr != nil {
					return nil, primaryErr
				}
				return constantVector(), nil
			}},
			embFallbackID: &embedding.FakeEmbedder{ProfileValue: fallback, Query: func(ctx context.Context, _ string) ([]float32, error) {
				queryCalls[embFallbackID]++
				if blockFallback {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				if fallbackErr != nil {
					return nil, fallbackErr
				}
				return constantVector(), nil
			}},
		})
	}

	t.Run("hybrid fuses fts and vector candidates", func(t *testing.T) {
		store := newStore()
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(nil, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 2 {
			t.Fatalf("results = %+v err=%v", results, err)
		}
		if store.searchLimit != EmbeddingCandidatePool || store.vectorCalled != 1 || len(store.fetchIDs) != 2 {
			t.Fatalf("search limits = %d vec=%d fetch=%v", store.searchLimit, store.vectorCalled, store.fetchIDs)
		}
		if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 0 {
			t.Fatalf("query calls = %+v", queryCalls)
		}
		for _, result := range results {
			if result.Score <= 0 || result.Score > 2.0/61.0+1e-12 {
				t.Fatalf("fused score = %v", result.Score)
			}
		}
	})

	t.Run("no active profile returns fts ranking", func(t *testing.T) {
		store := newStore()
		store.profiles = nil
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, Providers: providersWith(nil, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 1 || results[0].Score != 0.9 || results[0].ChunkID != ftsID {
			t.Fatalf("results = %+v err=%v", results, err)
		}
	})

	t.Run("primary error falls back to fallback profile", func(t *testing.T) {
		store := newStore()
		primaryFailure := &embedding.ProviderError{Code: embedding.CodeProviderRateLimited, Retryable: true}
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(primaryFailure, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 2 {
			t.Fatalf("results = %+v err=%v", results, err)
		}
		if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 1 || store.vectorCalled != 1 {
			t.Fatalf("query calls = %+v vectors=%d", queryCalls, store.vectorCalled)
		}
	})

	t.Run("all providers failing degrades to fts", func(t *testing.T) {
		store := newStore()
		failure := errors.New("down")
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(failure, failure, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 1 || results[0].ChunkID != ftsID || results[0].Score != 0.9 {
			t.Fatalf("results = %+v err=%v", results, err)
		}
		if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 1 || store.vectorCalled != 0 {
			t.Fatalf("query calls = %+v vectors=%d", queryCalls, store.vectorCalled)
		}
	})

	t.Run("vector budget timeout degrades to fts", func(t *testing.T) {
		store := newStore()
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: 20 * time.Millisecond, Providers: providersWith(nil, nil, true, true)})
		started := time.Now()
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 1 || results[0].ChunkID != ftsID || results[0].Score != 0.9 {
			t.Fatalf("results = %+v err=%v", results, err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("timeout budget took %v", elapsed)
		}
		if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 0 {
			t.Fatalf("query calls = %+v", queryCalls)
		}
	})

	t.Run("vector sql failure degrades to fts without fallback profile", func(t *testing.T) {
		store := newStore()
		store.vectorErr = errors.New("vector query failed")
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(nil, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 1 || results[0].ChunkID != ftsID {
			t.Fatalf("results = %+v err=%v", results, err)
		}
		if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 0 {
			t.Fatalf("query calls = %+v", queryCalls)
		}
	})

	t.Run("fetch failure degrades to fts", func(t *testing.T) {
		store := newStore()
		store.fetchErr = errors.New("fetch failed")
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(nil, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 1 || results[0].ChunkID != ftsID {
			t.Fatalf("results = %+v err=%v", results, err)
		}
	})

	t.Run("fetch missing rows falls back to fts", func(t *testing.T) {
		store := newStore()
		store.rows = nil
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(nil, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil || len(results) != 1 || results[0].ChunkID != ftsID {
			t.Fatalf("results = %+v err=%v", results, err)
		}
	})

	t.Run("fts error is returned", func(t *testing.T) {
		store := newStore()
		store.ftsErr = errors.New("fts failed")
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(nil, nil, false, false)})
		if _, err := service.searchScoped(context.Background(), uuid.New(), "query", 5); err == nil {
			t.Fatal("fts error was swallowed")
		}
	})

	t.Run("stock check keeps score ranking signal", func(t *testing.T) {
		store := newStore()
		service := NewServiceWithOptions(store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providersWith(nil, nil, false, false)})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 1)
		if err != nil || len(results) != 1 {
			t.Fatalf("limit results = %+v err=%v", results, err)
		}
		if results[0].Score <= 0 || results[0].ChunkID != ftsID {
			t.Fatalf("limited result = %+v", results[0])
		}
	})

	floor := 0.8
	withFloor := primary
	withFloor.MinCosineSimilarity = &floor
	if distance := normalizeProfileFloor(withFloor); distance == nil {
		t.Fatal("valid floor normalized to nil")
	} else if diff := *distance - 0.2; diff < -1e-12 || diff > 1e-12 {
		t.Fatalf("floor distance = %v", *distance)
	}
	if distance := normalizeProfileFloor(primary); distance != nil {
		t.Fatalf("nil floor normalized to %v", *distance)
	}
	invalidFloor := primary
	bad := 2.0
	invalidFloor.MinCosineSimilarity = &bad
	if distance := normalizeProfileFloor(invalidFloor); distance != nil {
		t.Fatalf("invalid floor normalized to %v", *distance)
	}
}

func TestFuseRRFWeightedOrderingAndValidation(t *testing.T) {
	idA, idB := uuid.New(), uuid.New()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	fts := []ftsCandidate{{ChunkID: idA, PublishedAt: now, Sequence: 1}, {ChunkID: idB, PublishedAt: now, Sequence: 2}}
	vec := []vectorCandidate{{ChunkID: idB, PublishedAt: now, Sequence: 2}, {ChunkID: idA, PublishedAt: now, Sequence: 1}}

	equal := FuseRRFWithWeights(fts, vec, 10, DefaultRRFWeights())
	if len(equal) != 2 || equal[0].ChunkID != idA || equal[1].ChunkID != idB {
		t.Fatalf("equal-weighted order changed: %+v", equal)
	}
	legacy := FuseRRF(fts, vec, 10)
	if len(legacy) != 2 || legacy[0].ChunkID != equal[0].ChunkID || legacy[0].Score != equal[0].Score {
		t.Fatalf("default weights changed legacy RRF: legacy=%+v equal=%+v", legacy, equal)
	}

	vectorHeavy := FuseRRFWithWeights(fts, vec, 10, RRFWeights{FTS: 1, Vector: 3})
	if len(vectorHeavy) != 2 || vectorHeavy[0].ChunkID != idB || vectorHeavy[1].ChunkID != idA {
		t.Fatalf("vector-heavy order = %+v", vectorHeavy)
	}
	wantB := 1.0/62.0 + 3.0/61.0
	if diff := vectorHeavy[0].Score - wantB; diff < -1e-12 || diff > 1e-12 {
		t.Fatalf("vector-heavy score = %v want %v", vectorHeavy[0].Score, wantB)
	}

	ftsHeavy := FuseRRFWithWeights(fts, vec, 10, RRFWeights{FTS: 3, Vector: 1})
	if len(ftsHeavy) != 2 || ftsHeavy[0].ChunkID != idA || ftsHeavy[1].ChunkID != idB {
		t.Fatalf("fts-heavy order = %+v", ftsHeavy)
	}
	zero := FuseRRFWithWeights(fts, vec, 10, RRFWeights{FTS: 0, Vector: 0})
	if len(zero) != 2 || zero[0].Score != 0 || zero[1].Score != 0 || zero[0].ChunkID != idA {
		t.Fatalf("zero weights = %+v", zero)
	}
	for _, invalid := range []RRFWeights{
		{FTS: -1, Vector: 1}, {FTS: 1, Vector: -0.1},
	} {
		if invalid.Validate() == nil {
			t.Fatalf("negative weights accepted: %+v", invalid)
		}
	}
	invalidFallback := FuseRRFWithWeights(fts, vec, 10, RRFWeights{FTS: -1, Vector: 1})
	if invalidFallback[0].ChunkID != idA || invalidFallback[1].ChunkID != idB {
		t.Fatalf("invalid weights did not fall back to defaults: %+v", invalidFallback)
	}
}

func TestRuntimeRRFWeightsAlterHybridRankingPredictably(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	idA, idB := uuid.New(), uuid.New()
	profile := testHybridProfile(embPrimaryID, "voyage", embedding.VoyageLiteModel, embedding.RolePrimary)
	newStore := func() *fakeHybridStore {
		return &fakeHybridStore{
			profiles: []embedding.Profile{profile},
			fts: []ftsCandidate{
				{ChunkID: idA, DocumentID: uuid.New(), Title: "A", Content: "a", Score: 0.9, PublishedAt: now, Sequence: 1},
				{ChunkID: idB, DocumentID: uuid.New(), Title: "B", Content: "b", Score: 0.5, PublishedAt: now, Sequence: 2},
			},
			vectors: []vectorCandidate{
				{ChunkID: idB, Distance: 0.1, PublishedAt: now, Sequence: 2},
				{ChunkID: idA, Distance: 0.2, PublishedAt: now, Sequence: 1},
			},
			rows: []Result{
				{ChunkID: idA, DocumentID: uuid.New(), Title: "A", Content: "a"},
				{ChunkID: idB, DocumentID: uuid.New(), Title: "B", Content: "b"},
			},
		}
	}
	providers := embedding.NewFakeProviders(map[string]embedding.Embedder{
		embPrimaryID: &embedding.FakeEmbedder{ProfileValue: profile, Query: func(context.Context, string) ([]float32, error) {
			return constantVector(), nil
		}},
	})
	search := func(weights *RRFWeights) []Result {
		service := NewServiceWithOptions(newStore(), nil, ServiceOptions{
			EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providers, RRFWeights: weights,
		})
		results, err := service.searchScoped(context.Background(), uuid.New(), "query", 5)
		if err != nil {
			t.Fatal(err)
		}
		return results
	}

	defaultResults := search(nil)
	if len(defaultResults) != 2 || defaultResults[0].ChunkID != idA || defaultResults[1].ChunkID != idB {
		t.Fatalf("default RRF ranking changed: %+v", defaultResults)
	}
	equalResults := search(&RRFWeights{FTS: 1, Vector: 1})
	if len(equalResults) != 2 || equalResults[0].ChunkID != defaultResults[0].ChunkID || equalResults[0].Score != defaultResults[0].Score {
		t.Fatalf("explicit 1/1 weights changed default: %+v vs %+v", equalResults, defaultResults)
	}
	vectorHeavy := search(&RRFWeights{FTS: 1, Vector: 3})
	if len(vectorHeavy) != 2 || vectorHeavy[0].ChunkID != idB || vectorHeavy[1].ChunkID != idA {
		t.Fatalf("runtime vector-heavy ranking = %+v", vectorHeavy)
	}
	if vectorHeavy[0].Score <= defaultResults[0].Score {
		t.Fatalf("vector-heavy score did not reflect weight: default=%v weighted=%v", defaultResults[0].Score, vectorHeavy[0].Score)
	}
}
