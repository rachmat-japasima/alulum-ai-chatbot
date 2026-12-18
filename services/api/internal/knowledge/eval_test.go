package knowledge

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const (
	evalUnitID    = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	evalDocID     = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	evalChunkOne  = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	evalChunkTwo  = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	evalChunkLate = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	evalAsOf      = "2026-06-01"
)

func evalFixtureChunks() []EvalFixtureChunk {
	published := "2026-01-01"
	future := "2026-07-01"
	return []EvalFixtureChunk{
		{
			ID: evalChunkOne, DocumentID: evalDocID, UnitID: evalUnitID,
			Title: "Pendaftaran Murid Baru", Content: "pendaftaran murid baru dibuka setiap tahun",
			DocumentStatus: "published", VersionStatus: "published", PublishedAt: &published, Sequence: 0,
		},
		{
			ID: evalChunkTwo, DocumentID: evalDocID, UnitID: evalUnitID,
			Title: "Biaya Sekolah", Content: "informasi biaya sekolah dan pembayaran",
			DocumentStatus: "published", VersionStatus: "published", PublishedAt: &published, Sequence: 1,
		},
		{
			ID: evalChunkLate, DocumentID: evalDocID, UnitID: evalUnitID,
			Title: "Kegiatan Mendatang", Content: "kegiatan sekolah mendatang",
			DocumentStatus: "published", VersionStatus: "published", PublishedAt: &future, Sequence: 2,
		},
	}
}

func evalFixtureManifest() EvalFixtureManifest {
	chunks := evalFixtureChunks()
	return EvalFixtureManifest{
		ManifestVersion: EvalManifestVersion,
		FixtureOnly:     true,
		LabelProvenance: "manual fixture labels",
		AsOf:            evalAsOf,
		CorpusHash:      EvalFixtureCorpusHash(chunks, evalAsOf),
		Profiles: []embedding.Profile{{
			ID: embedding.ProfileVoyageLiteID, Provider: "voyage", Model: embedding.VoyageLiteModel,
			Dimension: embedding.Dimensions, Role: embedding.RolePrimary,
			AdapterVersion: embedding.AdapterVersion,
			Settings:       json.RawMessage(`{"min_cosine_similarity":1}`),
		}},
		Questions: []EvalQuestion{
			{
				ID: "q-answer", Question: "pendaftaran murid", UnitScope: evalUnitID,
				Bucket: "exact", ExpectedOutcome: "ANSWER",
				ExpectedChunkIDs: []string{evalChunkOne}, ExpectedAnswerPoints: []string{"pendaftaran dibuka"},
			},
			{
				ID: "q-no-answer", Question: "zzzzzz", UnitScope: "all_units",
				Bucket: "no-answer", ExpectedOutcome: "NO_ANSWER",
			},
		},
		Chunks: chunks,
	}
}

func TestEvalFixtureValidationRejectsUnsafeOrInconsistentManifests(t *testing.T) {
	valid := evalFixtureManifest()
	if err := ValidateEvalFixtureManifest(&valid); err != nil {
		t.Fatalf("valid fixture rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*EvalFixtureManifest)
	}{
		{"non fixture", func(m *EvalFixtureManifest) { m.FixtureOnly = false }},
		{"missing provenance", func(m *EvalFixtureManifest) { m.LabelProvenance = " " }},
		{"wrong manifest version", func(m *EvalFixtureManifest) { m.ManifestVersion = "2" }},
		{"bad as_of", func(m *EvalFixtureManifest) { m.AsOf = "01-06-2026" }},
		{"no profiles", func(m *EvalFixtureManifest) { m.Profiles = nil }},
		{"duplicate profile", func(m *EvalFixtureManifest) { m.Profiles = append(m.Profiles, m.Profiles[0]) }},
		{"invalid profile id", func(m *EvalFixtureManifest) { m.Profiles[0].ID = "not-a-uuid" }},
		{"invalid profile settings", func(m *EvalFixtureManifest) { m.Profiles[0].Settings = json.RawMessage(`{"min_cosine_similarity":2}`) }},
		{"empty corpus", func(m *EvalFixtureManifest) { m.Chunks = nil; m.CorpusHash = EvalFixtureCorpusHash(nil, m.AsOf) }},
		{"corpus hash mismatch", func(m *EvalFixtureManifest) { m.CorpusHash = "deadbeef" }},
		{"invalid chunk id", func(m *EvalFixtureManifest) { m.Chunks[0].ID = "bad" }},
		{"duplicate chunk id", func(m *EvalFixtureManifest) {
			m.Chunks[1].ID = m.Chunks[0].ID
			m.CorpusHash = EvalFixtureCorpusHash(m.Chunks, m.AsOf)
		}},
		{"invalid published date", func(m *EvalFixtureManifest) {
			bad := "2026-99-99"
			m.Chunks[0].PublishedAt = &bad
			m.CorpusHash = EvalFixtureCorpusHash(m.Chunks, m.AsOf)
		}},
		{"no questions", func(m *EvalFixtureManifest) { m.Questions = nil }},
		{"duplicate question id", func(m *EvalFixtureManifest) { m.Questions[1].ID = m.Questions[0].ID }},
		{"invalid bucket", func(m *EvalFixtureManifest) { m.Questions[0].Bucket = "unknown" }},
		{"invalid unit scope", func(m *EvalFixtureManifest) { m.Questions[0].UnitScope = "00000000-0000-0000-0000-000000000000" }},
		{"invalid outcome", func(m *EvalFixtureManifest) { m.Questions[0].ExpectedOutcome = "MAYBE" }},
		{"answer without gold", func(m *EvalFixtureManifest) { m.Questions[0].ExpectedChunkIDs = nil }},
		{"answer unknown chunk", func(m *EvalFixtureManifest) { m.Questions[0].ExpectedChunkIDs = []string{evalUnitID} }},
		{"answer ineligible future chunk", func(m *EvalFixtureManifest) {
			m.Questions[0].ExpectedChunkIDs = []string{evalChunkLate}
			m.CorpusHash = EvalFixtureCorpusHash(m.Chunks, m.AsOf)
		}},
		{"no answer with gold", func(m *EvalFixtureManifest) { m.Questions[1].ExpectedChunkIDs = []string{evalChunkOne} }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			manifest := evalFixtureManifest()
			test.mutate(&manifest)
			if err := ValidateEvalFixtureManifest(&manifest); err == nil {
				t.Fatalf("invalid manifest accepted: %+v", manifest)
			}
		})
	}
	raw, err := json.Marshal(map[string]any{"manifest_version": EvalManifestVersion})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RunFixtureEvaluation(raw); err == nil {
		t.Fatal("malformed manifest accepted")
	}
	if _, err := RunFixtureEvaluation([]byte(`not json`)); err == nil {
		t.Fatal("non-JSON manifest accepted")
	}
}

func TestEvalFixtureReportIsDeterministicAndHonest(t *testing.T) {
	manifest := evalFixtureManifest()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	first, err := RunFixtureEvaluation(raw)
	if err != nil {
		t.Fatal(err)
	}
	second, err := RunFixtureEvaluation(raw)
	if err != nil {
		t.Fatal(err)
	}
	if first.ReportSHA256 == "" || first.ReportSHA256 != second.ReportSHA256 || first.ManifestSHA256 != second.ManifestSHA256 {
		t.Fatalf("report not deterministic: %+v vs %+v", first, second)
	}
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	if string(firstJSON) != string(secondJSON) {
		t.Fatal("deterministic evaluation reports differ")
	}
	if !first.FixtureOnly || first.LabelProvenance != "manual fixture labels" || first.AsOf != evalAsOf || first.CorpusHash != manifest.CorpusHash {
		t.Fatalf("report lost frozen metadata: %+v", first)
	}
	if first.Constants.RRFK != 60 || first.Constants.CandidatePool != 20 || first.Constants.MaxResults != 5 || first.Constants.ExpectedDimensions != 1024 {
		t.Fatalf("report constants = %+v", first.Constants)
	}
	if len(first.Modes) != 4 {
		t.Fatalf("modes = %d, want 4", len(first.Modes))
	}
	modeByName := map[string]EvalModeReport{}
	for _, mode := range first.Modes {
		modeByName[mode.Mode] = mode
	}
	for _, name := range []string{"fts_only", "vector_raw", "vector_with_floor", "hybrid"} {
		mode, ok := modeByName[name]
		if !ok {
			t.Fatalf("missing mode %s", name)
		}
		if mode.Metrics.QuestionCount != 2 || mode.Metrics.LeakageViolations != 0 {
			t.Fatalf("mode %s metrics = %+v", name, mode.Metrics)
		}
		if len(mode.Questions) != 2 || len(mode.Buckets) != 2 {
			t.Fatalf("mode %s questions/buckets = %d/%d", name, len(mode.Questions), len(mode.Buckets))
		}
	}
	fts := modeByName["fts_only"]
	if fts.Metrics.AnswerCount != 1 || fts.Metrics.NoAnswerCount != 1 || fts.Metrics.RecallAt5 != 1 || fts.Metrics.MRRAt5 != 1 {
		t.Fatalf("fts metrics = %+v", fts.Metrics)
	}
	if fts.Metrics.NoAnswerEmptyRate != 1 || fts.Metrics.MisleadingEvidenceRate != 0 {
		t.Fatalf("fts no-answer metrics = %+v", fts.Metrics)
	}
	floor := modeByName["vector_with_floor"]
	for _, question := range floor.Questions {
		if len(question.ReturnedChunkIDs) != 0 {
			t.Fatalf("cosine floor 1 returned results for %s: %+v", question.ID, question.ReturnedChunkIDs)
		}
	}
	if floor.Metrics.NoAnswerEmptyRate != 1 {
		t.Fatalf("floor no-answer rate = %+v", floor.Metrics)
	}
}

func TestEvalLeakageAndScoring(t *testing.T) {
	leakedChunk := uuid.New()
	results := []Result{
		{ChunkID: uuid.MustParse(evalChunkOne), Score: 0.9},
		{ChunkID: leakedChunk, Score: 0.8},
	}
	question := EvalQuestion{
		ID: "q", Bucket: "exact", ExpectedOutcome: "ANSWER",
		ExpectedChunkIDs: []string{evalChunkOne, evalChunkTwo},
	}
	report := scoreQuestion(question, results, map[string]bool{evalChunkOne: true})
	if !report.LeakageViolation {
		t.Fatal("ineligible returned chunk was not flagged as leakage")
	}
	if report.RecallAt5 != 0.5 || report.ReciprocalRank != 1 {
		t.Fatalf("score report = %+v", report)
	}
	if report.NDCGAt5 <= 0 || report.NDCGAt5 > 1 {
		t.Fatalf("ndcg = %v", report.NDCGAt5)
	}
	metrics := aggregateMetrics([]EvalQuestionReport{report}, []EvalQuestion{question})
	if metrics.LeakageViolations != 1 || metrics.AnswerCount != 1 || metrics.QuestionCount != 1 {
		t.Fatalf("aggregate metrics = %+v", metrics)
	}
	// NO_ANSWER returning eligible evidence is misleading.
	noAnswer := EvalQuestion{ID: "n", Bucket: "no-answer", ExpectedOutcome: "NO_ANSWER"}
	noAnswerReport := scoreQuestion(noAnswer, results, map[string]bool{evalChunkOne: true, leakedChunk.String(): true})
	noAnswerMetrics := aggregateMetrics([]EvalQuestionReport{noAnswerReport}, []EvalQuestion{noAnswer})
	if noAnswerMetrics.NoAnswerCount != 1 || noAnswerMetrics.NoAnswerEmptyRate != 0 || noAnswerMetrics.MisleadingEvidenceRate != 1 {
		t.Fatalf("no-answer metrics = %+v", noAnswerMetrics)
	}
}
