package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
	"gorm.io/gorm"
)

const (
	EvalCorpusModeFTSOnly          = "fts_only"
	EvalCorpusModeVectorRaw        = "vector_raw"
	EvalCorpusModeVectorWithFloor  = "vector_with_floor"
	EvalCorpusModeHybridWithFloor  = "hybrid_with_floor"
	EvalCorpusModeHybridWeighted   = "hybrid_weighted"
	EvalCorpusModeHybridVerifier   = "hybrid_with_verifier"
	EvalCorpusExecutionFrozen      = "frozen_vectors"
	EvalCorpusExecutionLive        = "live_providers"
	EvalCorpusExecutionLiveRefresh = "live_providers_refresh"
)

// evalCorpusRuntimeHashes is replaced only by deterministic tests because
// `go test` binaries do not receive VCS build settings. Production commands
// always use the fail-closed EvalCorpusRuntimeHashes implementation.
var evalCorpusRuntimeHashes = EvalCorpusRuntimeHashes

type EvalCorpusRunOptions struct {
	Live              bool
	ManifestPath      string
	AsOf              string
	FrozenVectorsPath string
	RefreshVectors    bool
	AdminDatabaseURL  string
	Providers         embedding.ProviderFactory
	Usage             *EvalProviderUsageRecorder
	Batch             int
	VectorBudget      time.Duration
	Now               func() time.Time
	WeightedHybrid    bool
	RRFWeights        *RRFWeights
	Verifier          EvidenceVerifier
	VerifierIdentity  VerifierIdentity
	VerifierTopN      int
	VerifierTimeout   time.Duration
	VerifierSource    string
}

type EvalCorpusRunResult struct {
	Report              EvalCorpusReport
	FrozenVectors       *EvalVectorCache
	FrozenVectorsSHA256 string
}

// RunEvalCorpus executes the real-corpus retrieval comparison in a newly
// created, disposable PostgreSQL database. It never opens DATABASE_URL and
// never activates profiles outside that scratch database.
func RunEvalCorpus(ctx context.Context, options EvalCorpusRunOptions) (EvalCorpusRunResult, error) {
	if !options.Live {
		return EvalCorpusRunResult{}, errors.New("real-corpus evaluation is disabled; set KNOWLEDGE_EMBEDDING_EVAL_LIVE=true explicitly")
	}
	if strings.TrimSpace(options.ManifestPath) == "" {
		return EvalCorpusRunResult{}, errors.New("--manifest is required")
	}
	if strings.TrimSpace(options.AsOf) == "" {
		return EvalCorpusRunResult{}, errors.New("--as-of is required")
	}
	if _, err := time.Parse("2006-01-02", options.AsOf); err != nil {
		return EvalCorpusRunResult{}, errors.New("--as-of must use YYYY-MM-DD")
	}
	if options.RefreshVectors && strings.TrimSpace(options.FrozenVectorsPath) == "" {
		return EvalCorpusRunResult{}, errors.New("--refresh-vectors requires --frozen-vectors")
	}
	if options.Batch == 0 {
		options.Batch = 16
	}
	if options.Batch < 1 || options.Batch > 100 {
		return EvalCorpusRunResult{}, errors.New("evaluation embedding batch must be between 1 and 100")
	}
	if options.VectorBudget <= 0 {
		options.VectorBudget = DefaultVectorBudget
	}
	if options.RRFWeights != nil {
		if err := options.RRFWeights.Validate(); err != nil {
			return EvalCorpusRunResult{}, err
		}
	}
	if options.Now == nil {
		options.Now = func() time.Time { return time.Now().UTC() }
	}
	startedAt := options.Now().UTC()

	rawManifest, err := os.ReadFile(options.ManifestPath)
	if err != nil {
		return EvalCorpusRunResult{}, errors.New("read real-corpus manifest")
	}
	manifest, err := DecodeEvalCorpusManifest(rawManifest)
	if err != nil {
		return EvalCorpusRunResult{}, err
	}
	if manifest.FixtureOnly {
		return EvalCorpusRunResult{}, errors.New("fixture-only manifest is rejected by evaluate-corpus; use the fixture evaluator for fixture manifests")
	}
	manifestSHA := sha256Hex(rawManifest)
	schemaHash, codeSHA, err := evalCorpusRuntimeHashes()
	if err != nil {
		return EvalCorpusRunResult{}, err
	}
	if err := ValidateEvalCorpusManifest(&manifest, schemaHash, codeSHA); err != nil {
		return EvalCorpusRunResult{}, err
	}
	if options.AsOf != manifest.AsOf {
		return EvalCorpusRunResult{}, fmt.Errorf("--as-of %s does not match manifest as_of %s", options.AsOf, manifest.AsOf)
	}
	asOf, _ := time.Parse("2006-01-02", manifest.AsOf)

	var cache *EvalVectorCache
	var previousCache *EvalVectorCache
	cacheFileSHA := ""
	cacheExists := false
	if strings.TrimSpace(options.FrozenVectorsPath) != "" {
		rawCache, readErr := os.ReadFile(options.FrozenVectorsPath)
		switch {
		case readErr == nil:
			decoded, decodeErr := DecodeEvalVectorCache(rawCache)
			if decodeErr != nil {
				return EvalCorpusRunResult{}, decodeErr
			}
			if err := ValidateEvalVectorCache(&decoded, manifest, manifestSHA); err != nil {
				return EvalCorpusRunResult{}, err
			}
			cache = &decoded
			previousCache = &decoded
			cacheFileSHA = sha256Hex(rawCache)
			cacheExists = true
		case errors.Is(readErr, os.ErrNotExist):
		default:
			return EvalCorpusRunResult{}, errors.New("read frozen vector cache")
		}
	}

	needLive := !cacheExists || options.RefreshVectors
	usage := options.Usage
	if usage == nil {
		usage = NewEvalProviderUsageRecorder()
	}
	usage.Reset()
	var embedders map[string]embedding.Embedder
	if needLive {
		var preflightErr error
		embedders, preflightErr = preflightEvalEmbedders(options.Providers, manifest.Profiles)
		if preflightErr != nil {
			return EvalCorpusRunResult{}, preflightErr
		}
	}

	scratch, pgvectorVersion, err := openEvalScratchDatabase(ctx, options.AdminDatabaseURL, manifest.AsOf)
	if err != nil {
		return EvalCorpusRunResult{}, err
	}
	scratchClosed := false
	defer func() {
		if !scratchClosed {
			_ = scratch.close()
		}
	}()
	if needLive {
		generated, generateErr := generateEvalVectorCache(ctx, manifest, manifestSHA, embedders, options.Batch, usage)
		if generateErr != nil {
			return EvalCorpusRunResult{}, generateErr
		}
		cache = generated
	}
	if cache == nil {
		return EvalCorpusRunResult{}, errors.New("evaluation vectors are unavailable")
	}
	drift := EvalProviderDrift{Notes: []string{"No live provider drift comparison was run."}}
	if previousCache != nil && needLive {
		drift = compareEvalVectorCaches(previousCache, cache, cacheFileSHA)
	}
	if !needLive {
		drift.Notes = []string{"Frozen vectors were used; no provider network calls were made for retrieval vectors."}
	}
	if err := materializeEvalCorpus(ctx, scratch.client, manifest, cache, asOf); err != nil {
		return EvalCorpusRunResult{}, err
	}

	weights := normalizeRRFWeights(options.RRFWeights)
	modes, verifierUsage, err := evaluateEvalCorpusModes(ctx, scratch.client, manifest, cache, asOf, manifestSHA, options.VectorBudget, evalCorpusModeOptions{
		WeightedHybrid: options.WeightedHybrid, RRFWeights: weights,
		Verifier: options.Verifier, VerifierIdentity: options.VerifierIdentity,
		VerifierTopN: options.VerifierTopN, VerifierTimeout: options.VerifierTimeout,
		VerifierSource: options.VerifierSource,
	})
	if err != nil {
		return EvalCorpusRunResult{}, err
	}
	finishedAt := options.Now().UTC()
	if err := scratch.close(); err != nil {
		return EvalCorpusRunResult{}, err
	}
	scratchClosed = true

	profileReports := make([]EvalReportProfile, 0, len(manifest.Profiles))
	for _, profile := range manifest.Profiles {
		settingsSHA, _ := evalProfileSettingsSHA(profile)
		profileReports = append(profileReports, EvalReportProfile{
			ID: profile.ID, Provider: profile.Provider, Model: profile.Model, Role: profile.Role,
			AdapterVersion: profile.AdapterVersion, QueryFormat: evalProfileQueryFormat(profile),
			MinCosineSimilarity: *profile.MinCosineSimilarity, SettingsSHA256: settingsSHA,
		})
	}
	cacheModels := make(map[string][]string, len(cache.Profiles))
	for _, profile := range cache.Profiles {
		cacheModels[profile.ProfileID] = append([]string(nil), profile.ResponseModels...)
	}
	executionMode := EvalCorpusExecutionFrozen
	notes := []string{"Frozen vectors were used; no provider network calls were made for retrieval vectors."}
	if needLive {
		executionMode = EvalCorpusExecutionLive
		notes = []string{"Vectors were generated with live provider adapters and frozen only for the current run."}
		if previousCache != nil {
			executionMode = EvalCorpusExecutionLiveRefresh
			notes = []string{"Vectors were refreshed from live provider adapters; drift is reported separately from metric values."}
		}
	}
	report := EvalCorpusReport{
		ReportVersion: EvalCorpusReportVersion, ManifestVersion: manifest.ManifestVersion,
		FixtureOnly: false, LabelProvenance: manifest.LabelProvenance, LabelsLockedAt: manifest.LabelsLockedAt,
		AsOf: manifest.AsOf, ExecutionMode: executionMode,
		StartedAt: startedAt.Format(time.RFC3339Nano), FinishedAt: finishedAt.Format(time.RFC3339Nano),
		GeneratedAt: finishedAt.Format(time.RFC3339Nano), ManifestSHA256: manifestSHA,
		CorpusHash: manifest.CorpusHash, SchemaHash: manifest.SchemaHash, CodeSHA: manifest.CodeSHA,
		PgvectorVersion: pgvectorVersion,
		Constants: EvalCorpusConstants{
			RRFK: EmbeddingRRFK, RRFFTSWeight: weights.FTS, RRFVectorWeight: weights.Vector,
			CandidatePool: EmbeddingCandidatePool, MaxResults: evalMaxRetrievalResults,
			ExpectedDimensions: embedding.Dimensions, HNSWEFSearch: hnswEFSearch,
			VectorBudgetMS: int64(math.Ceil(float64(options.VectorBudget) / float64(time.Millisecond))), BootstrapIterations: evalBootstrapIterations,
		},
		Profiles: profileReports, Modes: modes,
		ProviderUsage: usage.snapshot(manifest.Profiles, cacheModels),
		VerifierUsage: verifierUsage,
		ProviderDrift: drift, Notes: notes,
	}
	result := EvalCorpusRunResult{Report: report}
	if strings.TrimSpace(options.FrozenVectorsPath) != "" {
		cacheHash := cacheFileSHA
		if needLive || cacheHash == "" {
			cacheHash = EvalVectorCacheSHA256(cache)
		}
		result.FrozenVectorsSHA256 = cacheHash
		result.Report.FrozenVectorsSHA256 = cacheHash
		if needLive {
			result.FrozenVectors = cache
		}
	}
	canonical, err := json.Marshal(result.Report)
	if err != nil {
		return EvalCorpusRunResult{}, err
	}
	result.Report.ReportSHA256 = sha256Hex(canonical)
	return result, nil
}

func preflightEvalEmbedders(providers embedding.ProviderFactory, profiles []embedding.Profile) (map[string]embedding.Embedder, error) {
	if providers == nil {
		return nil, errors.New("live evaluation requires provider configuration")
	}
	embedders := make(map[string]embedding.Embedder, len(profiles))
	for _, profile := range profiles {
		embedder, err := providers.ForProfile(profile)
		if err != nil {
			return nil, fmt.Errorf("live provider preflight failed for profile %s: %s", profile.ID, embedding.ErrorCode(err))
		}
		actual := embedder.Profile()
		if actual.ID != profile.ID || actual.Provider != profile.Provider || actual.Model != profile.Model ||
			actual.Dimension != profile.Dimension || actual.Role != profile.Role || actual.AdapterVersion != profile.AdapterVersion {
			return nil, fmt.Errorf("live provider preflight failed for profile %s: adapter identity mismatch", profile.ID)
		}
		embedders[profile.ID] = embedder
	}
	return embedders, nil
}

func generateEvalVectorCache(ctx context.Context, manifest EvalCorpusManifest, manifestSHA string, embedders map[string]embedding.Embedder, batchSize int, usage *EvalProviderUsageRecorder) (*EvalVectorCache, error) {
	documents := make([]EvalCorpusChunk, 0, len(manifest.Chunks))
	for _, chunk := range manifest.Chunks {
		if evalCorpusIndexableChunk(chunk) {
			documents = append(documents, chunk)
		}
	}
	sort.Slice(documents, func(i, j int) bool { return documents[i].ID < documents[j].ID })
	profiles := append([]embedding.Profile(nil), manifest.Profiles...)
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].ID < profiles[j].ID })
	cache := &EvalVectorCache{
		CacheVersion: EvalVectorCacheVersion, ManifestSHA256: manifestSHA,
		CorpusHash: manifest.CorpusHash, AsOf: manifest.AsOf,
		Profiles: make([]EvalVectorCacheProfile, 0, len(profiles)),
	}
	for _, profile := range profiles {
		embedder := embedders[profile.ID]
		if embedder == nil {
			return nil, fmt.Errorf("live provider preflight is missing profile %s", profile.ID)
		}
		cachedProfile := EvalVectorCacheProfile{
			ProfileID: profile.ID, Provider: profile.Provider, Model: profile.Model,
			Dimension: profile.Dimension, Role: profile.Role, AdapterVersion: profile.AdapterVersion,
			QueryFormat: evalProfileQueryFormat(profile),
			Documents:   make([]EvalVectorCacheItem, 0, len(documents)),
			Queries:     make([]EvalVectorCacheQuery, 0, len(manifest.Questions)),
		}
		settingsSHA, err := evalProfileSettingsSHA(profile)
		if err != nil {
			return nil, err
		}
		cachedProfile.SettingsSHA256 = settingsSHA
		var estimatedTokens int64
		batches := 0
		for start := 0; start < len(documents); start += batchSize {
			end := start + batchSize
			if end > len(documents) {
				end = len(documents)
			}
			texts := make([]string, 0, end-start)
			for _, chunk := range documents[start:end] {
				texts = append(texts, chunk.Content)
				estimatedTokens += estimateEvalTokens(chunk.Content)
			}
			vectors, err := embedder.EmbedDocuments(ctx, texts)
			if err != nil {
				return nil, fmt.Errorf("live provider request failed for profile %s: %s", profile.ID, embedding.ErrorCode(err))
			}
			if len(vectors) != len(texts) {
				return nil, fmt.Errorf("live provider returned an invalid document vector count for profile %s", profile.ID)
			}
			for index, vector := range vectors {
				normalized, err := embedding.ValidateVector(vector)
				if err != nil {
					return nil, fmt.Errorf("live provider returned an invalid document vector for profile %s", profile.ID)
				}
				chunk := documents[start+index]
				cachedProfile.Documents = append(cachedProfile.Documents, EvalVectorCacheItem{
					ChunkID: chunk.ID, ContentSHA256: chunk.ContentSHA256, Vector: normalized,
				})
			}
			batches++
		}
		for _, question := range manifest.Questions {
			vector, err := embedder.EmbedQuery(ctx, question.Question)
			if err != nil {
				return nil, fmt.Errorf("live provider request failed for profile %s: %s", profile.ID, embedding.ErrorCode(err))
			}
			normalized, err := embedding.ValidateVector(vector)
			if err != nil {
				return nil, fmt.Errorf("live provider returned an invalid query vector for profile %s", profile.ID)
			}
			cachedProfile.Queries = append(cachedProfile.Queries, EvalVectorCacheQuery{
				QuestionID: question.ID, QuestionSHA256: sha256Hex([]byte(question.Question)), Vector: normalized,
			})
			estimatedTokens += estimateEvalTokens(question.Question)
		}
		sort.Slice(cachedProfile.Documents, func(i, j int) bool { return cachedProfile.Documents[i].ChunkID < cachedProfile.Documents[j].ChunkID })
		sort.Slice(cachedProfile.Queries, func(i, j int) bool { return cachedProfile.Queries[i].QuestionID < cachedProfile.Queries[j].QuestionID })
		cachedProfile.ResponseModels = usage.modelsFor(profile.ID)
		usage.RecordInputs(profile.ID, len(documents), batches, len(manifest.Questions), estimatedTokens)
		cache.Profiles = append(cache.Profiles, cachedProfile)
	}
	return cache, nil
}

func estimateEvalTokens(text string) int64 {
	runes := len([]rune(text))
	if runes == 0 {
		return 0
	}
	return int64((runes + 3) / 4)
}

func EvalVectorCacheSHA256(cache *EvalVectorCache) string {
	if cache == nil {
		return ""
	}
	encoded, _ := json.Marshal(cache)
	return sha256Hex(encoded)
}

func compareEvalVectorCaches(previous, current *EvalVectorCache, previousSHA string) EvalProviderDrift {
	drift := EvalProviderDrift{
		Compared: true, ComparedToCacheSHA256: previousSHA,
		Notes: []string{"Live provider drift is recorded separately from retrieval metric values."},
	}
	if previous == nil || current == nil {
		return drift
	}
	previousProfiles := make(map[string]EvalVectorCacheProfile, len(previous.Profiles))
	for _, profile := range previous.Profiles {
		previousProfiles[profile.ProfileID] = profile
	}
	for _, profile := range current.Profiles {
		old, ok := previousProfiles[profile.ProfileID]
		if !ok {
			drift.ModelDrift = true
			continue
		}
		if !equalSortedStrings(old.ResponseModels, profile.ResponseModels) {
			drift.ModelDrift = true
		}
		oldDocuments := make(map[string][]float32, len(old.Documents))
		for _, item := range old.Documents {
			oldDocuments[item.ChunkID] = item.Vector
		}
		for _, item := range profile.Documents {
			drift.DocumentVectorsCompared++
			delta, changed := maxEvalVectorDelta(oldDocuments[item.ChunkID], item.Vector)
			drift.MaxAbsDelta = math.Max(drift.MaxAbsDelta, delta)
			if changed {
				drift.DocumentVectorsChanged++
			}
		}
		oldQueries := make(map[string][]float32, len(old.Queries))
		for _, item := range old.Queries {
			oldQueries[item.QuestionID] = item.Vector
		}
		for _, item := range profile.Queries {
			drift.QueryVectorsCompared++
			delta, changed := maxEvalVectorDelta(oldQueries[item.QuestionID], item.Vector)
			drift.MaxAbsDelta = math.Max(drift.MaxAbsDelta, delta)
			if changed {
				drift.QueryVectorsChanged++
			}
		}
	}
	drift.Notes = append(drift.Notes, fmt.Sprintf("Compared %d document vectors (%d changed) and %d query vectors (%d changed).",
		drift.DocumentVectorsCompared, drift.DocumentVectorsChanged, drift.QueryVectorsCompared, drift.QueryVectorsChanged))
	return drift
}

func maxEvalVectorDelta(left, right []float32) (float64, bool) {
	if len(left) != len(right) {
		return 0, true
	}
	maxDelta := 0.0
	for index := range left {
		delta := math.Abs(float64(left[index]) - float64(right[index]))
		if delta > maxDelta {
			maxDelta = delta
		}
	}
	return maxDelta, maxDelta > 1e-6
}

func equalSortedStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	a := append([]string(nil), left...)
	b := append([]string(nil), right...)
	sort.Strings(a)
	sort.Strings(b)
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

type evalScratchDatabase struct {
	client *database.Client
	admin  *database.Client
	name   string
}

func openEvalScratchDatabase(ctx context.Context, adminDatabaseURL, asOf string) (*evalScratchDatabase, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(adminDatabaseURL))
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" {
		return nil, "", errors.New("KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL must be an absolute PostgreSQL URL")
	}
	if parsed.Path == "" || parsed.Path == "/" {
		parsed.Path = "/postgres"
	}
	admin, err := database.Open(ctx, parsed.String())
	if err != nil {
		return nil, "", errors.New("open evaluation admin database")
	}
	name := "alulum_gate3a_eval_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if _, err := admin.SQL.ExecContext(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		_ = admin.Close()
		return nil, "", errors.New("create scratch evaluation database")
	}
	cleanupAdmin := func() {
		_, _ = admin.SQL.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+name+`"`)
		_ = admin.Close()
	}
	scratchURL := *parsed
	scratchURL.Path = "/" + name
	query := scratchURL.Query()
	query.Set("options", "-c alulum.knowledge_as_of="+asOf)
	scratchURL.RawQuery = query.Encode()
	client, err := database.Open(ctx, scratchURL.String())
	if err != nil {
		cleanupAdmin()
		return nil, "", errors.New("open scratch evaluation database")
	}
	client.SQL.SetMaxOpenConns(8)
	client.SQL.SetMaxIdleConns(4)
	scratch := &evalScratchDatabase{client: client, admin: admin, name: name}
	if err := applyEvalScratchMigrations(ctx, client); err != nil {
		_ = scratch.close()
		return nil, "", err
	}
	var pgvectorVersion string
	if err := client.SQL.QueryRowContext(ctx, `SELECT extversion FROM pg_extension WHERE extname = 'vector'`).Scan(&pgvectorVersion); err != nil || strings.TrimSpace(pgvectorVersion) == "" {
		_ = scratch.close()
		return nil, "", errors.New("verify pgvector in scratch evaluation database")
	}
	return scratch, pgvectorVersion, nil
}

func (s *evalScratchDatabase) close() error {
	if s == nil {
		return nil
	}
	if s.client != nil {
		if err := s.client.Close(); err != nil {
			s.client = nil
			return errors.New("close scratch evaluation database")
		}
		s.client = nil
	}
	if s.admin == nil {
		return nil
	}
	_, dropErr := s.admin.SQL.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+s.name+`"`)
	if dropErr != nil {
		return fmt.Errorf("drop scratch evaluation database: %w", dropErr)
	}
	adminErr := s.admin.Close()
	s.admin = nil
	if adminErr != nil {
		return errors.New("close evaluation admin database")
	}
	return nil
}

func applyEvalScratchMigrations(ctx context.Context, client *database.Client) error {
	for version := int64(1); version <= 15; version++ {
		matches, err := fs.Glob(migrations.Files, fmt.Sprintf("%06d_*.up.sql", version))
		if err != nil || len(matches) != 1 {
			return fmt.Errorf("resolve scratch migration %06d", version)
		}
		body, err := fs.ReadFile(migrations.Files, matches[0])
		if err != nil {
			return fmt.Errorf("read scratch migration %06d", version)
		}
		if _, err := client.SQL.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("apply scratch migration %06d: %w", version, err)
		}
	}
	if _, err := client.SQL.ExecContext(ctx, `
		CREATE TABLE schema_migrations (version bigint PRIMARY KEY, dirty boolean NOT NULL);
		INSERT INTO schema_migrations (version, dirty) VALUES (15, false)`); err != nil {
		return errors.New("record scratch migration version")
	}
	return nil
}

func materializeEvalCorpus(ctx context.Context, client *database.Client, manifest EvalCorpusManifest, cache *EvalVectorCache, asOf time.Time) error {
	userID := uuid.New()
	documents := make(map[string]EvalCorpusChunk)
	versions := make(map[string]EvalCorpusChunk)
	units := make(map[string]bool)
	for _, chunk := range manifest.Chunks {
		if _, exists := documents[chunk.DocumentID]; !exists {
			documents[chunk.DocumentID] = chunk
		}
		if _, exists := versions[chunk.VersionID]; !exists {
			versions[chunk.VersionID] = chunk
		}
		if chunk.UnitID != "" {
			units[chunk.UnitID] = true
		}
	}
	unitIDs := sortedStringKeys(units)
	documentIDs := sortedEvalChunkKeys(documents)
	versionIDs := sortedEvalChunkKeys(versions)
	chunks := append([]EvalCorpusChunk(nil), manifest.Chunks...)
	sort.Slice(chunks, func(i, j int) bool { return chunks[i].ID < chunks[j].ID })
	profiles := append([]embedding.Profile(nil), manifest.Profiles...)
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].ID < profiles[j].ID })

	vectors := make(map[string]map[string][]float32, len(cache.Profiles))
	for _, profile := range cache.Profiles {
		byChunk := make(map[string][]float32, len(profile.Documents))
		for _, item := range profile.Documents {
			byChunk[item.ChunkID] = item.Vector
		}
		vectors[profile.ProfileID] = byChunk
	}

	return client.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO users (id, email, display_name) VALUES (?, ?, 'Gate 3A Evaluation')`,
			userID, userID.String()+"@eval.invalid").Error; err != nil {
			return fmt.Errorf("insert scratch evaluation user: %w", err)
		}
		for _, unitID := range unitIDs {
			if err := tx.Exec(`INSERT INTO education_units (id, code, name, slug) VALUES (?, ?, 'Gate 3A Evaluation Unit', ?)`,
				unitID, "eval-"+unitID, "eval-"+unitID).Error; err != nil {
				return fmt.Errorf("insert scratch evaluation unit: %w", err)
			}
		}
		for _, documentID := range documentIDs {
			chunk := documents[documentID]
			var unitArg any
			if chunk.UnitID != "" {
				unitArg = chunk.UnitID
			}
			var archivedArg any
			if chunk.Archived {
				archivedArg = asOf
			}
			if err := tx.Exec(`
				INSERT INTO knowledge_documents
					(id, title, education_unit_id, category, status, created_by, archived_at)
				VALUES (?, ?, ?, 'evaluation', ?, ?, ?)`,
				documentID, chunk.Title, unitArg, chunk.DocumentStatus, userID, archivedArg).Error; err != nil {
				return fmt.Errorf("insert scratch evaluation document: %w", err)
			}
		}
		for _, versionID := range versionIDs {
			chunk := versions[versionID]
			published, _, err := parseEvalPublishedAt(chunk.PublishedAt)
			if err != nil {
				return err
			}
			var publishedArg, approvedArg any
			if published != nil {
				publishedArg = *published
				approvedArg = *published
			}
			createdAt := asOf
			if published != nil {
				createdAt = *published
			}
			if err := tx.Exec(`
				INSERT INTO knowledge_document_versions
					(id, document_id, version_number, status, source_object_key, original_filename,
					 mime_type, created_by, published_at, approved_at, valid_from, valid_until, created_at)
				VALUES (?, ?, ?, ?, ?, 'evaluation.txt', 'text/plain', ?, ?, ?, ?::date, ?::date, ?)`,
				versionID, chunk.DocumentID, chunk.VersionNumber, chunk.VersionStatus,
				"knowledge/evaluation/"+versionID+"/source.txt", userID,
				publishedArg, approvedArg, evalDateArg(chunk.ValidFrom), evalDateArg(chunk.ValidUntil), createdAt).Error; err != nil {
				return fmt.Errorf("insert scratch evaluation version: %w", err)
			}
		}
		for _, chunk := range chunks {
			if err := tx.Exec(`INSERT INTO knowledge_chunks (id, version_id, sequence, content, embedding) VALUES (?, ?, ?, ?, NULL)`,
				chunk.ID, chunk.VersionID, chunk.Sequence, chunk.Content).Error; err != nil {
				return fmt.Errorf("insert scratch evaluation chunk: %w", err)
			}
		}
		if err := tx.Exec(`UPDATE embedding_configs SET status = 'candidate' WHERE status = 'active'`).Error; err != nil {
			return fmt.Errorf("reset scratch embedding profiles: %w", err)
		}
		for _, profile := range profiles {
			result := tx.Exec(`UPDATE embedding_configs SET status = 'active', settings = ?::jsonb WHERE id = ?`,
				string(profile.Settings), profile.ID)
			if result.Error != nil || result.RowsAffected != 1 {
				return fmt.Errorf("activate scratch embedding profile %s", profile.ID)
			}
		}
		for _, profile := range profiles {
			byChunk := vectors[profile.ID]
			for _, chunk := range chunks {
				if !evalCorpusIndexableChunk(chunk) {
					continue
				}
				vector := byChunk[chunk.ID]
				if len(vector) == 0 {
					return fmt.Errorf("scratch embedding vector missing for chunk %s profile %s", chunk.ID, profile.ID)
				}
				literal, err := embedding.VectorLiteral(vector)
				if err != nil {
					return fmt.Errorf("encode scratch embedding vector for chunk %s profile %s", chunk.ID, profile.ID)
				}
				if err := tx.Exec(`
					INSERT INTO knowledge_chunk_embeddings (chunk_id, embedding_config_id, embedding, content_sha256)
					VALUES (?, ?, ?::vector, ?)`,
					chunk.ID, profile.ID, literal, chunk.ContentSHA256).Error; err != nil {
					return fmt.Errorf("insert scratch embedding vector for chunk %s profile %s: %w", chunk.ID, profile.ID, err)
				}
			}
		}
		return nil
	})
}

func evalDateArg(raw *string) any {
	if raw == nil {
		return nil
	}
	parsed, _ := time.Parse("2006-01-02", *raw)
	return parsed
}

func sortedStringKeys(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func sortedEvalChunkKeys(values map[string]EvalCorpusChunk) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
