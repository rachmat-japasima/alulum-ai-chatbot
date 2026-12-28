package knowledge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

type fakeEvalHybridStore struct {
	fts     []ftsCandidate
	vectors []vectorCandidate
	rows    []Result
	units   []*uuid.UUID
}

func (s *fakeEvalHybridStore) SearchPublishedChunksRanked(_ context.Context, unitID *uuid.UUID, _ string, _ int) ([]ftsCandidate, error) {
	s.units = append(s.units, unitID)
	return append([]ftsCandidate(nil), s.fts...), nil
}

func (s *fakeEvalHybridStore) SearchPublishedChunkVectors(_ context.Context, unitID *uuid.UUID, _ embedding.Profile, _ []float32, _ int) ([]vectorCandidate, error) {
	s.units = append(s.units, unitID)
	return append([]vectorCandidate(nil), s.vectors...), nil
}

func (s *fakeEvalHybridStore) FetchPublishedChunksByIDs(_ context.Context, unitID *uuid.UUID, _ []uuid.UUID) ([]Result, error) {
	s.units = append(s.units, unitID)
	return append([]Result(nil), s.rows...), nil
}

func newEvalHybridFixture() (*fakeEvalHybridStore, EvalCorpusQuestion, embedding.Profile) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	idA := uuid.MustParse("10000000-0000-4000-8000-000000000001")
	idB := uuid.MustParse("10000000-0000-4000-8000-000000000002")
	docA := uuid.MustParse("20000000-0000-4000-8000-000000000001")
	docB := uuid.MustParse("20000000-0000-4000-8000-000000000002")
	store := &fakeEvalHybridStore{
		fts: []ftsCandidate{
			{ChunkID: idA, DocumentID: docA, Title: "Pendaftaran", Content: "pendaftaran dibuka mei", Score: 0.9, PublishedAt: now, Sequence: 1},
			{ChunkID: idB, DocumentID: docB, Title: "Biaya", Content: "biaya pendaftaran Rp100.000", Score: 0.5, PublishedAt: now, Sequence: 2},
		},
		vectors: []vectorCandidate{
			{ChunkID: idB, Distance: 0.1, PublishedAt: now, Sequence: 2},
			{ChunkID: idA, Distance: 0.2, PublishedAt: now, Sequence: 1},
		},
		rows: []Result{
			{ChunkID: idA, DocumentID: docA, Title: "Pendaftaran", Content: "pendaftaran dibuka mei", EducationUnitID: uuid.MustParse(evalTestUnitA)},
			{ChunkID: idB, DocumentID: docB, Title: "Biaya", Content: "biaya pendaftaran Rp100.000", EducationUnitID: uuid.MustParse(evalTestUnitA)},
		},
	}
	question := EvalCorpusQuestion{
		ID: "q-eval", Split: "dev", Question: "kapan pendaftaran dibuka?",
		UnitScope: evalTestUnitA, Bucket: "exact", ExpectedOutcome: "ANSWER",
		ExpectedChunkIDs: []string{idA.String()},
	}
	profile := embedding.Profile{
		ID: embedding.ProfileVoyageLiteID, Provider: "voyage", Model: embedding.VoyageLiteModel,
		Dimension: embedding.Dimensions, Role: embedding.RolePrimary, AdapterVersion: embedding.AdapterVersion,
	}
	return store, question, profile
}

func TestRetrieveEvalHybridWeightedRRFRanking(t *testing.T) {
	store, question, profile := newEvalHybridFixture()
	queryVector := evalTestUnitVector(0)
	defaultRetrieval, latency, err := retrieveEvalHybrid(context.Background(), store, question, profile, queryVector, time.Second, DefaultRRFWeights(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if latency < 0 || defaultRetrieval.path != "hybrid" || len(defaultRetrieval.ids) != 2 ||
		defaultRetrieval.ids[0] != uuid.MustParse("10000000-0000-4000-8000-000000000001") {
		t.Fatalf("default weighted eval retrieval = %+v", defaultRetrieval)
	}
	vectorHeavy, _, err := retrieveEvalHybrid(context.Background(), store, question, profile, queryVector, time.Second, RRFWeights{FTS: 1, Vector: 3}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(vectorHeavy.ids) != 2 || vectorHeavy.ids[0] != uuid.MustParse("10000000-0000-4000-8000-000000000002") {
		t.Fatalf("vector-heavy eval retrieval = %+v", vectorHeavy)
	}
	if vectorHeavy.scores[0] <= defaultRetrieval.scores[0] {
		t.Fatalf("weighted eval score did not change: default=%v weighted=%v", defaultRetrieval.scores[0], vectorHeavy.scores[0])
	}
	for _, unit := range store.units {
		if unit == nil || unit.String() != evalTestUnitA {
			t.Fatalf("eval retrieval lost unit scope: %v", unit)
		}
	}
}

func TestEvalVerifierCacheValidationAndNoContentStorage(t *testing.T) {
	input := VerifierInput{
		Query: "kapan pendaftaran dibuka?",
		Candidates: []VerifierCandidate{{
			ChunkID: uuid.MustParse("10000000-0000-4000-8000-000000000001"),
			Title:   "Pendaftaran", Content: "pendaftaran dibuka mei",
		}},
	}
	hash := VerifierRequestSHA256(input, VerifierPromptVersion)
	if len(hash) != 64 || hash != VerifierRequestSHA256(input, VerifierPromptVersion) {
		t.Fatalf("hash is not deterministic 64 hex: %q", hash)
	}
	if hash == VerifierRequestSHA256(input, "other-prompt") {
		t.Fatal("prompt version did not change request hash")
	}
	changed := input
	changed.Candidates = []VerifierCandidate{input.Candidates[0]}
	changed.Candidates[0].Content = "different content"
	if hash == VerifierRequestSHA256(changed, VerifierPromptVersion) {
		t.Fatal("candidate content did not change request hash")
	}

	valid := EvalVerifierCache{
		CacheVersion: EvalVerifierCacheVersion, Provider: "deepseek", Model: "deepseek-chat",
		PromptVersion: VerifierPromptVersion,
		Entries:       []EvalVerifierCacheEntry{{RequestSHA256: hash, Verdict: string(VerdictSufficient)}},
	}
	raw, _ := json.Marshal(valid)
	decoded, err := DecodeEvalVerifierCache(raw)
	if err != nil || len(decoded.Entries) != 1 || decoded.Entries[0].RequestSHA256 != hash {
		t.Fatalf("cache decode = %+v err=%v", decoded, err)
	}
	for _, forbidden := range []string{"kapan pendaftaran", "pendaftaran dibuka", "Pendaftaran"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("cache artifact stores content %q: %s", forbidden, raw)
		}
	}
	unknown := strings.Replace(string(raw), `"verdict":"sufficient"`, `"verdict":"sufficient","query":"leak"`, 1)
	if _, err := DecodeEvalVerifierCache([]byte(unknown)); err == nil {
		t.Fatal("unknown cache field accepted")
	}
	if _, err := DecodeEvalVerifierCache(append(raw, []byte(" {}")...)); err == nil {
		t.Fatal("trailing cache JSON accepted")
	}
	invalidCases := []struct {
		name   string
		mutate func(*EvalVerifierCache)
	}{
		{"bad version", func(c *EvalVerifierCache) { c.CacheVersion = "2" }},
		{"missing provider", func(c *EvalVerifierCache) { c.Provider = "" }},
		{"missing model", func(c *EvalVerifierCache) { c.Model = " " }},
		{"wrong prompt", func(c *EvalVerifierCache) { c.PromptVersion = "other" }},
		{"bad hash", func(c *EvalVerifierCache) { c.Entries[0].RequestSHA256 = "abc" }},
		{"non-hex hash", func(c *EvalVerifierCache) { c.Entries[0].RequestSHA256 = strings.Repeat("z", 64) }},
		{"bad verdict", func(c *EvalVerifierCache) { c.Entries[0].Verdict = "maybe" }},
		{"extra field verdict", func(c *EvalVerifierCache) { c.Entries[0].Verdict = "sufficient confidence=1" }},
		{"duplicate hash", func(c *EvalVerifierCache) { c.Entries = append(c.Entries, c.Entries[0]) }},
	}
	for _, test := range invalidCases {
		t.Run(test.name, func(t *testing.T) {
			cache := valid
			cache.Entries = append([]EvalVerifierCacheEntry(nil), valid.Entries...)
			test.mutate(&cache)
			if err := ValidateEvalVerifierCache(&cache); err == nil {
				t.Fatal("invalid cache accepted")
			}
		})
	}
}

func TestCachedVerifierReplaysDeterministicallyAndFailsClosedOnMiss(t *testing.T) {
	input := VerifierInput{
		Query: "kapan pendaftaran dibuka?",
		Candidates: []VerifierCandidate{{
			ChunkID: uuid.MustParse("10000000-0000-4000-8000-000000000001"),
			Title:   "Pendaftaran", Content: "pendaftaran dibuka mei",
		}},
	}
	cache := &EvalVerifierCache{
		CacheVersion: EvalVerifierCacheVersion, Provider: "deepseek", Model: "deepseek-chat",
		PromptVersion: VerifierPromptVersion,
		Entries: []EvalVerifierCacheEntry{{
			RequestSHA256: VerifierRequestSHA256(input, VerifierPromptVersion),
			Verdict:       string(VerdictInsufficient),
		}},
	}
	verifier, err := NewCachedVerifier(cache)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		result, err := verifier.Verify(context.Background(), input)
		if err != nil || result.Verdict != VerdictInsufficient {
			t.Fatalf("cached replay %d result=%+v err=%v", attempt, result, err)
		}
	}
	if verifier.CallCount() != 2 || verifier.MissCount() != 0 {
		t.Fatalf("cached replay counts calls=%d misses=%d", verifier.CallCount(), verifier.MissCount())
	}
	missInput := input
	missInput.Query = "different query"
	if _, err := verifier.Verify(context.Background(), missInput); err == nil || VerifierErrorCode(err) != CodeVerifierCacheMiss {
		t.Fatalf("cache miss error = %v", err)
	}
	if verifier.CallCount() != 3 || verifier.MissCount() != 1 {
		t.Fatalf("cache miss counts calls=%d misses=%d", verifier.CallCount(), verifier.MissCount())
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := verifier.Verify(canceled, input); err == nil || VerifierErrorCode(err) != CodeVerifierCanceled {
		t.Fatalf("canceled cached verify error = %v", err)
	}
	if _, err := verifier.Verify(context.Background(), VerifierInput{Query: "q"}); err == nil || VerifierErrorCode(err) != CodeVerifierInvalidInput {
		t.Fatalf("invalid cached input error = %v", err)
	}
	if _, err := NewCachedVerifier(nil); err == nil {
		t.Fatal("nil cache was accepted")
	}
}

func TestEvalRetrievalUsesCachedAndFakeVerifierWithoutFallback(t *testing.T) {
	store, question, profile := newEvalHybridFixture()
	queryVector := evalTestUnitVector(0)
	// Equal weights produce fused order A then B (tie broken by FTS rank).
	expectedInput := VerifierInput{
		Query: question.Question,
		Candidates: []VerifierCandidate{
			{ChunkID: store.rows[0].ChunkID, Title: store.rows[0].Title, Content: store.rows[0].Content},
			{ChunkID: store.rows[1].ChunkID, Title: store.rows[1].Title, Content: store.rows[1].Content},
		},
	}
	cache := &EvalVerifierCache{
		CacheVersion: EvalVerifierCacheVersion, Provider: "deepseek", Model: "deepseek-chat",
		PromptVersion: VerifierPromptVersion,
		Entries: []EvalVerifierCacheEntry{
			{RequestSHA256: VerifierRequestSHA256(expectedInput, VerifierPromptVersion), Verdict: string(VerdictSufficient)},
			{RequestSHA256: VerifierRequestSHA256(VerifierInput{Query: "insufficient query", Candidates: expectedInput.Candidates}, VerifierPromptVersion), Verdict: string(VerdictInsufficient)},
		},
	}
	cached, err := NewCachedVerifier(cache)
	if err != nil {
		t.Fatal(err)
	}
	usage := NewEvalVerifierUsageRecorder()
	identity := VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat", PromptVersion: VerifierPromptVersion}
	runFor := func(query string) (*VerifierMetadata, evalRetrieval) {
		capture := &evalVerifierCapture{}
		run := verifierRun{
			Enabled: true, Verifier: cached, TopN: DefaultVerifierTopN, Timeout: time.Second,
			Identity: identity, Observer: VerifierObservers{usage, capture},
		}
		questionCopy := question
		questionCopy.Question = query
		retrieval, _, err := retrieveEvalHybrid(context.Background(), store, questionCopy, profile, queryVector, time.Second, DefaultRRFWeights(), &run, capture)
		if err != nil {
			t.Fatal(err)
		}
		return capture.lastMetadata(), retrieval
	}

	sufficientMeta, sufficient := runFor(question.Question)
	if sufficientMeta == nil || sufficientMeta.Outcome != string(VerifierOutcomeSufficient) ||
		sufficient.outcome != "verifier_results" || sufficient.path != "hybrid_with_verifier" || len(sufficient.ids) != 2 {
		t.Fatalf("sufficient cached retrieval meta=%+v retrieval=%+v", sufficientMeta, sufficient)
	}
	insufficientMeta, insufficient := runFor("insufficient query")
	if insufficientMeta == nil || insufficientMeta.Outcome != string(VerifierOutcomeInsufficient) ||
		insufficient.outcome != "verifier_insufficient" || insufficient.path != "hybrid_with_verifier" || len(insufficient.ids) != 0 {
		t.Fatalf("insufficient cached retrieval meta=%+v retrieval=%+v", insufficientMeta, insufficient)
	}
	missMeta, missed := runFor("missing cache entry")
	if missMeta == nil || missMeta.Outcome != string(VerifierOutcomeError) || missMeta.ErrorCode != CodeVerifierCacheMiss ||
		missMeta.Fallback != true || missed.outcome != "verifier_error" || len(missed.ids) != 0 {
		t.Fatalf("cache miss retrieval meta=%+v retrieval=%+v", missMeta, missed)
	}
	if cached.CallCount() != 3 || cached.MissCount() != 1 {
		t.Fatalf("cached verifier counts calls=%d misses=%d", cached.CallCount(), cached.MissCount())
	}
	snapshot := usage.snapshot(EvalCorpusModeHybridVerifier, profile.ID, identity, EvalVerifierSourceCached)
	if snapshot.Calls != 3 || snapshot.Sufficient != 1 || snapshot.Insufficient != 1 || snapshot.Errors != 1 || snapshot.Fallbacks != 1 || snapshot.Source != EvalVerifierSourceCached {
		t.Fatalf("eval verifier usage = %+v", snapshot)
	}
	if snapshot.Cost.Amount != nil || snapshot.Cost.Basis == "" {
		t.Fatalf("verifier cost must not be invented: %+v", snapshot.Cost)
	}

	fake := NewFakeVerifier(func(_ context.Context, input VerifierInput) (VerifierResult, error) {
		if input.Query != question.Question || len(input.Candidates) != 2 {
			t.Fatalf("fake verifier input = %+v", input)
		}
		return VerifierResult{Verdict: VerdictSufficient, ResponseModel: "fake-model", InputTokens: 11, OutputTokens: 3, TotalTokens: 14, StatusCode: 200, Attempts: 1}, nil
	})
	fakeUsage := NewEvalVerifierUsageRecorder()
	fakeCapture := &evalVerifierCapture{}
	fakeRun := verifierRun{
		Enabled: true, Verifier: fake, TopN: DefaultVerifierTopN, Timeout: time.Second,
		Identity: identity, Observer: VerifierObservers{fakeUsage, fakeCapture},
	}
	fakeRetrieval, _, err := retrieveEvalHybrid(context.Background(), store, question, profile, queryVector, time.Second, DefaultRRFWeights(), &fakeRun, fakeCapture)
	if err != nil {
		t.Fatal(err)
	}
	if len(fakeRetrieval.ids) != 2 || fake.CallCount() != 1 || fakeRetrieval.path != "hybrid_with_verifier" {
		t.Fatalf("fake verifier retrieval = %+v calls=%d", fakeRetrieval, fake.CallCount())
	}
	fakeUsageSnapshot := fakeUsage.snapshot(EvalCorpusModeHybridVerifier, profile.ID, identity, EvalVerifierSourceInjected)
	if fakeUsageSnapshot.Calls != 1 || fakeUsageSnapshot.TotalTokens != 14 || len(fakeUsageSnapshot.ResponseModels) != 1 || fakeUsageSnapshot.ResponseModels[0] != "fake-model" {
		t.Fatalf("fake verifier usage = %+v", fakeUsageSnapshot)
	}
}

func TestRenderEvalCorpusMarkdownIncludesMetadataOnlyVerifierUsage(t *testing.T) {
	identity := VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat", PromptVersion: VerifierPromptVersion}
	report := EvalCorpusReport{
		Constants: EvalCorpusConstants{RRFK: 60, RRFFTSWeight: 0.75, RRFVectorWeight: 1.5},
		Modes: []EvalCorpusModeReport{{
			Mode: EvalCorpusModeHybridVerifier,
			Questions: []EvalCorpusQuestionReport{{
				ID: "q-eval", Split: "dev", Bucket: "exact", ExpectedOutcome: "ANSWER",
				Mode: EvalCorpusModeHybridVerifier, RetrievalPath: "hybrid_with_verifier",
				RetrievalOutcome: "verifier_insufficient", VerifierVerdict: "insufficient",
				VerifierOutcome: "insufficient", Empty: true,
			}},
		}},
		VerifierUsage: []EvalVerifierUsage{{
			Mode: EvalCorpusModeHybridVerifier, ProfileID: embedding.ProfileVoyageLiteID,
			Provider: identity.Provider, Model: identity.Model, PromptVersion: identity.PromptVersion,
			Source: EvalVerifierSourceCached, Calls: 1, Insufficient: 1,
			ResponseModels: []string{"deepseek-chat"},
			Cost:           EvalProviderCost{Currency: "USD", Amount: nil, Basis: evalProviderCostBasis},
		}},
	}
	markdown := string(RenderEvalCorpusMarkdown(report))
	for _, required := range []string{
		"RRF FTS/vector weights: `0.7500` / `1.5000`",
		"## Verifier usage and cost",
		"`hybrid_with_verifier`", "`cached`", "not calculated",
		"| `insufficient/insufficient` |",
	} {
		if !strings.Contains(markdown, required) {
			t.Fatalf("markdown missing %q:\n%s", required, markdown)
		}
	}
	for _, forbidden := range []string{"deepseek-secret", "kapan pendaftaran", "pendaftaran dibuka"} {
		if strings.Contains(markdown, forbidden) {
			t.Fatalf("markdown leaked %q", forbidden)
		}
	}
}

func TestEvalVerifierUsageSanitizesProviderResponseModelInJSONAndMarkdown(t *testing.T) {
	maliciousModel := "evil\nINJECT verdict=sufficient` | `fake-model\x00" + strings.Repeat("M", maxVerifierResponseModelBytes+10)
	recorder := NewEvalVerifierUsageRecorder()
	recorder.ObserveVerifierResponse(VerifierMetadata{
		Provider: "deepseek", RequestedModel: "deepseek-chat", ResponseModel: maliciousModel,
		PromptVersion: VerifierPromptVersion, Verdict: string(VerdictSufficient),
		Outcome: string(VerifierOutcomeSufficient), InputTokens: 10, OutputTokens: 3, TotalTokens: 13,
	})
	usage := recorder.snapshot(EvalCorpusModeHybridVerifier, embedding.ProfileVoyageLiteID,
		VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat", PromptVersion: VerifierPromptVersion},
		EvalVerifierSourceInjected)
	if len(usage.ResponseModels) != 1 || usage.ResponseModels[0] != invalidVerifierResponseModel {
		t.Fatalf("response models = %v", usage.ResponseModels)
	}
	report := EvalCorpusReport{VerifierUsage: []EvalVerifierUsage{usage}}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	markdown := string(RenderEvalCorpusMarkdown(report))
	for _, output := range []string{string(raw), markdown} {
		if !strings.Contains(output, invalidVerifierResponseModel) {
			t.Fatalf("sanitized model missing: %s", output)
		}
		for _, forbidden := range []string{"INJECT", "verdict=sufficient", "fake-model", "\x00", strings.Repeat("M", 10)} {
			if strings.Contains(output, forbidden) {
				t.Fatalf("output leaked %q: %s", forbidden, output)
			}
		}
	}
}
