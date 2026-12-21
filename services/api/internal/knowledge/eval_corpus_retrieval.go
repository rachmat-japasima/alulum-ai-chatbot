package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

type evalRetrieval struct {
	ids     []uuid.UUID
	scores  []float64
	path    string
	outcome string
}

func evaluateEvalCorpusModes(ctx context.Context, client *database.Client, manifest EvalCorpusManifest, cache *EvalVectorCache, asOf time.Time, manifestSHA string, vectorBudget time.Duration) ([]EvalCorpusModeReport, error) {
	store := NewPostgresStore(client.DB)
	queryVectors := make(map[string]map[string][]float32, len(cache.Profiles))
	for _, profile := range cache.Profiles {
		byQuestion := make(map[string][]float32, len(profile.Queries))
		for _, item := range profile.Queries {
			byQuestion[item.QuestionID] = item.Vector
		}
		queryVectors[profile.ProfileID] = byQuestion
	}
	eligibleByQuestion := make(map[string]map[string]bool, len(manifest.Questions))
	for _, question := range manifest.Questions {
		eligible := make(map[string]bool)
		for _, chunk := range manifest.Chunks {
			if evalCorpusChunkEligible(chunk, question.UnitScope, asOf) {
				eligible[chunk.ID] = true
			}
		}
		eligibleByQuestion[question.ID] = eligible
	}

	modes := make([]EvalCorpusModeReport, 0, 1+3*len(manifest.Profiles))
	ftsReport, err := runEvalCorpusMode(ctx, manifest, manifestSHA, EvalCorpusModeFTSOnly, nil, eligibleByQuestion, func(question EvalCorpusQuestion) (evalRetrieval, float64, error) {
		return retrieveEvalFTS(ctx, store, question)
	})
	if err != nil {
		return nil, err
	}
	modes = append(modes, ftsReport)

	for _, profile := range manifest.Profiles {
		profile := profile
		profileVectors := queryVectors[profile.ID]
		if len(profileVectors) != len(manifest.Questions) {
			return nil, fmt.Errorf("frozen query vectors are incomplete for profile %s", profile.ID)
		}
		rawProfile := profile
		rawProfile.MinCosineSimilarity = nil
		rawReport, err := runEvalCorpusMode(ctx, manifest, manifestSHA, EvalCorpusModeVectorRaw, &profile, eligibleByQuestion, func(question EvalCorpusQuestion) (evalRetrieval, float64, error) {
			return retrieveEvalVector(ctx, store, question, rawProfile, profileVectors[question.ID], evalMaxRetrievalResults)
		})
		if err != nil {
			return nil, err
		}
		modes = append(modes, rawReport)

		flooredReport, err := runEvalCorpusMode(ctx, manifest, manifestSHA, EvalCorpusModeVectorWithFloor, &profile, eligibleByQuestion, func(question EvalCorpusQuestion) (evalRetrieval, float64, error) {
			return retrieveEvalVector(ctx, store, question, profile, profileVectors[question.ID], evalMaxRetrievalResults)
		})
		if err != nil {
			return nil, err
		}
		modes = append(modes, flooredReport)

		hybridReport, err := runEvalCorpusMode(ctx, manifest, manifestSHA, EvalCorpusModeHybridWithFloor, &profile, eligibleByQuestion, func(question EvalCorpusQuestion) (evalRetrieval, float64, error) {
			return retrieveEvalHybrid(ctx, store, question, profile, profileVectors[question.ID], vectorBudget)
		})
		if err != nil {
			return nil, err
		}
		modes = append(modes, hybridReport)
	}
	return modes, nil
}

func runEvalCorpusMode(ctx context.Context, manifest EvalCorpusManifest, manifestSHA, mode string, profile *embedding.Profile, eligibleByQuestion map[string]map[string]bool, retrieve func(EvalCorpusQuestion) (evalRetrieval, float64, error)) (EvalCorpusModeReport, error) {
	report := EvalCorpusModeReport{Mode: mode}
	if profile != nil {
		report.ProfileID = profile.ID
		report.Provider = profile.Provider
		report.Model = profile.Model
		report.QueryFormat = evalProfileQueryFormat(*profile)
	}
	questions := make([]EvalCorpusQuestionReport, 0, len(manifest.Questions))
	for _, question := range manifest.Questions {
		retrieval, latencyMS, err := retrieve(question)
		if err != nil {
			return EvalCorpusModeReport{}, err
		}
		questions = append(questions, scoreEvalCorpusQuestion(question, mode, retrieval, eligibleByQuestion[question.ID], latencyMS))
	}
	report.Questions = questions
	report.Metrics = aggregateEvalCorpusMetrics(manifest.Questions, questions, manifestSHA, mode, "all")
	report.Buckets = make(map[string]EvalCorpusMetrics, len(evalBuckets))
	for _, bucket := range sortedStringKeys(evalBuckets) {
		bucketQuestions := make([]EvalCorpusQuestion, 0)
		for _, question := range manifest.Questions {
			if question.Bucket == bucket {
				bucketQuestions = append(bucketQuestions, question)
			}
		}
		report.Buckets[bucket] = aggregateEvalCorpusMetrics(bucketQuestions, questions, manifestSHA, mode, "bucket:"+bucket)
	}
	report.Splits = make(map[string]EvalCorpusMetrics, 2)
	for _, split := range []string{"dev", "test"} {
		splitQuestions := make([]EvalCorpusQuestion, 0)
		for _, question := range manifest.Questions {
			if question.Split == split {
				splitQuestions = append(splitQuestions, question)
			}
		}
		report.Splits[split] = aggregateEvalCorpusMetrics(splitQuestions, questions, manifestSHA, mode, "split:"+split)
	}
	report.Latency = summarizeEvalLatency(questions)
	return report, nil
}

func retrieveEvalFTS(ctx context.Context, store *PostgresStore, question EvalCorpusQuestion) (evalRetrieval, float64, error) {
	unitID := evalQuestionUnit(question)
	started := time.Now()
	var results []Result
	var err error
	if unitID == nil {
		results, err = store.SearchPublishedChunksAllUnits(ctx, question.Question, evalMaxRetrievalResults)
	} else {
		results, err = store.SearchPublishedChunks(ctx, *unitID, question.Question, evalMaxRetrievalResults)
	}
	latency := float64(time.Since(started).Microseconds()) / 1000
	if err != nil {
		return evalRetrieval{}, 0, err
	}
	ids := make([]uuid.UUID, 0, len(results))
	scores := make([]float64, 0, len(results))
	for _, result := range results {
		ids = append(ids, result.ChunkID)
		scores = append(scores, result.Score)
	}
	return evalRetrieval{ids: ids, scores: scores, path: "fts", outcome: evalRetrievalOutcome(ids, false)}, latency, nil
}

func retrieveEvalVector(ctx context.Context, store *PostgresStore, question EvalCorpusQuestion, profile embedding.Profile, queryVector []float32, limit int) (evalRetrieval, float64, error) {
	unitID := evalQuestionUnit(question)
	started := time.Now()
	candidates, err := store.SearchPublishedChunkVectors(ctx, unitID, profile, queryVector, limit)
	latency := float64(time.Since(started).Microseconds()) / 1000
	if err != nil {
		return evalRetrieval{}, 0, err
	}
	ids := make([]uuid.UUID, 0, len(candidates))
	scores := make([]float64, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.ChunkID)
		scores = append(scores, 1-candidate.Distance)
	}
	return evalRetrieval{ids: ids, scores: scores, path: "vector", outcome: evalRetrievalOutcome(ids, false)}, latency, nil
}

func retrieveEvalHybrid(ctx context.Context, store *PostgresStore, question EvalCorpusQuestion, profile embedding.Profile, queryVector []float32, vectorBudget time.Duration) (evalRetrieval, float64, error) {
	unitID := evalQuestionUnit(question)
	started := time.Now()
	fts, err := store.SearchPublishedChunksRanked(ctx, unitID, question.Question, EmbeddingCandidatePool)
	if err != nil {
		return evalRetrieval{}, 0, err
	}
	vectorCtx, cancel := context.WithTimeout(ctx, vectorBudget)
	vectorCandidates, vectorErr := store.SearchPublishedChunkVectors(vectorCtx, unitID, profile, queryVector, EmbeddingCandidatePool)
	cancel()
	if vectorErr != nil {
		if !errors.Is(vectorErr, context.DeadlineExceeded) && !errors.Is(vectorErr, context.Canceled) {
			return evalRetrieval{}, 0, vectorErr
		}
		vectorCandidates = nil
	}
	results, usedHybrid := hybridResults(ctx, store, unitID, fts, vectorCandidates, evalMaxRetrievalResults)
	latency := float64(time.Since(started).Microseconds()) / 1000
	ids := make([]uuid.UUID, 0, len(results))
	scores := make([]float64, 0, len(results))
	for _, result := range results {
		ids = append(ids, result.ChunkID)
		scores = append(scores, result.Score)
	}
	path := "fts_fallback"
	if usedHybrid {
		path = "hybrid"
	}
	return evalRetrieval{ids: ids, scores: scores, path: path, outcome: evalRetrievalOutcome(ids, !usedHybrid)}, latency, nil
}

func evalQuestionUnit(question EvalCorpusQuestion) *uuid.UUID {
	if question.UnitScope == "all_units" {
		return nil
	}
	parsed, _ := uuid.Parse(question.UnitScope)
	return &parsed
}

func evalRetrievalOutcome(ids []uuid.UUID, fallback bool) string {
	if fallback {
		if len(ids) == 0 {
			return "fallback_empty"
		}
		return "fallback_results"
	}
	if len(ids) == 0 {
		return "empty"
	}
	return "results"
}

func scoreEvalCorpusQuestion(question EvalCorpusQuestion, mode string, retrieval evalRetrieval, eligible map[string]bool, latencyMS float64) EvalCorpusQuestionReport {
	report := EvalCorpusQuestionReport{
		ID: question.ID, Split: question.Split, Bucket: question.Bucket,
		ExpectedOutcome: question.ExpectedOutcome, Mode: mode,
		RetrievalPath: retrieval.path, RetrievalOutcome: retrieval.outcome,
		ReturnedChunkIDs: make([]string, 0, len(retrieval.ids)),
		Ranks:            make([]int, 0, len(retrieval.ids)),
		Scores:           make([]float64, 0, len(retrieval.scores)),
		Empty:            len(retrieval.ids) == 0, LatencyMS: latencyMS,
	}
	for index, id := range retrieval.ids {
		idString := id.String()
		report.ReturnedChunkIDs = append(report.ReturnedChunkIDs, idString)
		report.Ranks = append(report.Ranks, index+1)
		if index < len(retrieval.scores) {
			report.Scores = append(report.Scores, retrieval.scores[index])
		}
		if !eligible[idString] {
			report.LeakageViolation = true
		}
	}
	if question.ExpectedOutcome != "ANSWER" {
		return report
	}
	gold := make(map[string]bool, len(question.ExpectedChunkIDs))
	for _, id := range question.ExpectedChunkIDs {
		gold[id] = true
	}
	matched := 0
	for index, id := range report.ReturnedChunkIDs {
		if index >= evalMaxRetrievalResults {
			break
		}
		if !gold[id] {
			continue
		}
		matched++
		if report.ReciprocalRank == 0 {
			report.ReciprocalRank = 1 / float64(index+1)
		}
	}
	if len(gold) > 0 {
		report.RecallAt5 = float64(matched) / float64(len(gold))
	}
	var dcg float64
	for index, id := range report.ReturnedChunkIDs {
		if index >= evalMaxRetrievalResults {
			break
		}
		if gold[id] {
			dcg += 1 / math.Log2(float64(index+2))
		}
	}
	idealCount := len(gold)
	if idealCount > evalMaxRetrievalResults {
		idealCount = evalMaxRetrievalResults
	}
	var idcg float64
	for index := 0; index < idealCount; index++ {
		idcg += 1 / math.Log2(float64(index+2))
	}
	if idcg > 0 {
		report.NDCGAt5 = dcg / idcg
	}
	return report
}

func aggregateEvalCorpusMetrics(questions []EvalCorpusQuestion, reports []EvalCorpusQuestionReport, manifestSHA, mode, group string) EvalCorpusMetrics {
	metrics := EvalCorpusMetrics{QuestionCount: len(questions)}
	if len(questions) == 0 {
		return metrics
	}
	byID := make(map[string]EvalCorpusQuestionReport, len(reports))
	for _, report := range reports {
		byID[report.ID] = report
	}
	recallSamples := make([]float64, 0)
	mrrSamples := make([]float64, 0)
	ndcgSamples := make([]float64, 0)
	emptySamples := make([]float64, 0)
	misleadingSamples := make([]float64, 0)
	var recallSum, mrrSum, ndcgSum float64
	for _, question := range questions {
		report := byID[question.ID]
		if report.LeakageViolation {
			metrics.LeakageViolations++
		}
		if question.ExpectedOutcome == "ANSWER" {
			metrics.AnswerCount++
			recallSamples = append(recallSamples, report.RecallAt5)
			mrrSamples = append(mrrSamples, report.ReciprocalRank)
			ndcgSamples = append(ndcgSamples, report.NDCGAt5)
			recallSum += report.RecallAt5
			mrrSum += report.ReciprocalRank
			ndcgSum += report.NDCGAt5
			continue
		}
		metrics.NoAnswerCount++
		empty := 0.0
		misleading := 0.0
		if report.Empty {
			empty = 1
		} else {
			misleading = 1
		}
		emptySamples = append(emptySamples, empty)
		misleadingSamples = append(misleadingSamples, misleading)
		metrics.NoAnswerEmptyRate += empty
		metrics.MisleadingEvidenceRate += misleading
	}
	if metrics.AnswerCount > 0 {
		metrics.RecallAt5 = recallSum / float64(metrics.AnswerCount)
		metrics.MRRAt5 = mrrSum / float64(metrics.AnswerCount)
		metrics.NDCGAt5 = ndcgSum / float64(metrics.AnswerCount)
	}
	if metrics.NoAnswerCount > 0 {
		metrics.NoAnswerEmptyRate /= float64(metrics.NoAnswerCount)
		metrics.MisleadingEvidenceRate /= float64(metrics.NoAnswerCount)
	}
	seed1, seed2 := evalBootstrapSeedsForGroup(manifestSHA, mode, group)
	metrics.RecallAt5CI95 = bootstrapMeanCI(recallSamples, seed1, seed2)
	metrics.MRRAt5CI95 = bootstrapMeanCI(mrrSamples, seed1^0x9e3779b97f4a7c15, seed2)
	metrics.NDCGAt5CI95 = bootstrapMeanCI(ndcgSamples, seed1, seed2^0xd1b54a32d192ed03)
	metrics.NoAnswerEmptyRateCI95 = bootstrapMeanCI(emptySamples, seed1^0x94d049bb133111eb, seed2)
	metrics.MisleadingEvidenceRateCI95 = bootstrapMeanCI(misleadingSamples, seed1, seed2^0xbf58476d1ce4e5b9)
	return metrics
}

func evalBootstrapSeedsForGroup(manifestSHA, mode, group string) (uint64, uint64) {
	digest := sha256.Sum256([]byte(manifestSHA + "\x00" + mode + "\x00" + group))
	return binary.LittleEndian.Uint64(digest[0:8]), binary.LittleEndian.Uint64(digest[8:16])
}

func bootstrapMeanCI(samples []float64, seed1, seed2 uint64) EvalCorpusConfidenceInterval {
	if len(samples) == 0 {
		return EvalCorpusConfidenceInterval{}
	}
	rng := rand.New(rand.NewPCG(seed1, seed2))
	means := make([]float64, evalBootstrapIterations)
	for iteration := range means {
		var sum float64
		for range samples {
			sum += samples[rng.IntN(len(samples))]
		}
		means[iteration] = sum / float64(len(samples))
	}
	sort.Float64s(means)
	lowerIndex := int(math.Floor(0.025 * float64(len(means))))
	upperIndex := int(math.Ceil(0.975*float64(len(means)))) - 1
	if lowerIndex < 0 {
		lowerIndex = 0
	}
	if upperIndex >= len(means) {
		upperIndex = len(means) - 1
	}
	return EvalCorpusConfidenceInterval{Lower: means[lowerIndex], Upper: means[upperIndex]}
}

func summarizeEvalLatency(reports []EvalCorpusQuestionReport) EvalCorpusLatency {
	values := make([]float64, 0, len(reports))
	for _, report := range reports {
		values = append(values, report.LatencyMS)
	}
	if len(values) == 0 {
		return EvalCorpusLatency{}
	}
	sort.Float64s(values)
	return EvalCorpusLatency{
		Count: len(values), P50MS: nearestRankPercentile(values, 0.50),
		P95MS: nearestRankPercentile(values, 0.95), MaxMS: values[len(values)-1],
	}
}

func nearestRankPercentile(sortedValues []float64, percentile float64) float64 {
	index := int(math.Ceil(percentile*float64(len(sortedValues)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sortedValues) {
		index = len(sortedValues) - 1
	}
	return sortedValues[index]
}
