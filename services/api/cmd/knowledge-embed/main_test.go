package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

func writeEvalManifest(t *testing.T, dir string) (string, knowledge.EvalFixtureManifest) {
	t.Helper()
	published := "2026-01-01"
	chunks := []knowledge.EvalFixtureChunk{{
		ID: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", DocumentID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		UnitID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", Title: "Pendaftaran",
		Content: "pendaftaran murid baru", DocumentStatus: "published", VersionStatus: "published",
		PublishedAt: &published,
	}}
	manifest := knowledge.EvalFixtureManifest{
		ManifestVersion: knowledge.EvalManifestVersion, FixtureOnly: true,
		LabelProvenance: "manual fixture labels", AsOf: "2026-06-01",
		CorpusHash: knowledge.EvalFixtureCorpusHash(chunks, "2026-06-01"),
		Profiles: []embedding.Profile{{
			ID: embedding.ProfileVoyageLiteID, Provider: "voyage", Model: embedding.VoyageLiteModel,
			Dimension: embedding.Dimensions, Role: embedding.RolePrimary,
			AdapterVersion: embedding.AdapterVersion,
		}},
		Questions: []knowledge.EvalQuestion{{
			ID: "q1", Question: "pendaftaran", UnitScope: "all_units", Bucket: "exact",
			ExpectedOutcome: "ANSWER", ExpectedChunkIDs: []string{chunks[0].ID},
			ExpectedAnswerPoints: []string{"pendaftaran dibuka"},
		}},
		Chunks: chunks,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, manifest
}

func TestEvaluateCommandIsOfflineAndDeterministic(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("VOYAGE_API_KEY", "")
	t.Setenv("NEURALWATT_API_KEY", "")
	dir := t.TempDir()
	manifestPath, _ := writeEvalManifest(t, dir)
	outputPath := filepath.Join(dir, "report.json")

	var stdout, stderr bytes.Buffer
	if err := run([]string{"evaluate", "--manifest", manifestPath, "--output", outputPath}, &stdout, &stderr); err != nil {
		t.Fatalf("evaluate failed: %v stderr=%s", err, stderr.String())
	}
	var summary struct {
		Output       string `json:"output"`
		ReportSHA256 string `json:"report_sha256"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("summary JSON: %v (%s)", err, stdout.String())
	}
	if summary.Output != outputPath || summary.ReportSHA256 == "" {
		t.Fatalf("summary = %+v", summary)
	}
	raw, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	var report knowledge.EvalReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.ReportSHA256 != summary.ReportSHA256 || !report.FixtureOnly || len(report.Modes) != 4 {
		t.Fatalf("report = %+v", report)
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"evaluate", "--manifest", manifestPath}, &stdout, &stderr); err != nil {
		t.Fatalf("evaluate stdout failed: %v", err)
	}
	var direct knowledge.EvalReport
	if err := json.Unmarshal(stdout.Bytes(), &direct); err != nil {
		t.Fatalf("direct report JSON: %v", err)
	}
	if direct.ReportSHA256 != summary.ReportSHA256 {
		t.Fatalf("report hash changed between runs: %s vs %s", direct.ReportSHA256, summary.ReportSHA256)
	}
}

func TestEvaluateCommandRejectsInvalidArguments(t *testing.T) {
	cases := [][]string{
		{},
		{"unknown"},
		{"evaluate"},
		{"evaluate", "--manifest", "/does/not/exist.json"},
		{"evaluate", "extra"},
		{"evaluate", "--bad-flag"},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err == nil {
			t.Fatalf("args %v accepted", args)
		}
	}
}

func TestEvaluateCorpusFailsClosedWithoutExplicitLiveMode(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_LIVE", "false")
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL", "")
	t.Setenv("VOYAGE_API_KEY", "")
	t.Setenv("NEURALWATT_API_KEY", "")
	manifestPath, _ := writeEvalManifest(t, t.TempDir())
	var stdout, stderr bytes.Buffer
	err := run([]string{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "KNOWLEDGE_EMBEDDING_EVAL_LIVE") {
		t.Fatalf("error = %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestEvaluateCorpusRejectsFixtureManifestBeforeDatabaseOrProviderUse(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_LIVE", "true")
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL", "")
	t.Setenv("VOYAGE_API_KEY", "")
	t.Setenv("NEURALWATT_API_KEY", "")
	manifestPath, _ := writeEvalManifest(t, t.TempDir())
	var stdout, stderr bytes.Buffer
	err := run([]string{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "fixture-only manifest is rejected") {
		t.Fatalf("error = %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestEvaluateCorpusRejectsInvalidRRFAndVerifierCacheBeforeDatabaseUse(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_LIVE", "true")
	t.Setenv("KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL", "")
	t.Setenv("KNOWLEDGE_RRF_FTS_WEIGHT", "")
	t.Setenv("KNOWLEDGE_RRF_VECTOR_WEIGHT", "")
	t.Setenv("VOYAGE_API_KEY", "")
	t.Setenv("NEURALWATT_API_KEY", "")
	dir := t.TempDir()
	manifestPath, _ := writeEvalManifest(t, dir)
	badCache := filepath.Join(dir, "bad-verifier-cache.json")
	if err := os.WriteFile(badCache, []byte(`{"cache_version":"1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := [][]string{
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--rrf-fts-weight", "-1"},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--rrf-vector-weight", "-1"},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--rrf-fts-weight", "-0.5"},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--rrf-vector-weight", "-0.1"},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--rrf-fts-weight", "NaN"},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--rrf-vector-weight", "+Inf"},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--verifier-cache", badCache},
		{"evaluate-corpus", "--manifest", manifestPath, "--as-of", "2026-06-01", "--verifier-cache", filepath.Join(dir, "missing.json")},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err == nil || stdout.Len() != 0 {
			t.Fatalf("args %v accepted or wrote stdout: err=%v stdout=%q", args, err, stdout.String())
		}
	}
}
