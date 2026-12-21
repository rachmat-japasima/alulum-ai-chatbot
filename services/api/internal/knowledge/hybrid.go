package knowledge

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const DefaultVectorBudget = 2 * time.Second

type ServiceOptions struct {
	EmbeddingEnabled bool
	VectorBudget     time.Duration
	Providers        embedding.ProviderFactory
}

type ftsCandidate struct {
	ChunkID         uuid.UUID
	DocumentID      uuid.UUID
	Title           string
	Content         string
	Score           float64
	EducationUnitID uuid.UUID
	PublishedAt     time.Time
	Sequence        int
}

type vectorCandidate struct {
	ChunkID     uuid.UUID
	Distance    float64
	PublishedAt time.Time
	Sequence    int
}

type HybridStore interface {
	ActiveEmbeddingProfiles(ctx context.Context) ([]embedding.Profile, error)
	SearchPublishedChunksRanked(ctx context.Context, unitID *uuid.UUID, query string, limit int) ([]ftsCandidate, error)
	SearchPublishedChunkVectors(ctx context.Context, unitID *uuid.UUID, profile embedding.Profile, queryVector []float32, limit int) ([]vectorCandidate, error)
	FetchPublishedChunksByIDs(ctx context.Context, unitID *uuid.UUID, chunkIDs []uuid.UUID) ([]Result, error)
}

type FusedCandidate struct {
	ChunkID     uuid.UUID
	Score       float64
	FTSRank     int
	VecRank     int
	PublishedAt time.Time
	Sequence    int
}

// FuseRRF applies equal-weight reciprocal rank fusion (k=60) and the
// deterministic ordering required by Gate 3A.
func FuseRRF(fts []ftsCandidate, vec []vectorCandidate, limit int) []FusedCandidate {
	type accumulated struct {
		candidate FusedCandidate
	}
	byID := make(map[uuid.UUID]*accumulated, len(fts)+len(vec))
	for index, item := range fts {
		rank := index + 1
		acc := byID[item.ChunkID]
		if acc == nil {
			acc = &accumulated{candidate: FusedCandidate{ChunkID: item.ChunkID, PublishedAt: item.PublishedAt, Sequence: item.Sequence}}
			byID[item.ChunkID] = acc
		}
		acc.candidate.Score += 1.0 / float64(EmbeddingRRFK+rank)
		if acc.candidate.FTSRank == 0 || rank < acc.candidate.FTSRank {
			acc.candidate.FTSRank = rank
		}
	}
	for index, item := range vec {
		rank := index + 1
		acc := byID[item.ChunkID]
		if acc == nil {
			acc = &accumulated{candidate: FusedCandidate{ChunkID: item.ChunkID, PublishedAt: item.PublishedAt, Sequence: item.Sequence}}
			byID[item.ChunkID] = acc
		}
		acc.candidate.Score += 1.0 / float64(EmbeddingRRFK+rank)
		if acc.candidate.VecRank == 0 || rank < acc.candidate.VecRank {
			acc.candidate.VecRank = rank
		}
	}
	fused := make([]FusedCandidate, 0, len(byID))
	for _, acc := range byID {
		fused = append(fused, acc.candidate)
	}
	sort.SliceStable(fused, func(i, j int) bool {
		a, b := fused[i], fused[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if rankLess(a.FTSRank, b.FTSRank) {
			return true
		}
		if rankLess(b.FTSRank, a.FTSRank) {
			return false
		}
		if rankLess(a.VecRank, b.VecRank) {
			return true
		}
		if rankLess(b.VecRank, a.VecRank) {
			return false
		}
		if !a.PublishedAt.Equal(b.PublishedAt) {
			return a.PublishedAt.After(b.PublishedAt)
		}
		if a.Sequence != b.Sequence {
			return a.Sequence < b.Sequence
		}
		return uuidLess(a.ChunkID, b.ChunkID)
	})
	if limit >= 0 && len(fused) > limit {
		fused = fused[:limit]
	}
	return fused
}

func rankLess(a, b int) bool {
	if a == b {
		return false
	}
	if a == 0 {
		return false
	}
	if b == 0 {
		return true
	}
	return a < b
}

func uuidLess(a, b uuid.UUID) bool {
	for index := range a {
		if a[index] != b[index] {
			return a[index] < b[index]
		}
	}
	return false
}

func ftsCandidatesToResults(candidates []ftsCandidate, limit int) []Result {
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	results := make([]Result, 0, len(candidates))
	for _, item := range candidates {
		results = append(results, Result{
			ChunkID: item.ChunkID, DocumentID: item.DocumentID, Title: item.Title,
			Content: item.Content, Score: item.Score, EducationUnitID: item.EducationUnitID,
		})
	}
	return results
}

// hybridResults is shared by runtime retrieval and the real-corpus evaluator.
// It preserves the runtime fallback contract: empty vector candidates, an
// empty fused set, or a failed evidence hydration return the original FTS
// ranking and scores.
func hybridResults(ctx context.Context, store HybridStore, unitID *uuid.UUID, fts []ftsCandidate, vec []vectorCandidate, limit int) ([]Result, bool) {
	fallback := func() []Result {
		return ftsCandidatesToResults(fts, limit)
	}
	if len(vec) == 0 {
		return fallback(), false
	}
	fused := FuseRRF(fts, vec, limit)
	if len(fused) == 0 {
		return fallback(), false
	}
	ids := make([]uuid.UUID, 0, len(fused))
	for _, item := range fused {
		ids = append(ids, item.ChunkID)
	}
	rows, err := store.FetchPublishedChunksByIDs(ctx, unitID, ids)
	if err != nil {
		return fallback(), false
	}
	byID := make(map[uuid.UUID]Result, len(rows))
	for _, row := range rows {
		byID[row.ChunkID] = row
	}
	results := make([]Result, 0, len(fused))
	for _, item := range fused {
		row, ok := byID[item.ChunkID]
		if !ok {
			continue
		}
		row.Score = item.Score
		results = append(results, row)
	}
	if len(results) == 0 {
		return fallback(), false
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, true
}

// normalizeProfileFloor converts min_cosine_similarity into the maximum
// accepted cosine distance. A nil floor disables rejection.
func normalizeProfileFloor(profile embedding.Profile) *float64 {
	if profile.MinCosineSimilarity == nil {
		return nil
	}
	floor := *profile.MinCosineSimilarity
	if math.IsNaN(floor) || math.IsInf(floor, 0) || floor < -1 || floor > 1 {
		return nil
	}
	maxDistance := 1 - floor
	return &maxDistance
}
