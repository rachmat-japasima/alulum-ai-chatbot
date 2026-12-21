package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const (
	EvalManifestVersion = "1"
	evalMaxResults      = 5
	evalCandidatePool   = 20
)

type EvalQuestion struct {
	ID                   string   `json:"id"`
	Question             string   `json:"question"`
	UnitScope            string   `json:"unit_scope"`
	Bucket               string   `json:"bucket"`
	ExpectedOutcome      string   `json:"expected_outcome"`
	ExpectedChunkIDs     []string `json:"expected_chunk_ids"`
	ExpectedAnswerPoints []string `json:"expected_answer_points"`
}

type EvalFixtureChunk struct {
	ID             string  `json:"id"`
	DocumentID     string  `json:"document_id"`
	UnitID         string  `json:"unit_id"`
	Title          string  `json:"title"`
	Content        string  `json:"content"`
	DocumentStatus string  `json:"document_status"`
	VersionStatus  string  `json:"version_status"`
	Archived       bool    `json:"archived"`
	PublishedAt    *string `json:"published_at"`
	ValidFrom      *string `json:"valid_from"`
	ValidUntil     *string `json:"valid_until"`
	Sequence       int     `json:"sequence"`
}

type EvalFixtureManifest struct {
	ManifestVersion string              `json:"manifest_version"`
	FixtureOnly     bool                `json:"fixture_only"`
	LabelProvenance string              `json:"label_provenance"`
	AsOf            string              `json:"as_of"`
	CorpusHash      string              `json:"corpus_hash"`
	Profiles        []embedding.Profile `json:"profiles"`
	Questions       []EvalQuestion      `json:"questions"`
	Chunks          []EvalFixtureChunk  `json:"chunks"`
}

type EvalMetrics struct {
	QuestionCount          int     `json:"question_count"`
	AnswerCount            int     `json:"answer_count"`
	NoAnswerCount          int     `json:"no_answer_count"`
	RecallAt5              float64 `json:"recall_at_5"`
	MRRAt5                 float64 `json:"mrr_at_5"`
	NDCGAt5                float64 `json:"ndcg_at_5"`
	NoAnswerEmptyRate      float64 `json:"no_answer_empty_rate"`
	MisleadingEvidenceRate float64 `json:"misleading_evidence_rate_proxy"`
	LeakageViolations      int     `json:"leakage_violations"`
}

type EvalQuestionReport struct {
	ID               string    `json:"id"`
	Bucket           string    `json:"bucket"`
	ExpectedOutcome  string    `json:"expected_outcome"`
	ReturnedChunkIDs []string  `json:"returned_chunk_ids"`
	Scores           []float64 `json:"scores"`
	Empty            bool      `json:"empty"`
	RecallAt5        float64   `json:"recall_at_5"`
	ReciprocalRank   float64   `json:"reciprocal_rank"`
	NDCGAt5          float64   `json:"ndcg_at_5"`
	LeakageViolation bool      `json:"leakage_violation"`
}

type EvalModeReport struct {
	Mode      string                 `json:"mode"`
	ProfileID string                 `json:"profile_id,omitempty"`
	Provider  string                 `json:"provider,omitempty"`
	Model     string                 `json:"model,omitempty"`
	Metrics   EvalMetrics            `json:"metrics"`
	Buckets   map[string]EvalMetrics `json:"buckets"`
	Questions []EvalQuestionReport   `json:"questions"`
}

type EvalConstants struct {
	RRFK               int `json:"rrf_k"`
	CandidatePool      int `json:"candidate_pool"`
	MaxResults         int `json:"max_results"`
	ExpectedDimensions int `json:"expected_dimensions"`
}

type EvalReport struct {
	ManifestVersion string           `json:"manifest_version"`
	FixtureOnly     bool             `json:"fixture_only"`
	LabelProvenance string           `json:"label_provenance"`
	AsOf            string           `json:"as_of"`
	CorpusHash      string           `json:"corpus_hash"`
	ManifestSHA256  string           `json:"manifest_sha256"`
	Constants       EvalConstants    `json:"constants"`
	Modes           []EvalModeReport `json:"modes"`
	ReportSHA256    string           `json:"report_sha256"`
}

func RunFixtureEvaluationFile(path string) (EvalReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return EvalReport{}, err
	}
	return RunFixtureEvaluation(data)
}

func RunFixtureEvaluation(raw []byte) (EvalReport, error) {
	var manifest EvalFixtureManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return EvalReport{}, fmt.Errorf("decode evaluation fixture: %w", err)
	}
	manifestHash := sha256Hex(raw)
	if err := ValidateEvalFixtureManifest(&manifest); err != nil {
		return EvalReport{}, err
	}
	asOf, _ := time.Parse("2006-01-02", manifest.AsOf)
	evaluator := fixtureEvaluator{manifest: manifest, asOf: asOf}
	report := EvalReport{
		ManifestVersion: manifest.ManifestVersion,
		FixtureOnly:     manifest.FixtureOnly,
		LabelProvenance: manifest.LabelProvenance,
		AsOf:            manifest.AsOf,
		CorpusHash:      manifest.CorpusHash,
		ManifestSHA256:  manifestHash,
		Constants:       EvalConstants{RRFK: EmbeddingRRFK, CandidatePool: evalCandidatePool, MaxResults: evalMaxResults, ExpectedDimensions: embedding.Dimensions},
	}
	report.Modes = append(report.Modes, evaluator.runMode("fts_only", nil, "fts"))
	for _, profile := range manifest.Profiles {
		profileCopy := profile
		report.Modes = append(report.Modes, evaluator.runMode("vector_raw", &profileCopy, "vector_raw"))
		report.Modes = append(report.Modes, evaluator.runMode("vector_with_floor", &profileCopy, "vector_with_floor"))
		report.Modes = append(report.Modes, evaluator.runMode("hybrid", &profileCopy, "hybrid"))
	}
	canonical, err := json.Marshal(report)
	if err != nil {
		return EvalReport{}, err
	}
	report.ReportSHA256 = sha256Hex(canonical)
	return report, nil
}

func ValidateEvalFixtureManifest(manifest *EvalFixtureManifest) error {
	if manifest == nil {
		return errors.New("evaluation manifest is required")
	}
	if manifest.ManifestVersion != EvalManifestVersion {
		return fmt.Errorf("unsupported evaluation manifest version %q", manifest.ManifestVersion)
	}
	if !manifest.FixtureOnly {
		return errors.New("fixture-only harness refuses non-fixture manifests; real evaluation requires separate owner approval")
	}
	if strings.TrimSpace(manifest.LabelProvenance) == "" {
		return errors.New("label_provenance is required; labels must never be derived from retrieval")
	}
	if _, err := time.Parse("2006-01-02", manifest.AsOf); err != nil {
		return errors.New("as_of must use YYYY-MM-DD")
	}
	if len(manifest.Profiles) == 0 {
		return errors.New("at least one profile is required")
	}
	profileIDs := make(map[string]bool, len(manifest.Profiles))
	for index := range manifest.Profiles {
		profile := &manifest.Profiles[index]
		if err := profile.ParseSettings(); err != nil {
			return fmt.Errorf("profile %d settings are invalid", index)
		}
		if !profile.Valid() {
			return fmt.Errorf("profile %d is invalid", index)
		}
		if _, err := uuid.Parse(profile.ID); err != nil {
			return fmt.Errorf("profile %d id is invalid", index)
		}
		if profileIDs[profile.ID] {
			return fmt.Errorf("duplicate profile id %s", profile.ID)
		}
		profileIDs[profile.ID] = true
	}
	if len(manifest.Chunks) == 0 {
		return errors.New("fixture corpus is empty")
	}
	chunkByID := make(map[string]EvalFixtureChunk, len(manifest.Chunks))
	for index, chunk := range manifest.Chunks {
		if _, err := uuid.Parse(chunk.ID); err != nil {
			return fmt.Errorf("chunk %d id is invalid", index)
		}
		if chunkByID[chunk.ID].ID != "" {
			return fmt.Errorf("duplicate chunk id %s", chunk.ID)
		}
		if _, err := uuid.Parse(chunk.DocumentID); err != nil {
			return fmt.Errorf("chunk %d document id is invalid", index)
		}
		for _, dateValue := range []*string{chunk.PublishedAt, chunk.ValidFrom, chunk.ValidUntil} {
			if dateValue != nil {
				if _, err := time.Parse("2006-01-02", *dateValue); err != nil {
					return fmt.Errorf("chunk %d has invalid date", index)
				}
			}
		}
		chunkByID[chunk.ID] = chunk
	}
	if len(manifest.Questions) == 0 {
		return errors.New("manifest has no questions")
	}
	questionIDs := make(map[string]bool, len(manifest.Questions))
	asOf, _ := time.Parse("2006-01-02", manifest.AsOf)
	validBuckets := map[string]bool{"exact": true, "paraphrase": true, "colloquial": true, "multi-evidence": true, "no-answer": true}
	for index, question := range manifest.Questions {
		if strings.TrimSpace(question.ID) == "" || questionIDs[question.ID] {
			return fmt.Errorf("question %d has missing or duplicate id", index)
		}
		questionIDs[question.ID] = true
		if strings.TrimSpace(question.Question) == "" {
			return fmt.Errorf("question %s has empty text", question.ID)
		}
		if !validBuckets[question.Bucket] {
			return fmt.Errorf("question %s has invalid bucket %q", question.ID, question.Bucket)
		}
		if question.UnitScope != "all_units" {
			if parsed, err := uuid.Parse(question.UnitScope); err != nil || parsed == uuid.Nil {
				return fmt.Errorf("question %s has invalid unit_scope", question.ID)
			}
		}
		switch question.ExpectedOutcome {
		case "ANSWER":
			if len(question.ExpectedChunkIDs) == 0 || len(question.ExpectedAnswerPoints) == 0 {
				return fmt.Errorf("question %s ANSWER requires expected_chunk_ids and expected_answer_points", question.ID)
			}
			for _, chunkID := range question.ExpectedChunkIDs {
				chunk, ok := chunkByID[chunkID]
				if !ok {
					return fmt.Errorf("question %s references unknown chunk %s", question.ID, chunkID)
				}
				if !fixtureChunkEligible(chunk, question.UnitScope, asOf) {
					return fmt.Errorf("question %s gold chunk %s is not eligible under frozen scope/date", question.ID, chunkID)
				}
			}
		case "NO_ANSWER":
			if len(question.ExpectedChunkIDs) != 0 || len(question.ExpectedAnswerPoints) != 0 {
				return fmt.Errorf("question %s NO_ANSWER must not carry gold evidence", question.ID)
			}
		default:
			return fmt.Errorf("question %s has invalid expected_outcome", question.ID)
		}
	}
	if manifest.CorpusHash != EvalFixtureCorpusHash(manifest.Chunks, manifest.AsOf) {
		return errors.New("corpus_hash does not match frozen fixture corpus metadata")
	}
	return nil
}

func EvalFixtureCorpusHash(chunks []EvalFixtureChunk, asOf string) string {
	copied := append([]EvalFixtureChunk(nil), chunks...)
	sort.Slice(copied, func(i, j int) bool { return copied[i].ID < copied[j].ID })
	encoded, _ := json.Marshal(struct {
		AsOf   string             `json:"as_of"`
		Chunks []EvalFixtureChunk `json:"chunks"`
	}{AsOf: asOf, Chunks: copied})
	return sha256Hex(encoded)
}

func parseFixtureDate(value string) time.Time {
	parsed, _ := time.Parse("2006-01-02", value)
	return parsed
}

func fixtureChunkEligible(chunk EvalFixtureChunk, unitScope string, asOf time.Time) bool {
	if chunk.DocumentStatus != "published" || chunk.VersionStatus != "published" || chunk.Archived {
		return false
	}
	if strings.TrimSpace(chunk.Title) == "" || strings.TrimSpace(chunk.Content) == "" || chunk.PublishedAt == nil {
		return false
	}
	unitID, err := uuid.Parse(chunk.UnitID)
	if err != nil || unitID == uuid.Nil {
		return false
	}
	if unitScope != "all_units" && chunk.UnitID != unitScope {
		return false
	}
	published, err := time.Parse("2006-01-02", *chunk.PublishedAt)
	if err != nil || published.After(asOf) {
		return false
	}
	if chunk.ValidFrom != nil && parseFixtureDate(*chunk.ValidFrom).After(asOf) {
		return false
	}
	if chunk.ValidUntil != nil && parseFixtureDate(*chunk.ValidUntil).Before(asOf) {
		return false
	}
	return true
}

type fixtureEvaluator struct {
	manifest EvalFixtureManifest
	asOf     time.Time
}

func (e fixtureEvaluator) eligibleChunks(unitScope string) []EvalFixtureChunk {
	result := make([]EvalFixtureChunk, 0, len(e.manifest.Chunks))
	for _, chunk := range e.manifest.Chunks {
		if fixtureChunkEligible(chunk, unitScope, e.asOf) {
			result = append(result, chunk)
		}
	}
	return result
}

func (e fixtureEvaluator) ftsCandidates(question EvalQuestion, limit int) []ftsCandidate {
	eligible := e.eligibleChunks(question.UnitScope)
	queryTokens := fixtureTokens(question.Question)
	querySet := make(map[string]bool, len(queryTokens))
	for _, token := range queryTokens {
		querySet[token] = true
	}
	type scored struct {
		chunk EvalFixtureChunk
		score float64
	}
	matched := make([]scored, 0)
	for _, chunk := range eligible {
		contentTokens := fixtureTokens(chunk.Content)
		counts := make(map[string]int)
		for _, token := range contentTokens {
			counts[token]++
		}
		allFound := len(querySet) > 0
		score := 0.0
		for token := range querySet {
			if counts[token] == 0 {
				allFound = false
				break
			}
			score += float64(counts[token])
		}
		if allFound {
			matched = append(matched, scored{chunk: chunk, score: score})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		pi, pj := parseFixtureDate(*matched[i].chunk.PublishedAt), parseFixtureDate(*matched[j].chunk.PublishedAt)
		if !pi.Equal(pj) {
			return pi.After(pj)
		}
		if matched[i].chunk.Sequence != matched[j].chunk.Sequence {
			return matched[i].chunk.Sequence < matched[j].chunk.Sequence
		}
		return matched[i].chunk.ID < matched[j].chunk.ID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	result := make([]ftsCandidate, 0, len(matched))
	for _, item := range matched {
		id, _ := uuid.Parse(item.chunk.ID)
		docID, _ := uuid.Parse(item.chunk.DocumentID)
		unitID, _ := uuid.Parse(item.chunk.UnitID)
		result = append(result, ftsCandidate{
			ChunkID: id, DocumentID: docID, Title: item.chunk.Title, Content: item.chunk.Content,
			Score: item.score, EducationUnitID: unitID,
			PublishedAt: parseFixtureDate(*item.chunk.PublishedAt), Sequence: item.chunk.Sequence,
		})
	}
	return result
}

func (e fixtureEvaluator) vectorCandidates(question EvalQuestion, profile embedding.Profile, embedder *embedding.DeterministicEmbedder, applyFloor bool, limit int) []vectorCandidate {
	eligible := e.eligibleChunks(question.UnitScope)
	queryVector, err := embedder.EmbedQuery(context.Background(), question.Question)
	if err != nil {
		return nil
	}
	tokenQuery := make([]string, len(eligible))
	for index, chunk := range eligible {
		tokenQuery[index] = chunk.Content
	}
	chunkVectors, err := embedder.EmbedDocuments(context.Background(), tokenQuery)
	if err != nil {
		return nil
	}
	floor := math.Inf(-1)
	if applyFloor && profile.MinCosineSimilarity != nil {
		floor = *profile.MinCosineSimilarity
	}
	type scored struct {
		chunk EvalFixtureChunk
		score float64
	}
	matches := make([]scored, 0, len(eligible))
	for index, chunk := range eligible {
		score := cosineScore(queryVector, chunkVectors[index])
		if score < floor {
			continue
		}
		matches = append(matches, scored{chunk: chunk, score: score})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].chunk.ID < matches[j].chunk.ID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	result := make([]vectorCandidate, 0, len(matches))
	for _, item := range matches {
		id, _ := uuid.Parse(item.chunk.ID)
		result = append(result, vectorCandidate{
			ChunkID: id, Distance: 1 - item.score,
			PublishedAt: parseFixtureDate(*item.chunk.PublishedAt), Sequence: item.chunk.Sequence,
		})
	}
	return result
}

func cosineScore(a, b []float32) float64 {
	var sum float64
	for index := range a {
		sum += float64(a[index]) * float64(b[index])
	}
	return sum
}

func fixtureTokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
}

func (e fixtureEvaluator) runMode(mode string, profile *embedding.Profile, kind string) EvalModeReport {
	report := EvalModeReport{Mode: mode, Buckets: map[string]EvalMetrics{}}
	var embedder *embedding.DeterministicEmbedder
	if profile != nil {
		report.ProfileID, report.Provider, report.Model = profile.ID, profile.Provider, profile.Model
		embedder = embedding.NewDeterministicEmbedder(*profile)
	}
	for _, question := range e.manifest.Questions {
		results := e.retrieve(question, profile, embedder, kind)
		eligibleIDs := make(map[string]bool)
		for _, chunk := range e.eligibleChunks(question.UnitScope) {
			eligibleIDs[chunk.ID] = true
		}
		questionReport := scoreQuestion(question, results, eligibleIDs)
		report.Questions = append(report.Questions, questionReport)
	}
	report.Metrics = aggregateMetrics(report.Questions, e.manifest.Questions)
	bucketQuestions := make(map[string][]EvalQuestion)
	for _, question := range e.manifest.Questions {
		bucketQuestions[question.Bucket] = append(bucketQuestions[question.Bucket], question)
	}
	for bucket, questions := range bucketQuestions {
		filtered := make([]EvalQuestionReport, 0, len(questions))
		ids := make(map[string]bool, len(questions))
		for _, question := range questions {
			ids[question.ID] = true
		}
		for _, item := range report.Questions {
			if ids[item.ID] {
				filtered = append(filtered, item)
			}
		}
		report.Buckets[bucket] = aggregateMetrics(filtered, questions)
	}
	return report
}

func (e fixtureEvaluator) retrieve(question EvalQuestion, profile *embedding.Profile, embedder *embedding.DeterministicEmbedder, kind string) []Result {
	eligible := e.eligibleChunks(question.UnitScope)
	byID := make(map[uuid.UUID]EvalFixtureChunk, len(eligible))
	for _, chunk := range eligible {
		id, _ := uuid.Parse(chunk.ID)
		byID[id] = chunk
	}
	switch kind {
	case "fts":
		candidates := e.ftsCandidates(question, evalMaxResults)
		return ftsCandidatesToResults(candidates, evalMaxResults)
	case "vector_raw":
		candidates := e.vectorCandidates(question, *profile, embedder, false, evalMaxResults)
		results := make([]Result, 0, len(candidates))
		for _, item := range candidates {
			chunk := byID[item.ChunkID]
			results = append(results, fixtureResult(chunk, 1-item.Distance))
		}
		return results
	default:
		fts := e.ftsCandidates(question, evalCandidatePool)
		vec := e.vectorCandidates(question, *profile, embedder, kind == "vector_with_floor" || kind == "hybrid", evalCandidatePool)
		if kind == "vector_with_floor" {
			results := make([]Result, 0, len(vec))
			if len(vec) > evalMaxResults {
				vec = vec[:evalMaxResults]
			}
			for _, item := range vec {
				results = append(results, fixtureResult(byID[item.ChunkID], 1-item.Distance))
			}
			return results
		}
		if len(vec) == 0 {
			return ftsCandidatesToResults(fts, evalMaxResults)
		}
		fused := FuseRRF(fts, vec, evalMaxResults)
		results := make([]Result, 0, len(fused))
		for _, item := range fused {
			chunk, ok := byID[item.ChunkID]
			if !ok {
				continue
			}
			results = append(results, fixtureResult(chunk, item.Score))
		}
		if len(results) == 0 {
			return ftsCandidatesToResults(fts, evalMaxResults)
		}
		return results
	}
}

func fixtureResult(chunk EvalFixtureChunk, score float64) Result {
	chunkID, _ := uuid.Parse(chunk.ID)
	documentID, _ := uuid.Parse(chunk.DocumentID)
	unitID, _ := uuid.Parse(chunk.UnitID)
	return Result{ChunkID: chunkID, DocumentID: documentID, Title: chunk.Title, Content: chunk.Content, Score: score, EducationUnitID: unitID}
}

func scoreQuestion(question EvalQuestion, results []Result, eligibleIDs map[string]bool) EvalQuestionReport {
	report := EvalQuestionReport{ID: question.ID, Bucket: question.Bucket, ExpectedOutcome: question.ExpectedOutcome}
	report.ReturnedChunkIDs = make([]string, 0, len(results))
	report.Scores = make([]float64, 0, len(results))
	rankByID := make(map[string]int, len(results))
	for index, result := range results {
		id := result.ChunkID.String()
		if !eligibleIDs[id] {
			report.LeakageViolation = true
		}
		report.ReturnedChunkIDs = append(report.ReturnedChunkIDs, id)
		report.Scores = append(report.Scores, result.Score)
		if _, exists := rankByID[id]; !exists {
			rankByID[id] = index + 1
		}
	}
	report.Empty = len(results) == 0
	if question.ExpectedOutcome != "ANSWER" {
		return report
	}
	gold := make(map[string]bool, len(question.ExpectedChunkIDs))
	matched := 0
	for _, id := range question.ExpectedChunkIDs {
		gold[id] = true
		if rank, ok := rankByID[id]; ok && rank <= evalMaxResults {
			matched++
			if report.ReciprocalRank == 0 || 1/float64(rank) > report.ReciprocalRank {
				report.ReciprocalRank = 1 / float64(rank)
			}
		}
	}
	if len(gold) > 0 {
		report.RecallAt5 = float64(matched) / float64(len(gold))
	}
	var dcg float64
	for index, id := range report.ReturnedChunkIDs {
		if gold[id] {
			dcg += 1 / math.Log2(float64(index+2))
		}
	}
	idealCount := len(gold)
	if idealCount > evalMaxResults {
		idealCount = evalMaxResults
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

func aggregateMetrics(questionReports []EvalQuestionReport, questions []EvalQuestion) EvalMetrics {
	metrics := EvalMetrics{QuestionCount: len(questions)}
	outcomeByID := make(map[string]string, len(questions))
	for _, question := range questions {
		outcomeByID[question.ID] = question.ExpectedOutcome
	}
	var recallSum, mrrSum, ndcgSum float64
	emptyNoAnswer, misleadingNoAnswer, noAnswerCount := 0, 0, 0
	for _, report := range questionReports {
		if outcomeByID[report.ID] != "ANSWER" {
			continue
		}
		metrics.AnswerCount++
		recallSum += report.RecallAt5
		mrrSum += report.ReciprocalRank
		ndcgSum += report.NDCGAt5
	}
	for _, report := range questionReports {
		if report.LeakageViolation {
			metrics.LeakageViolations++
		}
		if outcomeByID[report.ID] != "NO_ANSWER" {
			continue
		}
		noAnswerCount++
		if report.Empty {
			emptyNoAnswer++
		} else {
			// Fixture proxy: any returned evidence on a labelled NO_ANSWER
			// question is reported for manual misleading-evidence review.
			misleadingNoAnswer++
		}
	}
	metrics.NoAnswerCount = noAnswerCount
	if metrics.AnswerCount > 0 {
		metrics.RecallAt5 = recallSum / float64(metrics.AnswerCount)
		metrics.MRRAt5 = mrrSum / float64(metrics.AnswerCount)
		metrics.NDCGAt5 = ndcgSum / float64(metrics.AnswerCount)
	}
	if noAnswerCount > 0 {
		metrics.NoAnswerEmptyRate = float64(emptyNoAnswer) / float64(noAnswerCount)
		metrics.MisleadingEvidenceRate = float64(misleadingNoAnswer) / float64(noAnswerCount)
	}
	return metrics
}
