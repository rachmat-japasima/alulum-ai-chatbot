package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const (
	evalVoyageTestKey = "voyage-eval-test-secret"
	evalNeuralTestKey = "neural-eval-test-secret"
)

type knowledgeVerifier = EvidenceVerifier

type evalCapturedProviderRequest struct {
	Provider        string
	Model           string
	InputType       string
	OutputDimension int
	Inputs          []string
}

type evalFakeProviders struct {
	t           *testing.T
	Voyage      *httptest.Server
	NeuralWatt  *httptest.Server
	VoyageCalls atomic.Int32
	NeuralCalls atomic.Int32
	Drift       atomic.Bool
	mu          sync.Mutex
	requests    []evalCapturedProviderRequest
}

func newEvalFakeProviders(t *testing.T) *evalFakeProviders {
	t.Helper()
	fake := &evalFakeProviders{t: t}
	fake.Voyage = httptest.NewServer(http.HandlerFunc(fake.handleVoyage))
	fake.NeuralWatt = httptest.NewServer(http.HandlerFunc(fake.handleNeuralWatt))
	t.Cleanup(fake.Voyage.Close)
	t.Cleanup(fake.NeuralWatt.Close)
	return fake
}

func (f *evalFakeProviders) factory(usage *EvalProviderUsageRecorder) embedding.Providers {
	return embedding.Providers{Config: embedding.ProviderConfig{
		VoyageAPIKey: evalVoyageTestKey, VoyageBaseURL: f.Voyage.URL + "/v1",
		NeuralWattAPIKey: evalNeuralTestKey, NeuralWattBaseURL: f.NeuralWatt.URL + "/v1",
		RequestTimeout: 5 * time.Second, MaxAttempts: 1, RetryBaseDelay: time.Millisecond,
		Observer: usage,
	}}
}

func (f *evalFakeProviders) handleVoyage(writer http.ResponseWriter, request *http.Request) {
	f.VoyageCalls.Add(1)
	if request.URL.Path != "/v1/embeddings" || request.Header.Get("Authorization") != "Bearer "+evalVoyageTestKey {
		http.Error(writer, "bad voyage request", http.StatusUnauthorized)
		return
	}
	var payload struct {
		Model           string   `json:"model"`
		Input           []string `json:"input"`
		InputType       string   `json:"input_type"`
		OutputDimension int      `json:"output_dimension"`
	}
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || (payload.Model != embedding.VoyageLiteModel && payload.Model != embedding.VoyageEvaluationModel) || payload.OutputDimension != embedding.Dimensions {
		http.Error(writer, "bad voyage payload", http.StatusBadRequest)
		return
	}
	query := payload.InputType == "query"
	f.record(evalCapturedProviderRequest{
		Provider: "voyage", Model: payload.Model, InputType: payload.InputType,
		OutputDimension: payload.OutputDimension, Inputs: append([]string(nil), payload.Input...),
	})
	f.writeEmbeddingResponse(writer, payload.Model, payload.Input, query)
}

func (f *evalFakeProviders) handleNeuralWatt(writer http.ResponseWriter, request *http.Request) {
	f.NeuralCalls.Add(1)
	if request.URL.Path != "/v1/embeddings" || request.Header.Get("Authorization") != "Bearer "+evalNeuralTestKey {
		http.Error(writer, "bad neural request", http.StatusUnauthorized)
		return
	}
	var payload struct {
		Model      string   `json:"model"`
		Input      []string `json:"input"`
		Dimensions int      `json:"dimensions"`
	}
	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.Model != embedding.QwenFallbackModel || payload.Dimensions != embedding.Dimensions || len(payload.Input) == 0 {
		http.Error(writer, "bad neural payload", http.StatusBadRequest)
		return
	}
	query := strings.HasPrefix(payload.Input[0], "Instruct: "+embedding.QwenQueryInstruction+"\nQuery: ")
	inputType := "document"
	if query {
		inputType = "query"
	}
	f.record(evalCapturedProviderRequest{
		Provider: "neuralwatt", Model: payload.Model, InputType: inputType,
		OutputDimension: payload.Dimensions, Inputs: append([]string(nil), payload.Input...),
	})
	f.writeEmbeddingResponse(writer, payload.Model, payload.Input, query)
}

func (f *evalFakeProviders) writeEmbeddingResponse(writer http.ResponseWriter, model string, inputs []string, query bool) {
	type item struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	items := make([]item, 0, len(inputs))
	for index, text := range inputs {
		axis := 0
		lower := strings.ToLower(text)
		if f.Drift.Load() {
			axis = 2
		} else if query && (strings.Contains(lower, "tanpa jawaban") || strings.Contains(lower, "zzz kosong")) {
			axis = 1
		} else if !strings.Contains(lower, "pendaftaran") {
			axis = 1
		}
		items = append(items, item{Index: index, Embedding: evalTestUnitVector(axis)})
	}
	encoded, _ := json.Marshal(map[string]any{
		"model": model, "data": items,
		"usage": map[string]int{"input_tokens": len(inputs) * 7, "total_tokens": len(inputs) * 7},
	})
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write(encoded)
}

func (f *evalFakeProviders) record(request evalCapturedProviderRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request)
}

func (f *evalFakeProviders) snapshot() []evalCapturedProviderRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]evalCapturedProviderRequest(nil), f.requests...)
}

func stubEvalCorpusRuntimeHashes(t *testing.T) {
	t.Helper()
	original := evalCorpusRuntimeHashes
	evalCorpusRuntimeHashes = func() (string, string, error) {
		schemaHash, err := EvalCorpusSchemaHash()
		return schemaHash, evalTestCodeSHA, err
	}
	t.Cleanup(func() { evalCorpusRuntimeHashes = original })
}

func TestEvalCorpusScratchPostgresFakeProvidersCacheAndDrift(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	stubEvalCorpusRuntimeHashes(t)
	manifest := validEvalCorpusManifest(t)
	manifestPath, _ := writeEvalCorpusManifest(t, manifest)
	fake := newEvalFakeProviders(t)
	cachePath := filepath.Join(t.TempDir(), "frozen-vectors.json")

	verifier := func() knowledgeVerifier {
		return NewFakeVerifier(func(context.Context, VerifierInput) (VerifierResult, error) {
			return VerifierResult{
				Verdict: VerdictSufficient, ResponseModel: "fake-verifier-model",
				InputTokens: 10, OutputTokens: 2, TotalTokens: 12, StatusCode: 200, Attempts: 1,
			}, nil
		})
	}
	weights := RRFWeights{FTS: 0.75, Vector: 1.5}
	verifierIdentity := VerifierIdentity{Provider: "deepseek", Model: "deepseek-chat", PromptVersion: VerifierPromptVersion}
	firstUsage := NewEvalProviderUsageRecorder()
	first, err := RunEvalCorpus(context.Background(), EvalCorpusRunOptions{
		Live: true, ManifestPath: manifestPath, AsOf: manifest.AsOf,
		FrozenVectorsPath: cachePath, AdminDatabaseURL: databaseURL,
		Providers: fake.factory(firstUsage), Usage: firstUsage, Batch: 2, VectorBudget: time.Second,
		WeightedHybrid: true, RRFWeights: &weights,
		Verifier: verifier(), VerifierIdentity: verifierIdentity, VerifierSource: EvalVerifierSourceInjected,
	})
	if err != nil {
		t.Fatalf("live evaluation failed: %v", err)
	}
	if first.Report.ExecutionMode != EvalCorpusExecutionLive || first.Report.FixtureOnly || first.Report.PgvectorVersion == "" {
		t.Fatalf("live report = %+v", first.Report)
	}
	if len(first.Report.Modes) != 16 || len(first.Report.ProviderUsage) != 3 || len(first.Report.VerifierUsage) != 3 {
		t.Fatalf("modes=%d usage=%d verifier_usage=%d", len(first.Report.Modes), len(first.Report.ProviderUsage), len(first.Report.VerifierUsage))
	}
	if first.Report.Constants.RRFFTSWeight != 0.75 || first.Report.Constants.RRFVectorWeight != 1.5 {
		t.Fatalf("report RRF weights = %+v", first.Report.Constants)
	}
	for _, usage := range first.Report.VerifierUsage {
		if usage.Source != EvalVerifierSourceInjected || usage.Provider != verifierIdentity.Provider || usage.Model != verifierIdentity.Model || usage.PromptVersion != VerifierPromptVersion || usage.Calls == 0 || usage.Sufficient != usage.Calls {
			t.Fatalf("verifier usage = %+v", usage)
		}
	}
	verifierExact := findEvalQuestionReport(t, first.Report, EvalCorpusModeHybridVerifier, embedding.ProfileVoyageLiteID, "q-exact")
	if verifierExact.RetrievalPath != "hybrid_with_verifier" || verifierExact.RetrievalOutcome != "verifier_results" || verifierExact.VerifierVerdict != "sufficient" || verifierExact.Empty {
		t.Fatalf("verifier mode exact = %+v", verifierExact)
	}
	weightedExact := findEvalQuestionReport(t, first.Report, EvalCorpusModeHybridWeighted, embedding.ProfileVoyageLiteID, "q-exact")
	if weightedExact.RetrievalPath != "hybrid" || len(weightedExact.Scores) == 0 {
		t.Fatalf("weighted mode exact = %+v", weightedExact)
	}
	if first.FrozenVectors == nil || first.FrozenVectorsSHA256 == "" {
		t.Fatal("live generation did not return a frozen vector cache")
	}
	for _, mode := range first.Report.Modes {
		if mode.Metrics.LeakageViolations != 0 {
			t.Fatalf("mode %s leaked ineligible chunks", mode.Mode)
		}
		for _, question := range mode.Questions {
			if question.LeakageViolation {
				t.Fatalf("mode %s question %s leaked ineligible chunks", mode.Mode, question.ID)
			}
		}
	}
	trapFTS := findEvalQuestionReport(t, first.Report, EvalCorpusModeFTSOnly, "", "q-noanswer-trap")
	trapRaw := findEvalQuestionReport(t, first.Report, EvalCorpusModeVectorRaw, embedding.ProfileVoyageLiteID, "q-noanswer-trap")
	trapFloor := findEvalQuestionReport(t, first.Report, EvalCorpusModeVectorWithFloor, embedding.ProfileVoyageLiteID, "q-noanswer-trap")
	trapHybrid := findEvalQuestionReport(t, first.Report, EvalCorpusModeHybridWithFloor, embedding.ProfileVoyageLiteID, "q-noanswer-trap")
	if trapFTS.Empty || trapRaw.Empty || !trapFloor.Empty || trapHybrid.RetrievalPath != "fts_fallback" || trapHybrid.Empty {
		t.Fatalf("fallback/floor behavior fts=%+v raw=%+v floor=%+v hybrid=%+v", trapFTS, trapRaw, trapFloor, trapHybrid)
	}
	if !reflect.DeepEqual(trapHybrid.ReturnedChunkIDs, trapFTS.ReturnedChunkIDs) || !reflect.DeepEqual(trapHybrid.Scores, trapFTS.Scores) {
		t.Fatalf("hybrid fallback did not preserve FTS results: hybrid=%+v fts=%+v", trapHybrid, trapFTS)
	}
	hybridExact := findEvalQuestionReport(t, first.Report, EvalCorpusModeHybridWithFloor, embedding.ProfileVoyageLiteID, "q-exact")
	if hybridExact.RetrievalPath != "hybrid" || len(hybridExact.Scores) == 0 || hybridExact.Scores[0] <= 1.0/61.0 || hybridExact.Scores[0] > 2.0/61.0+1e-12 {
		t.Fatalf("hybrid RRF result = %+v", hybridExact)
	}
	emptyHybrid := findEvalQuestionReport(t, first.Report, EvalCorpusModeHybridWithFloor, embedding.ProfileVoyageLiteID, "q-noanswer-empty")
	if emptyHybrid.RetrievalPath != "fts_fallback" || emptyHybrid.RetrievalOutcome != "fallback_empty" {
		t.Fatalf("empty fallback = %+v", emptyHybrid)
	}
	if first.Report.ProviderDrift.Compared {
		t.Fatalf("unexpected initial drift: %+v", first.Report.ProviderDrift)
	}
	if first.Report.ReportSHA256 == "" {
		t.Fatal("report hash is empty")
	}

	requests := fake.snapshot()
	seenVoyageModels := map[string]bool{}
	seenVoyageQuery := false
	seenVoyageDocument := false
	seenNeuralQuery := false
	seenNeuralDocument := false
	for _, captured := range requests {
		if captured.OutputDimension != embedding.Dimensions {
			t.Fatalf("captured dimension = %+v", captured)
		}
		switch captured.Provider {
		case "voyage":
			seenVoyageModels[captured.Model] = true
			seenVoyageQuery = seenVoyageQuery || captured.InputType == "query"
			seenVoyageDocument = seenVoyageDocument || captured.InputType == "document"
		case "neuralwatt":
			if captured.InputType == "query" {
				seenNeuralQuery = true
				if !strings.HasPrefix(captured.Inputs[0], "Instruct: "+embedding.QwenQueryInstruction+"\nQuery: ") {
					t.Fatalf("qwen query format = %q", captured.Inputs[0])
				}
			} else {
				seenNeuralDocument = true
			}
		}
	}
	if !seenVoyageModels[embedding.VoyageLiteModel] || !seenVoyageModels[embedding.VoyageEvaluationModel] || !seenVoyageQuery || !seenVoyageDocument || !seenNeuralQuery || !seenNeuralDocument {
		t.Fatalf("provider request coverage: models=%v voyage q/d=%v/%v neural q/d=%v/%v", seenVoyageModels, seenVoyageQuery, seenVoyageDocument, seenNeuralQuery, seenNeuralDocument)
	}
	if first.Report.ProviderUsage[0].ObservedInputTokens == 0 {
		t.Fatalf("provider token usage missing: %+v", first.Report.ProviderUsage)
	}

	cacheRaw, err := json.Marshal(first.FrozenVectors)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, cacheRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if sha256Hex(cacheRaw) != first.Report.FrozenVectorsSHA256 {
		t.Fatal("frozen vector cache SHA does not match file bytes")
	}
	reportRaw, _ := json.Marshal(first.Report)
	markdown := RenderEvalCorpusMarkdown(first.Report)
	for _, section := range []string{"## Aggregate results", "## Per-bucket and per-split results", "## Provider usage and cost", "## Verifier usage and cost", "## Provider drift", "## Per-query top-5 results"} {
		if !strings.Contains(string(markdown), section) {
			t.Fatalf("Markdown report is missing %q", section)
		}
	}
	for _, artifact := range [][]byte{reportRaw, cacheRaw, markdown} {
		for _, forbidden := range []string{evalVoyageTestKey, evalNeuralTestKey, "pendaftaran siswa baru dibuka", "pendaftaran tanpa jawaban"} {
			if strings.Contains(string(artifact), forbidden) {
				t.Fatalf("artifact contains forbidden value %q", forbidden)
			}
		}
	}

	voyageCalls := fake.VoyageCalls.Load()
	neuralCalls := fake.NeuralCalls.Load()
	secondUsage := NewEvalProviderUsageRecorder()
	second, err := RunEvalCorpus(context.Background(), EvalCorpusRunOptions{
		Live: true, ManifestPath: manifestPath, AsOf: manifest.AsOf,
		FrozenVectorsPath: cachePath, AdminDatabaseURL: databaseURL,
		Usage: secondUsage, Batch: 2, VectorBudget: time.Second,
		WeightedHybrid: true, RRFWeights: &weights,
		Verifier: verifier(), VerifierIdentity: verifierIdentity, VerifierSource: EvalVerifierSourceInjected,
	})
	if err != nil {
		t.Fatalf("frozen replay failed: %v", err)
	}
	if fake.VoyageCalls.Load() != voyageCalls || fake.NeuralCalls.Load() != neuralCalls {
		t.Fatal("frozen replay contacted a provider")
	}
	if second.Report.ExecutionMode != EvalCorpusExecutionFrozen || second.Report.FrozenVectorsSHA256 != first.Report.FrozenVectorsSHA256 {
		t.Fatalf("frozen report metadata = %+v", second.Report)
	}
	assertEvalCorpusMetricsEqual(t, first.Report, second.Report)
	for _, usage := range second.Report.ProviderUsage {
		if usage.ObservedInputTokens != 0 || usage.DocumentInputs != 0 || usage.QueryRequests != 0 {
			t.Fatalf("frozen usage recorded provider work: %+v", usage)
		}
	}

	fake.Drift.Store(true)
	refreshedUsage := NewEvalProviderUsageRecorder()
	refreshed, err := RunEvalCorpus(context.Background(), EvalCorpusRunOptions{
		Live: true, ManifestPath: manifestPath, AsOf: manifest.AsOf,
		FrozenVectorsPath: cachePath, RefreshVectors: true,
		AdminDatabaseURL: databaseURL, Providers: fake.factory(refreshedUsage), Usage: refreshedUsage,
		Batch: 2, VectorBudget: time.Second,
	})
	if err != nil {
		t.Fatalf("drift refresh failed: %v", err)
	}
	if refreshed.Report.ExecutionMode != EvalCorpusExecutionLiveRefresh || !refreshed.Report.ProviderDrift.Compared || refreshed.Report.ProviderDrift.DocumentVectorsChanged == 0 || refreshed.Report.ProviderDrift.QueryVectorsChanged == 0 || refreshed.Report.ProviderDrift.MaxAbsDelta == 0 {
		t.Fatalf("drift report = %+v", refreshed.Report.ProviderDrift)
	}
}

func findEvalQuestionReport(t *testing.T, report EvalCorpusReport, mode, profileID, questionID string) EvalCorpusQuestionReport {
	t.Helper()
	for _, modeReport := range report.Modes {
		if modeReport.Mode != mode || modeReport.ProfileID != profileID {
			continue
		}
		for _, question := range modeReport.Questions {
			if question.ID == questionID {
				return question
			}
		}
	}
	t.Fatalf("question %s not found for mode %s profile %s", questionID, mode, profileID)
	return EvalCorpusQuestionReport{}
}

func assertEvalCorpusMetricsEqual(t *testing.T, left, right EvalCorpusReport) {
	t.Helper()
	leftModes := make(map[string]EvalCorpusModeReport, len(left.Modes))
	for _, mode := range left.Modes {
		leftModes[mode.Mode+"|"+mode.ProfileID] = mode
	}
	for _, mode := range right.Modes {
		previous, ok := leftModes[mode.Mode+"|"+mode.ProfileID]
		if !ok || !reflect.DeepEqual(previous.Metrics, mode.Metrics) || !reflect.DeepEqual(previous.Buckets, mode.Buckets) || !reflect.DeepEqual(previous.Splits, mode.Splits) {
			t.Fatalf("frozen metrics changed for %s/%s", mode.Mode, mode.ProfileID)
		}
		for index, question := range mode.Questions {
			if index >= len(previous.Questions) || !reflect.DeepEqual(question.ReturnedChunkIDs, previous.Questions[index].ReturnedChunkIDs) || !reflect.DeepEqual(question.Scores, previous.Questions[index].Scores) || question.RetrievalPath != previous.Questions[index].RetrievalPath || question.RetrievalOutcome != previous.Questions[index].RetrievalOutcome || question.VerifierVerdict != previous.Questions[index].VerifierVerdict || question.VerifierOutcome != previous.Questions[index].VerifierOutcome || question.VerifierErrorCode != previous.Questions[index].VerifierErrorCode {
				t.Fatalf("frozen question result changed for %s/%s question %s", mode.Mode, mode.ProfileID, question.ID)
			}
		}
	}
}

func TestEvalCorpusUsesPerProfilePartialHNSWIndex(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	manifest := validEvalCorpusManifest(t)
	raw, _ := json.Marshal(manifest)
	cache := evalTestCache(t, manifest, sha256Hex(raw))
	asOf, _ := time.Parse("2006-01-02", manifest.AsOf)
	ctx := context.Background()
	scratch, _, err := openEvalScratchDatabase(ctx, databaseURL, manifest.AsOf)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = scratch.close()
		}
	}()
	if err := materializeEvalCorpus(ctx, scratch.client, manifest, cache, asOf); err != nil {
		t.Fatal(err)
	}
	var asOfSetting string
	if err := scratch.client.SQL.QueryRowContext(ctx, `SELECT current_setting('alulum.knowledge_as_of', true)`).Scan(&asOfSetting); err != nil || asOfSetting != manifest.AsOf {
		t.Fatalf("scratch as-of setting = %q err=%v", asOfSetting, err)
	}
	var activeProfiles []string
	if err := scratch.client.DB.Raw(`SELECT id::text FROM embedding_configs WHERE status = 'active' ORDER BY id`).Scan(&activeProfiles).Error; err != nil {
		t.Fatal(err)
	}
	if len(activeProfiles) != len(manifest.Profiles) {
		t.Fatalf("active scratch profiles = %v", activeProfiles)
	}
	unitID := uuid.MustParse(evalTestUnitA)
	profile := manifest.Profiles[0]
	if err := profile.ParseSettings(); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(scratch.client.DB)
	plan, err := store.ExplainVectorQuery(ctx, &unitID, profile, evalTestUnitVector(0), 5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "knowledge_chunk_emb_11111111111141118111111111111111_hnsw") {
		t.Fatalf("partial HNSW index not selected:\n%s", plan)
	}
	if err := scratch.close(); err != nil {
		t.Fatal(err)
	}
	closed = true
}
