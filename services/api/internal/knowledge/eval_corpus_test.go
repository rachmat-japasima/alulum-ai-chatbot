package knowledge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const (
	evalTestUnitA   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	evalTestUnitB   = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	evalTestCodeSHA = "1111111111111111111111111111111111111111"
)

func evalTestStringPointer(value string) *string { return &value }

func evalTestChunk(id, documentID, versionID, unitID, title, content, documentStatus, versionStatus string, archived bool, publishedAt, validFrom, validUntil *string, sequence int) EvalCorpusChunk {
	return EvalCorpusChunk{
		ID: id, DocumentID: documentID, VersionID: versionID, VersionNumber: 1,
		UnitID: unitID, Title: title, Content: content, ContentSHA256: sha256Hex([]byte(content)),
		DocumentStatus: documentStatus, VersionStatus: versionStatus, Archived: archived,
		PublishedAt: publishedAt, ValidFrom: validFrom, ValidUntil: validUntil, Sequence: sequence,
	}
}

func validEvalCorpusManifest(t *testing.T) EvalCorpusManifest {
	t.Helper()
	may := evalTestStringPointer("2026-05-01T08:00:00Z")
	jan := evalTestStringPointer("2026-01-01T08:00:00Z")
	may20 := evalTestStringPointer("2026-05-20T08:00:00Z")
	may10 := evalTestStringPointer("2026-05-10T08:00:00Z")
	july := evalTestStringPointer("2026-07-01T08:00:00Z")
	validMay := evalTestStringPointer("2026-05-01")
	validJune := evalTestStringPointer("2026-06-30")
	validJuly := evalTestStringPointer("2026-07-01")
	validMayEnd := evalTestStringPointer("2026-05-31")
	chunks := []EvalCorpusChunk{
		evalTestChunk("10000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000001", "30000000-0000-4000-8000-000000000001", evalTestUnitA, "Pendaftaran", "pendaftaran siswa baru dibuka", "published", "published", false, may, validMay, validJune, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000002", "20000000-0000-4000-8000-000000000001", "30000000-0000-4000-8000-000000000001", evalTestUnitA, "Pendaftaran", "biaya pendaftaran siswa baru", "published", "published", false, may, validMay, validJune, 1),
		evalTestChunk("10000000-0000-4000-8000-000000000003", "20000000-0000-4000-8000-000000000002", "30000000-0000-4000-8000-000000000002", evalTestUnitA, "Masa depan", "pendaftaran khusus masa depan", "published", "published", false, may, validJuly, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000004", "20000000-0000-4000-8000-000000000003", "30000000-0000-4000-8000-000000000003", evalTestUnitA, "Kedaluwarsa", "pendaftaran kedaluwarsa", "published", "published", false, jan, nil, validMayEnd, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000005", "20000000-0000-4000-8000-000000000004", "30000000-0000-4000-8000-000000000004", evalTestUnitA, "Draft", "pendaftaran draft", "draft", "published", false, may, nil, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000006", "20000000-0000-4000-8000-000000000005", "30000000-0000-4000-8000-000000000005", evalTestUnitA, "Arsip", "pendaftaran arsip", "published", "published", true, may, nil, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000007", "20000000-0000-4000-8000-000000000006", "30000000-0000-4000-8000-000000000006", evalTestUnitA, "Superseded", "pendaftaran lama", "published", "superseded", false, nil, nil, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000008", "20000000-0000-4000-8000-000000000007", "30000000-0000-4000-8000-000000000007", evalTestUnitA, "Empty", "   ", "published", "published", false, may, nil, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000009", "20000000-0000-4000-8000-000000000008", "30000000-0000-4000-8000-000000000008", evalTestUnitB, "Cabang", "pendaftaran cabang tersedia", "published", "published", false, may20, nil, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000010", "20000000-0000-4000-8000-000000000009", "30000000-0000-4000-8000-000000000009", evalTestUnitA, "Belum terbit", "pendaftaran belum terbit", "published", "published", false, july, nil, nil, 0),
		evalTestChunk("10000000-0000-4000-8000-000000000011", "20000000-0000-4000-8000-000000000010", "30000000-0000-4000-8000-000000000010", evalTestUnitA, "Tanpa jawaban", "pendaftaran tanpa jawaban", "published", "published", false, may10, nil, nil, 0),
	}
	schemaHash, err := EvalCorpusSchemaHash()
	if err != nil {
		t.Fatal(err)
	}
	settings := json.RawMessage(`{"min_cosine_similarity":0.6}`)
	profiles := []embedding.Profile{
		{ID: embedding.ProfileVoyageLiteID, Provider: "voyage", Model: embedding.VoyageLiteModel, Dimension: embedding.Dimensions, Role: embedding.RolePrimary, AdapterVersion: embedding.AdapterVersion, Settings: settings},
		{ID: embedding.ProfileQwenFallbackID, Provider: "neuralwatt", Model: embedding.QwenFallbackModel, Dimension: embedding.Dimensions, Role: embedding.RoleFallback, AdapterVersion: embedding.AdapterVersion, Settings: settings},
		{ID: embedding.ProfileVoyageEvaluationID, Provider: "voyage", Model: embedding.VoyageEvaluationModel, Dimension: embedding.Dimensions, Role: embedding.RoleEvaluation, AdapterVersion: embedding.AdapterVersion, Settings: settings},
	}
	questions := []EvalCorpusQuestion{
		{ID: "q-exact", Split: "dev", Question: "pendaftaran siswa", UnitScope: evalTestUnitA, Bucket: "exact", ExpectedOutcome: "ANSWER", ExpectedChunkIDs: []string{chunks[0].ID}, ExpectedAnswerPoints: []string{"siswa baru dibuka"}},
		{ID: "q-multi", Split: "test", Question: "pendaftaran biaya siswa", UnitScope: evalTestUnitA, Bucket: "multi-evidence", ExpectedOutcome: "ANSWER", ExpectedChunkIDs: []string{chunks[0].ID, chunks[1].ID}, ExpectedAnswerPoints: []string{"siswa baru", "biaya pendaftaran"}},
		{ID: "q-all", Split: "dev", Question: "pendaftaran cabang", UnitScope: "all_units", Bucket: "paraphrase", ExpectedOutcome: "ANSWER", ExpectedChunkIDs: []string{chunks[8].ID}, ExpectedAnswerPoints: []string{"cabang tersedia"}},
		{ID: "q-noanswer-trap", Split: "test", Question: "pendaftaran tanpa jawaban", UnitScope: evalTestUnitA, Bucket: "no-answer", ExpectedOutcome: "NO_ANSWER"},
		{ID: "q-noanswer-empty", Split: "dev", Question: "zzz kosong", UnitScope: evalTestUnitA, Bucket: "no-answer", ExpectedOutcome: "NO_ANSWER"},
	}
	manifest := EvalCorpusManifest{
		ManifestVersion: EvalCorpusManifestVersion, FixtureOnly: false,
		LabelProvenance: "manual_locked", LabelsLockedAt: "2026-12-20T00:00:00Z",
		AsOf: "2026-06-01", SchemaHash: schemaHash, CodeSHA: evalTestCodeSHA,
		Profiles: profiles, Questions: questions, Chunks: chunks,
	}
	manifest.CorpusHash = EvalCorpusCorpusHash(manifest.Chunks, manifest.AsOf)
	return manifest
}

func cloneEvalCorpusManifest(t *testing.T, manifest EvalCorpusManifest) EvalCorpusManifest {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var cloned EvalCorpusManifest
	if err := json.Unmarshal(raw, &cloned); err != nil {
		t.Fatal(err)
	}
	return cloned
}

func writeEvalCorpusManifest(t *testing.T, manifest EvalCorpusManifest) (string, []byte) {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, raw
}

func TestValidateEvalCorpusManifestRejectsInvalidAndIncompleteLabels(t *testing.T) {
	base := validEvalCorpusManifest(t)
	schemaHash, _ := EvalCorpusSchemaHash()
	if err := ValidateEvalCorpusManifest(&base, schemaHash, evalTestCodeSHA); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*EvalCorpusManifest)
	}{
		{"fixture only", func(m *EvalCorpusManifest) { m.FixtureOnly = true }},
		{"retrieval-derived labels", func(m *EvalCorpusManifest) { m.LabelProvenance = "retrieval_derived" }},
		{"missing floor", func(m *EvalCorpusManifest) { m.Profiles[0].Settings = json.RawMessage(`{}`) }},
		{"unknown gold chunk", func(m *EvalCorpusManifest) {
			m.Questions[0].ExpectedChunkIDs = []string{"99999999-9999-4999-8999-999999999999"}
		}},
		{"ineligible gold chunk", func(m *EvalCorpusManifest) { m.Questions[0].ExpectedChunkIDs = []string{m.Chunks[2].ID} }},
		{"empty answer points", func(m *EvalCorpusManifest) { m.Questions[0].ExpectedAnswerPoints = []string{" "} }},
		{"multi evidence with one gold", func(m *EvalCorpusManifest) { m.Questions[1].ExpectedChunkIDs = m.Questions[1].ExpectedChunkIDs[:1] }},
		{"missing test split", func(m *EvalCorpusManifest) {
			for index := range m.Questions {
				m.Questions[index].Split = "dev"
			}
		}},
		{"invalid bucket", func(m *EvalCorpusManifest) { m.Questions[0].Bucket = "unknown" }},
		{"missing no-answer", func(m *EvalCorpusManifest) { m.Questions = m.Questions[:3] }},
		{"future lock", func(m *EvalCorpusManifest) { m.LabelsLockedAt = "2999-01-01T00:00:00Z" }},
		{"corpus hash mismatch", func(m *EvalCorpusManifest) { m.CorpusHash = strings.Repeat("0", 64) }},
		{"schema hash mismatch", func(m *EvalCorpusManifest) { m.SchemaHash = strings.Repeat("0", 64) }},
		{"code hash mismatch", func(m *EvalCorpusManifest) { m.CodeSHA = strings.Repeat("0", 40) }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			manifest := cloneEvalCorpusManifest(t, base)
			testCase.mutate(&manifest)
			if err := ValidateEvalCorpusManifest(&manifest, schemaHash, evalTestCodeSHA); err == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
}

func TestDecodeEvalCorpusManifestIsStrict(t *testing.T) {
	manifest := validEvalCorpusManifest(t)
	raw, _ := json.Marshal(manifest)
	if _, err := DecodeEvalCorpusManifest(append(raw, []byte(" {}")...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	unknown := strings.Replace(string(raw), `"as_of":"2026-06-01"`, `"as_of":"2026-06-01","unexpected":true`, 1)
	if _, err := DecodeEvalCorpusManifest([]byte(unknown)); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func evalTestUnitVector(axis int) []float32 {
	vector := make([]float32, embedding.Dimensions)
	vector[axis] = 1
	return vector
}

func evalTestCache(t *testing.T, manifest EvalCorpusManifest, manifestSHA string) *EvalVectorCache {
	t.Helper()
	cache := &EvalVectorCache{
		CacheVersion: EvalVectorCacheVersion, ManifestSHA256: manifestSHA,
		CorpusHash: manifest.CorpusHash, AsOf: manifest.AsOf,
	}
	for _, profile := range manifest.Profiles {
		settingsSHA, err := evalProfileSettingsSHA(profile)
		if err != nil {
			t.Fatal(err)
		}
		cached := EvalVectorCacheProfile{
			ProfileID: profile.ID, Provider: profile.Provider, Model: profile.Model,
			Dimension: profile.Dimension, Role: profile.Role, AdapterVersion: profile.AdapterVersion,
			SettingsSHA256: settingsSHA, QueryFormat: evalProfileQueryFormat(profile),
		}
		for _, chunk := range manifest.Chunks {
			if evalCorpusIndexableChunk(chunk) {
				cached.Documents = append(cached.Documents, EvalVectorCacheItem{ChunkID: chunk.ID, ContentSHA256: chunk.ContentSHA256, Vector: evalTestUnitVector(0)})
			}
		}
		for _, question := range manifest.Questions {
			cached.Queries = append(cached.Queries, EvalVectorCacheQuery{QuestionID: question.ID, QuestionSHA256: sha256Hex([]byte(question.Question)), Vector: evalTestUnitVector(0)})
		}
		cache.Profiles = append(cache.Profiles, cached)
	}
	return cache
}

func TestValidateEvalVectorCacheRequiresExactCoverage(t *testing.T) {
	manifest := validEvalCorpusManifest(t)
	raw, _ := json.Marshal(manifest)
	cache := evalTestCache(t, manifest, sha256Hex(raw))
	if err := ValidateEvalVectorCache(cache, manifest, sha256Hex(raw)); err != nil {
		t.Fatalf("valid cache rejected: %v", err)
	}
	cache.Profiles[0].Documents = cache.Profiles[0].Documents[:len(cache.Profiles[0].Documents)-1]
	if err := ValidateEvalVectorCache(cache, manifest, sha256Hex(raw)); err == nil {
		t.Fatal("incomplete cache accepted")
	}
}

func TestEvalMetricsBootstrapIsDeterministic(t *testing.T) {
	questions := []EvalCorpusQuestion{
		{ID: "a", ExpectedOutcome: "ANSWER"},
		{ID: "b", ExpectedOutcome: "ANSWER"},
		{ID: "c", ExpectedOutcome: "NO_ANSWER"},
		{ID: "d", ExpectedOutcome: "NO_ANSWER"},
	}
	reports := []EvalCorpusQuestionReport{
		{ID: "a", RecallAt5: 1, ReciprocalRank: 1, NDCGAt5: 1},
		{ID: "b", RecallAt5: 0.5, ReciprocalRank: 0.5, NDCGAt5: 0.5},
		{ID: "c", Empty: true},
		{ID: "d", Empty: false},
	}
	first := aggregateEvalCorpusMetrics(questions, reports, strings.Repeat("a", 64), "mode", "all")
	second := aggregateEvalCorpusMetrics(questions, reports, strings.Repeat("a", 64), "mode", "all")
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("bootstrap metrics are not deterministic: %+v vs %+v", first, second)
	}
	if first.RecallAt5 != 0.75 || first.NoAnswerEmptyRate != 0.5 || first.LeakageViolations != 0 {
		t.Fatalf("metrics = %+v", first)
	}
}

func TestRunEvalCorpusFailsClosedWithoutExplicitLiveMode(t *testing.T) {
	_, err := RunEvalCorpus(context.Background(), EvalCorpusRunOptions{
		Live: false, ManifestPath: "unused.json", AsOf: "2026-06-01",
	})
	if err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_EMBEDDING_EVAL_LIVE") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunEvalCorpusRejectsAsOfMismatchBeforeProviderOrDatabaseUse(t *testing.T) {
	stubEvalCorpusRuntimeHashes(t)
	manifest := validEvalCorpusManifest(t)
	manifestPath, _ := writeEvalCorpusManifest(t, manifest)
	_, err := RunEvalCorpus(context.Background(), EvalCorpusRunOptions{
		Live: true, ManifestPath: manifestPath, AsOf: "2026-06-02",
	})
	if err == nil || !strings.Contains(err.Error(), "does not match manifest as_of") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunEvalCorpusLivePreflightFailsBeforeDatabaseCreation(t *testing.T) {
	stubEvalCorpusRuntimeHashes(t)
	manifest := validEvalCorpusManifest(t)
	manifestPath, _ := writeEvalCorpusManifest(t, manifest)
	_, err := RunEvalCorpus(context.Background(), EvalCorpusRunOptions{
		Live: true, ManifestPath: manifestPath, AsOf: manifest.AsOf,
		AdminDatabaseURL: "not-a-postgres-url",
	})
	if err == nil || !strings.Contains(err.Error(), "provider configuration") {
		t.Fatalf("error = %v", err)
	}
}
