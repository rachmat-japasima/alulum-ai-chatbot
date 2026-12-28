package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
)

const (
	EvalCorpusManifestVersion = "1"
	EvalVectorCacheVersion    = "1"
	EvalCorpusReportVersion   = "1"
	evalBootstrapIterations   = 1000
	evalMaxRetrievalResults   = 5
	evalCandidatePoolDefault  = 20
)

// EvalCorpusChunk carries the frozen document/version/chunk metadata that is
// materialized into an isolated scratch schema. Content is never copied into
// reports or caches; only its SHA-256 is carried forward.
type EvalCorpusChunk struct {
	ID             string  `json:"id"`
	DocumentID     string  `json:"document_id"`
	VersionID      string  `json:"version_id"`
	VersionNumber  int     `json:"version_number"`
	UnitID         string  `json:"unit_id"`
	Title          string  `json:"title"`
	Content        string  `json:"content"`
	ContentSHA256  string  `json:"content_sha256"`
	DocumentStatus string  `json:"document_status"`
	VersionStatus  string  `json:"version_status"`
	Archived       bool    `json:"archived"`
	PublishedAt    *string `json:"published_at"`
	ValidFrom      *string `json:"valid_from"`
	ValidUntil     *string `json:"valid_until"`
	Sequence       int     `json:"sequence"`
}

type EvalCorpusQuestion struct {
	ID                   string   `json:"id"`
	Split                string   `json:"split"`
	Question             string   `json:"question"`
	UnitScope            string   `json:"unit_scope"`
	Bucket               string   `json:"bucket"`
	ExpectedOutcome      string   `json:"expected_outcome"`
	ExpectedChunkIDs     []string `json:"expected_chunk_ids"`
	ExpectedAnswerPoints []string `json:"expected_answer_points"`
}

type EvalCorpusManifest struct {
	ManifestVersion string               `json:"manifest_version"`
	FixtureOnly     bool                 `json:"fixture_only"`
	LabelProvenance string               `json:"label_provenance"`
	LabelsLockedAt  string               `json:"labels_locked_at"`
	AsOf            string               `json:"as_of"`
	CorpusHash      string               `json:"corpus_hash"`
	SchemaHash      string               `json:"schema_hash"`
	CodeSHA         string               `json:"code_sha"`
	Profiles        []embedding.Profile  `json:"profiles"`
	Questions       []EvalCorpusQuestion `json:"questions"`
	Chunks          []EvalCorpusChunk    `json:"chunks"`
}

// EvalVectorCache stores only normalized vectors and integrity hashes. It
// never stores source text, prompts, responses, credentials, or endpoints.
type EvalVectorCache struct {
	CacheVersion   string                   `json:"cache_version"`
	ManifestSHA256 string                   `json:"manifest_sha256"`
	CorpusHash     string                   `json:"corpus_hash"`
	AsOf           string                   `json:"as_of"`
	Profiles       []EvalVectorCacheProfile `json:"profiles"`
}

type EvalVectorCacheProfile struct {
	ProfileID      string                 `json:"profile_id"`
	Provider       string                 `json:"provider"`
	Model          string                 `json:"model"`
	Dimension      int                    `json:"dimension"`
	Role           string                 `json:"role"`
	AdapterVersion string                 `json:"adapter_version"`
	SettingsSHA256 string                 `json:"settings_sha256"`
	QueryFormat    string                 `json:"query_format"`
	ResponseModels []string               `json:"response_models,omitempty"`
	Documents      []EvalVectorCacheItem  `json:"documents"`
	Queries        []EvalVectorCacheQuery `json:"queries"`
}

type EvalVectorCacheItem struct {
	ChunkID       string    `json:"chunk_id"`
	ContentSHA256 string    `json:"content_sha256"`
	Vector        []float32 `json:"vector"`
}

type EvalVectorCacheQuery struct {
	QuestionID     string    `json:"question_id"`
	QuestionSHA256 string    `json:"question_sha256"`
	Vector         []float32 `json:"vector"`
}

type EvalCorpusConstants struct {
	RRFK                int     `json:"rrf_k"`
	RRFFTSWeight        float64 `json:"rrf_fts_weight"`
	RRFVectorWeight     float64 `json:"rrf_vector_weight"`
	CandidatePool       int     `json:"candidate_pool"`
	MaxResults          int     `json:"max_results"`
	ExpectedDimensions  int     `json:"expected_dimensions"`
	HNSWEFSearch        int     `json:"hnsw_ef_search"`
	VectorBudgetMS      int64   `json:"vector_budget_ms"`
	BootstrapIterations int     `json:"bootstrap_iterations"`
}

type EvalCorpusConfidenceInterval struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
}

type EvalCorpusMetrics struct {
	QuestionCount              int                          `json:"question_count"`
	AnswerCount                int                          `json:"answer_count"`
	NoAnswerCount              int                          `json:"no_answer_count"`
	RecallAt5                  float64                      `json:"recall_at_5"`
	RecallAt5CI95              EvalCorpusConfidenceInterval `json:"recall_at_5_ci95"`
	MRRAt5                     float64                      `json:"mrr_at_5"`
	MRRAt5CI95                 EvalCorpusConfidenceInterval `json:"mrr_at_5_ci95"`
	NDCGAt5                    float64                      `json:"ndcg_at_5"`
	NDCGAt5CI95                EvalCorpusConfidenceInterval `json:"ndcg_at_5_ci95"`
	NoAnswerEmptyRate          float64                      `json:"no_answer_empty_rate"`
	NoAnswerEmptyRateCI95      EvalCorpusConfidenceInterval `json:"no_answer_empty_rate_ci95"`
	MisleadingEvidenceRate     float64                      `json:"misleading_evidence_rate_proxy"`
	MisleadingEvidenceRateCI95 EvalCorpusConfidenceInterval `json:"misleading_evidence_rate_proxy_ci95"`
	LeakageViolations          int                          `json:"leakage_violations"`
}

type EvalCorpusLatency struct {
	Count int     `json:"count"`
	P50MS float64 `json:"p50_ms"`
	P95MS float64 `json:"p95_ms"`
	MaxMS float64 `json:"max_ms"`
}

type EvalCorpusQuestionReport struct {
	ID                string    `json:"id"`
	Split             string    `json:"split"`
	Bucket            string    `json:"bucket"`
	ExpectedOutcome   string    `json:"expected_outcome"`
	Mode              string    `json:"mode"`
	RetrievalPath     string    `json:"retrieval_path"`
	RetrievalOutcome  string    `json:"retrieval_outcome"`
	ReturnedChunkIDs  []string  `json:"returned_chunk_ids"`
	Ranks             []int     `json:"ranks"`
	Scores            []float64 `json:"scores"`
	Empty             bool      `json:"empty"`
	RecallAt5         float64   `json:"recall_at_5"`
	ReciprocalRank    float64   `json:"reciprocal_rank"`
	NDCGAt5           float64   `json:"ndcg_at_5"`
	LeakageViolation  bool      `json:"leakage_violation"`
	VerifierVerdict   string    `json:"verifier_verdict,omitempty"`
	VerifierOutcome   string    `json:"verifier_outcome,omitempty"`
	VerifierErrorCode string    `json:"verifier_error_code,omitempty"`
	LatencyMS         float64   `json:"latency_ms"`
}

type EvalCorpusModeReport struct {
	Mode        string                       `json:"mode"`
	ProfileID   string                       `json:"profile_id,omitempty"`
	Provider    string                       `json:"provider,omitempty"`
	Model       string                       `json:"model,omitempty"`
	QueryFormat string                       `json:"query_format,omitempty"`
	Metrics     EvalCorpusMetrics            `json:"metrics"`
	Buckets     map[string]EvalCorpusMetrics `json:"buckets"`
	Splits      map[string]EvalCorpusMetrics `json:"splits"`
	Questions   []EvalCorpusQuestionReport   `json:"questions"`
	Latency     EvalCorpusLatency            `json:"latency"`
}

type EvalReportProfile struct {
	ID                  string  `json:"id"`
	Provider            string  `json:"provider"`
	Model               string  `json:"model"`
	Role                string  `json:"role"`
	AdapterVersion      string  `json:"adapter_version"`
	QueryFormat         string  `json:"query_format"`
	MinCosineSimilarity float64 `json:"min_cosine_similarity"`
	SettingsSHA256      string  `json:"settings_sha256"`
}

type EvalProviderCost struct {
	Currency string   `json:"currency"`
	Amount   *float64 `json:"amount"`
	Basis    string   `json:"basis"`
}

type EvalProviderUsage struct {
	ProfileID            string           `json:"profile_id"`
	Provider             string           `json:"provider"`
	Model                string           `json:"model"`
	AdapterVersion       string           `json:"adapter_version"`
	DocumentInputs       int              `json:"document_inputs"`
	DocumentBatches      int              `json:"document_batches"`
	QueryRequests        int              `json:"query_requests"`
	ObservedInputTokens  int64            `json:"observed_input_tokens"`
	ObservedTotalTokens  int64            `json:"observed_total_tokens"`
	EstimatedInputTokens int64            `json:"estimated_input_tokens"`
	ProviderLatencyMS    float64          `json:"provider_latency_ms"`
	ResponseModels       []string         `json:"response_models"`
	Cost                 EvalProviderCost `json:"cost"`
}

type EvalProviderDrift struct {
	Compared                bool     `json:"compared"`
	ComparedToCacheSHA256   string   `json:"compared_to_cache_sha256,omitempty"`
	DocumentVectorsCompared int      `json:"document_vectors_compared"`
	DocumentVectorsChanged  int      `json:"document_vectors_changed"`
	QueryVectorsCompared    int      `json:"query_vectors_compared"`
	QueryVectorsChanged     int      `json:"query_vectors_changed"`
	MaxAbsDelta             float64  `json:"max_abs_delta"`
	ModelDrift              bool     `json:"model_drift"`
	Notes                   []string `json:"notes"`
}

type EvalCorpusReport struct {
	ReportVersion       string                 `json:"report_version"`
	ManifestVersion     string                 `json:"manifest_version"`
	FixtureOnly         bool                   `json:"fixture_only"`
	LabelProvenance     string                 `json:"label_provenance"`
	LabelsLockedAt      string                 `json:"labels_locked_at"`
	AsOf                string                 `json:"as_of"`
	ExecutionMode       string                 `json:"execution_mode"`
	StartedAt           string                 `json:"started_at"`
	FinishedAt          string                 `json:"finished_at"`
	GeneratedAt         string                 `json:"generated_at"`
	ManifestSHA256      string                 `json:"manifest_sha256"`
	CorpusHash          string                 `json:"corpus_hash"`
	SchemaHash          string                 `json:"schema_hash"`
	CodeSHA             string                 `json:"code_sha"`
	PgvectorVersion     string                 `json:"pgvector_version"`
	FrozenVectorsSHA256 string                 `json:"frozen_vectors_sha256,omitempty"`
	Constants           EvalCorpusConstants    `json:"constants"`
	Profiles            []EvalReportProfile    `json:"profiles"`
	Modes               []EvalCorpusModeReport `json:"modes"`
	ProviderUsage       []EvalProviderUsage    `json:"provider_usage"`
	VerifierUsage       []EvalVerifierUsage    `json:"verifier_usage"`
	ProviderDrift       EvalProviderDrift      `json:"provider_drift"`
	Notes               []string               `json:"notes"`
	ReportSHA256        string                 `json:"report_sha256"`
}

func EvalCorpusCorpusHash(chunks []EvalCorpusChunk, asOf string) string {
	copied := append([]EvalCorpusChunk(nil), chunks...)
	sort.Slice(copied, func(i, j int) bool { return copied[i].ID < copied[j].ID })
	encoded, _ := json.Marshal(struct {
		AsOf   string            `json:"as_of"`
		Chunks []EvalCorpusChunk `json:"chunks"`
	}{AsOf: asOf, Chunks: copied})
	return sha256Hex(encoded)
}

// EvalCorpusSchemaHash fingerprints the exact ordered up-migrations used by
// the scratch runner (1..15).
func EvalCorpusSchemaHash() (string, error) {
	hash := sha256.New()
	for version := int64(1); version <= 15; version++ {
		matches, err := fs.Glob(migrations.Files, fmt.Sprintf("%06d_*.up.sql", version))
		if err != nil {
			return "", err
		}
		if len(matches) != 1 {
			return "", fmt.Errorf("expected one up migration for version %d, found %d", version, len(matches))
		}
		body, err := fs.ReadFile(migrations.Files, matches[0])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%s\n%d\n", matches[0], len(body))
		_, _ = hash.Write(body)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// EvalCorpusRuntimeCodeSHA returns the VCS revision Go embedded in the
// running binary. Linked Go worktrees may omit that metadata, so a source-run
// fallback verifies a clean Go/migration tree and reads its HEAD. A binary
// without either verifiable source must fail closed.
func EvalCorpusRuntimeCodeSHA() (string, error) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", errors.New("build metadata is unavailable; cannot verify manifest code_sha")
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			value := strings.ToLower(strings.TrimSpace(setting.Value))
			if isHexSHA(value) {
				return value, nil
			}
		}
	}
	return evalCorpusGitCodeSHA()
}

func evalCorpusGitCodeSHA() (string, error) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("binary has no vcs.revision and source path is unavailable")
	}
	root, ok := findEvalCorpusGitRoot(filepath.Dir(sourceFile))
	if !ok {
		return "", errors.New("binary has no vcs.revision; build from the repository with VCS stamping enabled to verify manifest code_sha")
	}
	status, err := exec.Command("git", "-C", root, "status", "--porcelain", "--",
		":(glob)services/api/**/*.go", ":(glob)services/api/migrations/*.sql",
		"services/api/go.mod", "services/api/go.sum").CombinedOutput()
	if err != nil {
		return "", errors.New("binary has no vcs.revision and source revision cannot be verified")
	}
	if strings.TrimSpace(string(status)) != "" {
		return "", errors.New("binary has no vcs.revision and the Go source tree has uncommitted changes")
	}
	revision, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", errors.New("binary has no vcs.revision and source revision cannot be read")
	}
	value := strings.ToLower(strings.TrimSpace(string(revision)))
	if !isHexSHA(value) {
		return "", errors.New("binary has no vcs.revision and source revision is invalid")
	}
	return value, nil
}

func findEvalCorpusGitRoot(start string) (string, bool) {
	directory := filepath.Clean(start)
	for {
		if _, err := os.Stat(filepath.Join(directory, ".git")); err == nil {
			return directory, true
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", false
		}
		directory = parent
	}
}

func EvalCorpusRuntimeHashes() (schemaHash string, codeSHA string, err error) {
	schemaHash, err = EvalCorpusSchemaHash()
	if err != nil {
		return "", "", err
	}
	codeSHA, err = EvalCorpusRuntimeCodeSHA()
	if err != nil {
		return "", "", err
	}
	return schemaHash, codeSHA, nil
}

// DecodeEvalCorpusManifest strictly decodes the real-corpus manifest shape.
func DecodeEvalCorpusManifest(raw []byte) (EvalCorpusManifest, error) {
	var manifest EvalCorpusManifest
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return EvalCorpusManifest{}, fmt.Errorf("decode real evaluation manifest: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return EvalCorpusManifest{}, errors.New("decode real evaluation manifest: trailing JSON content")
	}
	return manifest, nil
}

// DecodeEvalVectorCache strictly decodes a frozen vector cache.
func DecodeEvalVectorCache(raw []byte) (EvalVectorCache, error) {
	var cache EvalVectorCache
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cache); err != nil {
		return EvalVectorCache{}, fmt.Errorf("decode frozen vector cache: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return EvalVectorCache{}, errors.New("decode frozen vector cache: trailing JSON content")
	}
	return cache, nil
}

func isHexSHA(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, ch := range value {
		if !((ch >= 'a' && ch <= 'f') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}

func isSHA256Hex(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && strings.ToLower(value) == value
}

func evalProfileQueryFormat(profile embedding.Profile) string {
	switch profile.Provider {
	case "voyage":
		return fmt.Sprintf("POST /embeddings; model=%s; input_type=query; output_dimension=%d", profile.Model, embedding.Dimensions)
	case "neuralwatt":
		return fmt.Sprintf("POST /embeddings; model=%s; dimensions=%d; input=\"Instruct: %s\\nQuery: <query>\"", profile.Model, embedding.Dimensions, embedding.QwenQueryInstruction)
	default:
		return "unsupported"
	}
}

func evalProfileSettingsSHA(profile embedding.Profile) (string, error) {
	if len(profile.Settings) == 0 || string(profile.Settings) == "null" {
		return "", errors.New("profile settings are required")
	}
	var normalized any
	if err := json.Unmarshal(profile.Settings, &normalized); err != nil {
		return "", errors.New("profile settings are invalid JSON")
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return sha256Hex(encoded), nil
}

func evalProfileIdentity(profile embedding.Profile) (provider, model, role string, ok bool) {
	switch profile.ID {
	case embedding.ProfileVoyageLiteID:
		return "voyage", embedding.VoyageLiteModel, embedding.RolePrimary, true
	case embedding.ProfileQwenFallbackID:
		return "neuralwatt", embedding.QwenFallbackModel, embedding.RoleFallback, true
	case embedding.ProfileVoyageEvaluationID:
		return "voyage", embedding.VoyageEvaluationModel, embedding.RoleEvaluation, true
	default:
		return "", "", "", false
	}
}

var evalDocumentStatuses = map[string]bool{
	"draft": true, "processing": true, "pending_review": true, "approved": true,
	"published": true, "rejected": true, "failed": true, "archived": true,
}

var evalVersionStatuses = map[string]bool{
	"processing": true, "pending_review": true, "approved": true, "published": true,
	"rejected": true, "superseded": true, "archived": true, "failed": true,
}

var evalBuckets = map[string]bool{
	"exact": true, "paraphrase": true, "colloquial": true, "multi-evidence": true, "no-answer": true,
}

type evalDocumentMeta struct {
	Title          string
	UnitID         string
	DocumentStatus string
	Archived       bool
}

type evalVersionMeta struct {
	DocumentID    string
	VersionNumber int
	VersionStatus string
	PublishedAt   *time.Time
	PublishedRaw  *string
	ValidFrom     *string
	ValidUntil    *string
}

func parseEvalPublishedAt(raw *string) (*time.Time, *string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, *raw)
	if err != nil {
		parsed, err = time.Parse("2006-01-02", *raw)
	}
	if err != nil {
		return nil, nil, errors.New("published_at must use RFC3339 or YYYY-MM-DD")
	}
	parsed = parsed.UTC()
	normalized := parsed.Format(time.RFC3339)
	return &parsed, &normalized, nil
}

func evalCorpusChunkEligible(chunk EvalCorpusChunk, unitScope string, asOf time.Time) bool {
	if chunk.DocumentStatus != "published" || chunk.VersionStatus != "published" || chunk.Archived {
		return false
	}
	if chunk.PublishedAt == nil || strings.TrimSpace(chunk.Title) == "" || strings.TrimSpace(chunk.Content) == "" {
		return false
	}
	if strings.TrimSpace(chunk.UnitID) == "" || (unitScope != "all_units" && chunk.UnitID != unitScope) {
		return false
	}
	if chunk.ValidFrom != nil {
		validFrom, err := time.Parse("2006-01-02", *chunk.ValidFrom)
		if err != nil || validFrom.After(asOf) {
			return false
		}
	}
	if chunk.ValidUntil != nil {
		validUntil, err := time.Parse("2006-01-02", *chunk.ValidUntil)
		if err != nil || validUntil.Before(asOf) {
			return false
		}
	}
	if chunk.PublishedAt == nil {
		return false
	}
	published, _, err := parseEvalPublishedAt(chunk.PublishedAt)
	if err != nil || published == nil || !published.Before(asOf.AddDate(0, 0, 1)) {
		return false
	}
	return true
}

// evalCorpusIndexableChunk mirrors the worker's indexing eligibility, which
// intentionally ignores validity-window dates and indexes pending-valid rows.
func evalCorpusIndexableChunk(chunk EvalCorpusChunk) bool {
	return chunk.DocumentStatus == "published" &&
		chunk.VersionStatus == "published" &&
		!chunk.Archived &&
		chunk.PublishedAt != nil &&
		strings.TrimSpace(chunk.UnitID) != "" &&
		strings.TrimSpace(chunk.Title) != "" &&
		strings.TrimSpace(chunk.Content) != ""
}

// ValidateEvalCorpusManifest validates a locked real-corpus manifest against
// the expected migration fingerprint and code revision.
func ValidateEvalCorpusManifest(manifest *EvalCorpusManifest, expectedSchemaHash, expectedCodeSHA string) error {
	if manifest == nil {
		return errors.New("real evaluation manifest is required")
	}
	if manifest.ManifestVersion != EvalCorpusManifestVersion {
		return fmt.Errorf("unsupported real evaluation manifest version %q", manifest.ManifestVersion)
	}
	if manifest.FixtureOnly {
		return errors.New("fixture-only manifest is rejected by evaluate-corpus; use the fixture evaluator for fixture manifests")
	}
	if manifest.LabelProvenance != "manual_locked" {
		return errors.New("label_provenance must be manual_locked; labels must never be derived from retrieval")
	}
	lockedAt, err := time.Parse(time.RFC3339, manifest.LabelsLockedAt)
	if err != nil {
		return errors.New("labels_locked_at must use RFC3339")
	}
	if lockedAt.After(time.Now().UTC().Add(5 * time.Minute)) {
		return errors.New("labels_locked_at must not be in the future")
	}
	asOf, err := time.Parse("2006-01-02", manifest.AsOf)
	if err != nil {
		return errors.New("as_of must use YYYY-MM-DD")
	}
	if !isSHA256Hex(manifest.CorpusHash) {
		return errors.New("corpus_hash must be a lowercase SHA-256 hex digest")
	}
	if !isSHA256Hex(manifest.SchemaHash) || manifest.SchemaHash != expectedSchemaHash {
		return errors.New("schema_hash does not match the current migration schema fingerprint")
	}
	if !isHexSHA(manifest.CodeSHA) || manifest.CodeSHA != strings.ToLower(expectedCodeSHA) {
		return errors.New("code_sha does not match the running binary revision")
	}
	if len(manifest.Profiles) == 0 {
		return errors.New("at least one profile is required")
	}
	if len(manifest.Profiles) > 3 {
		return errors.New("at most three seeded profiles are supported")
	}
	profileIDs := make(map[string]bool, len(manifest.Profiles))
	for index := range manifest.Profiles {
		profile := &manifest.Profiles[index]
		provider, model, role, known := evalProfileIdentity(*profile)
		if !known {
			return fmt.Errorf("profile %d id is not a seeded Gate 3A profile", index)
		}
		if profile.Provider != provider || profile.Model != model || profile.Role != role {
			return fmt.Errorf("profile %s identity does not match its seeded provider/model/role", profile.ID)
		}
		if !profile.Valid() {
			return fmt.Errorf("profile %s is invalid", profile.ID)
		}
		if _, err := uuid.Parse(profile.ID); err != nil {
			return fmt.Errorf("profile %s id is invalid", profile.ID)
		}
		if profileIDs[profile.ID] {
			return fmt.Errorf("duplicate profile id %s", profile.ID)
		}
		profileIDs[profile.ID] = true
		if err := profile.ParseSettings(); err != nil {
			return fmt.Errorf("profile %s settings are invalid", profile.ID)
		}
		if profile.MinCosineSimilarity == nil || math.IsNaN(*profile.MinCosineSimilarity) || math.IsInf(*profile.MinCosineSimilarity, 0) || *profile.MinCosineSimilarity < -1 || *profile.MinCosineSimilarity > 1 {
			return fmt.Errorf("profile %s settings.min_cosine_similarity is required and must be between -1 and 1", profile.ID)
		}
		if _, err := evalProfileSettingsSHA(*profile); err != nil {
			return fmt.Errorf("profile %s settings are invalid", profile.ID)
		}
	}
	if len(manifest.Chunks) == 0 {
		return errors.New("real corpus is empty")
	}
	chunkByID := make(map[string]EvalCorpusChunk, len(manifest.Chunks))
	documentMeta := make(map[string]evalDocumentMeta)
	versionMeta := make(map[string]evalVersionMeta)
	versionSequences := make(map[string]bool)
	publishedVersionByDocument := make(map[string]string)
	for index, chunk := range manifest.Chunks {
		chunkID, err := uuid.Parse(chunk.ID)
		if err != nil || chunkID == uuid.Nil {
			return fmt.Errorf("chunk %d id is invalid", index)
		}
		if _, exists := chunkByID[chunk.ID]; exists {
			return fmt.Errorf("duplicate chunk id %s", chunk.ID)
		}
		documentID, err := uuid.Parse(chunk.DocumentID)
		if err != nil || documentID == uuid.Nil {
			return fmt.Errorf("chunk %s document_id is invalid", chunk.ID)
		}
		versionID, err := uuid.Parse(chunk.VersionID)
		if err != nil || versionID == uuid.Nil {
			return fmt.Errorf("chunk %s version_id is invalid", chunk.ID)
		}
		if chunk.UnitID != "" {
			unitID, err := uuid.Parse(chunk.UnitID)
			if err != nil || unitID == uuid.Nil {
				return fmt.Errorf("chunk %s unit_id is invalid", chunk.ID)
			}
		}
		if chunk.VersionNumber < 1 {
			return fmt.Errorf("chunk %s version_number must be positive", chunk.ID)
		}
		if chunk.Sequence < 0 {
			return fmt.Errorf("chunk %s sequence must be non-negative", chunk.ID)
		}
		sequenceKey := fmt.Sprintf("%s#%d", chunk.VersionID, chunk.Sequence)
		if versionSequences[sequenceKey] {
			return fmt.Errorf("chunk %s duplicates sequence %d within its version", chunk.ID, chunk.Sequence)
		}
		versionSequences[sequenceKey] = true
		if !evalDocumentStatuses[chunk.DocumentStatus] {
			return fmt.Errorf("chunk %s has invalid document_status %q", chunk.ID, chunk.DocumentStatus)
		}
		if !evalVersionStatuses[chunk.VersionStatus] {
			return fmt.Errorf("chunk %s has invalid version_status %q", chunk.ID, chunk.VersionStatus)
		}
		if !isSHA256Hex(chunk.ContentSHA256) || chunk.ContentSHA256 != sha256Hex([]byte(chunk.Content)) {
			return fmt.Errorf("chunk %s content_sha256 does not match content", chunk.ID)
		}
		published, publishedRaw, err := parseEvalPublishedAt(chunk.PublishedAt)
		if err != nil {
			return fmt.Errorf("chunk %s %s", chunk.ID, err.Error())
		}
		if chunk.VersionStatus == "published" && published == nil {
			return fmt.Errorf("chunk %s published version requires published_at", chunk.ID)
		}
		if chunk.ValidFrom != nil {
			if _, err := time.Parse("2006-01-02", *chunk.ValidFrom); err != nil {
				return fmt.Errorf("chunk %s valid_from must use YYYY-MM-DD", chunk.ID)
			}
		}
		if chunk.ValidUntil != nil {
			if _, err := time.Parse("2006-01-02", *chunk.ValidUntil); err != nil {
				return fmt.Errorf("chunk %s valid_until must use YYYY-MM-DD", chunk.ID)
			}
		}
		if chunk.ValidFrom != nil && chunk.ValidUntil != nil {
			from, _ := time.Parse("2006-01-02", *chunk.ValidFrom)
			until, _ := time.Parse("2006-01-02", *chunk.ValidUntil)
			if until.Before(from) {
				return fmt.Errorf("chunk %s valid_until precedes valid_from", chunk.ID)
			}
		}
		docMeta := evalDocumentMeta{Title: chunk.Title, UnitID: chunk.UnitID, DocumentStatus: chunk.DocumentStatus, Archived: chunk.Archived}
		if existing, ok := documentMeta[chunk.DocumentID]; ok {
			if existing != docMeta {
				return fmt.Errorf("chunk %s document metadata conflicts with another chunk of the same document", chunk.ID)
			}
		} else {
			documentMeta[chunk.DocumentID] = docMeta
		}
		verMeta := evalVersionMeta{DocumentID: chunk.DocumentID, VersionNumber: chunk.VersionNumber, VersionStatus: chunk.VersionStatus, PublishedAt: published, PublishedRaw: publishedRaw, ValidFrom: chunk.ValidFrom, ValidUntil: chunk.ValidUntil}
		if existing, ok := versionMeta[chunk.VersionID]; ok {
			if existing.DocumentID != verMeta.DocumentID || existing.VersionNumber != verMeta.VersionNumber || existing.VersionStatus != verMeta.VersionStatus || !equalOptionalTime(existing.PublishedAt, verMeta.PublishedAt) || !equalOptionalString(existing.ValidFrom, verMeta.ValidFrom) || !equalOptionalString(existing.ValidUntil, verMeta.ValidUntil) {
				return fmt.Errorf("chunk %s version metadata conflicts with another chunk of the same version", chunk.ID)
			}
		} else {
			versionMeta[chunk.VersionID] = verMeta
		}
		if chunk.VersionStatus == "published" {
			if existingVersionID, ok := publishedVersionByDocument[chunk.DocumentID]; ok && existingVersionID != chunk.VersionID {
				return fmt.Errorf("document %s has multiple published versions %s and %s", chunk.DocumentID, existingVersionID, chunk.VersionID)
			}
			publishedVersionByDocument[chunk.DocumentID] = chunk.VersionID
		}
		chunkByID[chunk.ID] = chunk
	}
	// Check unique (document_id, version_number) across distinct version IDs.
	docVersionNumbers := make(map[string]string)
	for versionID, meta := range versionMeta {
		key := fmt.Sprintf("%s#%d", meta.DocumentID, meta.VersionNumber)
		if existing, ok := docVersionNumbers[key]; ok && existing != versionID {
			return fmt.Errorf("document %s has duplicate version_number %d", meta.DocumentID, meta.VersionNumber)
		}
		docVersionNumbers[key] = versionID
	}
	if len(manifest.Questions) == 0 {
		return errors.New("manifest has no questions")
	}
	questionIDs := make(map[string]bool, len(manifest.Questions))
	splitCounts := map[string]int{"dev": 0, "test": 0}
	outcomeCounts := map[string]int{"ANSWER": 0, "NO_ANSWER": 0}
	for index, question := range manifest.Questions {
		if strings.TrimSpace(question.ID) == "" || questionIDs[question.ID] {
			return fmt.Errorf("question %d has missing or duplicate id", index)
		}
		questionIDs[question.ID] = true
		if question.Split != "dev" && question.Split != "test" {
			return fmt.Errorf("question %s split must be dev or test", question.ID)
		}
		splitCounts[question.Split]++
		if strings.TrimSpace(question.Question) == "" {
			return fmt.Errorf("question %s has empty text", question.ID)
		}
		if !evalBuckets[question.Bucket] {
			return fmt.Errorf("question %s has invalid bucket %q", question.ID, question.Bucket)
		}
		if question.UnitScope != "all_units" {
			parsed, err := uuid.Parse(question.UnitScope)
			if err != nil || parsed == uuid.Nil {
				return fmt.Errorf("question %s has invalid unit_scope", question.ID)
			}
		}
		switch question.ExpectedOutcome {
		case "ANSWER":
			outcomeCounts["ANSWER"]++
			if question.Bucket == "no-answer" {
				return fmt.Errorf("question %s ANSWER cannot use bucket no-answer", question.ID)
			}
			if len(question.ExpectedChunkIDs) == 0 || len(question.ExpectedAnswerPoints) == 0 {
				return fmt.Errorf("question %s ANSWER requires expected_chunk_ids and expected_answer_points", question.ID)
			}
			if question.Bucket == "multi-evidence" && len(question.ExpectedChunkIDs) < 2 {
				return fmt.Errorf("question %s multi-evidence ANSWER requires at least two expected chunk IDs", question.ID)
			}
			seenGold := make(map[string]bool, len(question.ExpectedChunkIDs))
			for _, chunkID := range question.ExpectedChunkIDs {
				if seenGold[chunkID] {
					return fmt.Errorf("question %s duplicates gold chunk %s", question.ID, chunkID)
				}
				seenGold[chunkID] = true
				chunk, ok := chunkByID[chunkID]
				if !ok {
					return fmt.Errorf("question %s references unknown chunk %s", question.ID, chunkID)
				}
				if !evalCorpusChunkEligible(chunk, question.UnitScope, asOf) {
					return fmt.Errorf("question %s gold chunk %s is not eligible under frozen scope/date", question.ID, chunkID)
				}
			}
			seenPoints := make(map[string]bool, len(question.ExpectedAnswerPoints))
			for _, point := range question.ExpectedAnswerPoints {
				if strings.TrimSpace(point) == "" {
					return fmt.Errorf("question %s has an empty expected answer point", question.ID)
				}
				if seenPoints[point] {
					return fmt.Errorf("question %s duplicates expected answer point", question.ID)
				}
				seenPoints[point] = true
			}
		case "NO_ANSWER":
			outcomeCounts["NO_ANSWER"]++
			if question.Bucket != "no-answer" {
				return fmt.Errorf("question %s NO_ANSWER must use bucket no-answer", question.ID)
			}
			if len(question.ExpectedChunkIDs) != 0 || len(question.ExpectedAnswerPoints) != 0 {
				return fmt.Errorf("question %s NO_ANSWER must not carry gold evidence", question.ID)
			}
		default:
			return fmt.Errorf("question %s has invalid expected_outcome", question.ID)
		}
	}
	if splitCounts["dev"] == 0 || splitCounts["test"] == 0 {
		return errors.New("manifest must contain both dev and test split questions")
	}
	if outcomeCounts["ANSWER"] == 0 || outcomeCounts["NO_ANSWER"] == 0 {
		return errors.New("manifest must contain both ANSWER and NO_ANSWER questions")
	}
	if manifest.CorpusHash != EvalCorpusCorpusHash(manifest.Chunks, manifest.AsOf) {
		return errors.New("corpus_hash does not match frozen corpus metadata and as_of")
	}
	return nil
}

func equalOptionalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func equalOptionalString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// ValidateEvalVectorCache verifies cache integrity and exact coverage of the
// locked manifest, returning profile-keyed normalized vectors.
func ValidateEvalVectorCache(cache *EvalVectorCache, manifest EvalCorpusManifest, manifestSHA string) error {
	if cache == nil {
		return errors.New("frozen vector cache is required")
	}
	if cache.CacheVersion != EvalVectorCacheVersion {
		return fmt.Errorf("unsupported frozen vector cache version %q", cache.CacheVersion)
	}
	if cache.ManifestSHA256 != manifestSHA {
		return errors.New("frozen vector cache manifest_sha256 does not match locked manifest")
	}
	if cache.CorpusHash != manifest.CorpusHash || cache.AsOf != manifest.AsOf {
		return errors.New("frozen vector cache corpus/as_of does not match locked manifest")
	}
	if len(cache.Profiles) != len(manifest.Profiles) {
		return errors.New("frozen vector cache profile set does not match manifest")
	}
	expectedDocs := make(map[string]EvalCorpusChunk)
	for _, chunk := range manifest.Chunks {
		if evalCorpusIndexableChunk(chunk) {
			expectedDocs[chunk.ID] = chunk
		}
	}
	expectedQuestions := make(map[string]EvalCorpusQuestion, len(manifest.Questions))
	for _, question := range manifest.Questions {
		expectedQuestions[question.ID] = question
	}
	manifestProfiles := make(map[string]embedding.Profile, len(manifest.Profiles))
	for _, profile := range manifest.Profiles {
		manifestProfiles[profile.ID] = profile
	}
	seenProfiles := make(map[string]bool, len(cache.Profiles))
	for _, cachedProfile := range cache.Profiles {
		if seenProfiles[cachedProfile.ProfileID] {
			return fmt.Errorf("duplicate cached profile %s", cachedProfile.ProfileID)
		}
		seenProfiles[cachedProfile.ProfileID] = true
		profile, ok := manifestProfiles[cachedProfile.ProfileID]
		if !ok {
			return fmt.Errorf("frozen vector cache contains unexpected profile %s", cachedProfile.ProfileID)
		}
		settingsSHA, err := evalProfileSettingsSHA(profile)
		if err != nil {
			return fmt.Errorf("profile %s settings are invalid", profile.ID)
		}
		if cachedProfile.Provider != profile.Provider || cachedProfile.Model != profile.Model || cachedProfile.Dimension != profile.Dimension || cachedProfile.Role != profile.Role || cachedProfile.AdapterVersion != profile.AdapterVersion || cachedProfile.SettingsSHA256 != settingsSHA || cachedProfile.QueryFormat != evalProfileQueryFormat(profile) {
			return fmt.Errorf("cached profile %s metadata does not match manifest", profile.ID)
		}
		seenDocs := make(map[string]bool, len(cachedProfile.Documents))
		for _, item := range cachedProfile.Documents {
			if seenDocs[item.ChunkID] {
				return fmt.Errorf("duplicate cached document vector %s for profile %s", item.ChunkID, profile.ID)
			}
			seenDocs[item.ChunkID] = true
			chunk, ok := expectedDocs[item.ChunkID]
			if !ok {
				return fmt.Errorf("frozen vector cache has unexpected document vector %s", item.ChunkID)
			}
			if item.ContentSHA256 != chunk.ContentSHA256 {
				return fmt.Errorf("cached document vector %s content hash mismatch", item.ChunkID)
			}
			if err := validateCachedVector(item.Vector); err != nil {
				return fmt.Errorf("cached document vector %s is invalid: %w", item.ChunkID, err)
			}
		}
		if len(seenDocs) != len(expectedDocs) {
			return errors.New("frozen vector cache is missing document vectors for indexable chunks")
		}
		seenQueries := make(map[string]bool, len(cachedProfile.Queries))
		for _, item := range cachedProfile.Queries {
			if seenQueries[item.QuestionID] {
				return fmt.Errorf("duplicate cached query vector %s for profile %s", item.QuestionID, profile.ID)
			}
			seenQueries[item.QuestionID] = true
			question, ok := expectedQuestions[item.QuestionID]
			if !ok {
				return fmt.Errorf("frozen vector cache has unexpected query vector %s", item.QuestionID)
			}
			if item.QuestionSHA256 != sha256Hex([]byte(question.Question)) {
				return fmt.Errorf("cached query vector %s hash mismatch", item.QuestionID)
			}
			if err := validateCachedVector(item.Vector); err != nil {
				return fmt.Errorf("cached query vector %s is invalid: %w", item.QuestionID, err)
			}
		}
		if len(seenQueries) != len(expectedQuestions) {
			return errors.New("frozen vector cache is missing query vectors for manifest questions")
		}
	}
	return nil
}

func validateCachedVector(vector []float32) error {
	if len(vector) != embedding.Dimensions {
		return fmt.Errorf("expected %d dimensions", embedding.Dimensions)
	}
	var normSquared float64
	for _, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return errors.New("non-finite value")
		}
		normSquared += float64(value) * float64(value)
	}
	norm := math.Sqrt(normSquared)
	if norm < 0.99 || norm > 1.01 {
		return errors.New("vector is not unit-normalized")
	}
	return nil
}
