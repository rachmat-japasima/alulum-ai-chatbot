package knowledge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"gorm.io/gorm"
)

const (
	embPrimaryID    = "11111111-1111-4111-8111-111111111111"
	embFallbackID   = "22222222-2222-4222-8222-222222222222"
	embEvaluationID = "33333333-3333-4333-8333-333333333333"
)

type embPgFixture struct {
	ctx    context.Context
	schema string
	admin  *database.Client
	client *database.Client
	userID uuid.UUID
	unitID uuid.UUID
	repo   *PostgresIntakeRepository
	store  *PostgresStore
}

type embChunkSpec struct {
	title         string
	content       string
	docStatus     string
	versionStatus string
	unitID        *uuid.UUID // nil means unitless only when unitless is true
	unitless      bool
	archived      bool
	publishedAt   *time.Time
	validFrom     *time.Time
	validUntil    *time.Time
}

func defaultEmbChunkSpec(title, content string) embChunkSpec {
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	return embChunkSpec{
		title: title, content: content, docStatus: "published", versionStatus: "published",
		publishedAt: &now,
	}
}

func newEmbPgFixture(t *testing.T) *embPgFixture {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("emb_gate3a_%d", time.Now().UnixNano())
	if _, err := admin.SQL.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	client.SQL.SetMaxOpenConns(1)
	client.SQL.SetMaxIdleConns(1)
	if _, err := client.SQL.ExecContext(ctx, "SET search_path TO "+schema+", public"); err != nil {
		t.Fatal(err)
	}
	for version := int64(1); version <= 15; version++ {
		applyKnowledgeMigration(t, client.SQL, version, "up")
	}
	t.Cleanup(func() {
		_ = client.Close()
		_, _ = admin.SQL.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close()
	})
	userID, unitID := uuid.New(), uuid.New()
	if err := client.DB.Exec(`INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Embedding Tester')`, userID, userID.String()+"@test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Embedding Unit', ?)`, unitID, "E-"+unitID.String()[:8], "embedding-unit-"+unitID.String()).Error; err != nil {
		t.Fatal(err)
	}
	return &embPgFixture{
		ctx: ctx, schema: schema, admin: admin, client: client,
		userID: userID, unitID: unitID,
		repo:  NewPostgresIntakeRepository(client.DB),
		store: NewPostgresStore(client.DB),
	}
}

func (f *embPgFixture) activateProfiles(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := f.client.DB.Exec(`UPDATE embedding_configs SET status = 'active' WHERE id = ?`, id).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func (f *embPgFixture) insertChunk(t *testing.T, spec embChunkSpec, sequence int) (uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	docID, versionID, chunkID := uuid.New(), uuid.New(), uuid.New()
	var unitArg any = f.unitID
	if spec.unitless {
		unitArg = nil
	} else if spec.unitID != nil {
		unitArg = *spec.unitID
	}
	var archivedArg any
	if spec.archived {
		archivedArg = time.Now().UTC()
	}
	if err := f.client.DB.Exec(`
		INSERT INTO knowledge_documents (id, title, education_unit_id, category, status, created_by, archived_at)
		VALUES (?, ?, ?, 'general', ?, ?, ?)`,
		docID, spec.title, unitArg, spec.docStatus, f.userID, archivedArg).Error; err != nil {
		t.Fatal(err)
	}
	var publishedArg any
	if spec.publishedAt != nil {
		publishedArg = *spec.publishedAt
	}
	var validFromArg, validUntilArg any
	if spec.validFrom != nil {
		validFromArg = *spec.validFrom
	}
	if spec.validUntil != nil {
		validUntilArg = *spec.validUntil
	}
	key := fmt.Sprintf("knowledge/%s/%s/v1/%s.txt", f.unitID, docID, versionID)
	if err := f.client.DB.Exec(`
		INSERT INTO knowledge_document_versions
			(id, document_id, version_number, status, source_object_key, original_filename, mime_type, created_by,
			 published_at, approved_at, valid_from, valid_until)
		VALUES (?, ?, 1, ?, ?, 'source.txt', 'text/plain', ?, ?, ?, ?::date, ?::date)`,
		versionID, docID, spec.versionStatus, key, f.userID,
		publishedArg, publishedArg, validFromArg, validUntilArg).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.client.DB.Exec(`INSERT INTO knowledge_chunks (id, version_id, sequence, content, embedding) VALUES (?, ?, ?, ?, NULL)`,
		chunkID, versionID, sequence, spec.content).Error; err != nil {
		t.Fatal(err)
	}
	return docID, versionID, chunkID
}

func (f *embPgFixture) enqueueJob(t *testing.T, chunkID, profileID uuid.UUID, maxAttempts int) uuid.UUID {
	t.Helper()
	var content string
	if err := f.client.DB.Raw(`SELECT content FROM knowledge_chunks WHERE id = ?`, chunkID).Scan(&content).Error; err != nil {
		t.Fatal(err)
	}
	var id string
	if err := f.client.DB.Raw(`
		INSERT INTO knowledge_embedding_jobs (chunk_id, embedding_config_id, content_sha256, max_attempts)
		VALUES (?, ?, ?, ?) RETURNING id`,
		chunkID, profileID, sha256Hex([]byte(content)), maxAttempts).Scan(&id).Error; err != nil {
		t.Fatal(err)
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func (f *embPgFixture) jobRow(t *testing.T, jobID uuid.UUID) (state string, attempts int, owner *string, code *string, lease *time.Time, finished *time.Time, fencing int64) {
	t.Helper()
	var row struct {
		State         string
		Attempts      int
		LeaseOwner    *string
		LastErrorCode *string
		LeaseExpires  *time.Time
		FinishedAt    *time.Time
		Fencing       int64
	}
	if err := f.client.DB.Raw(`
		SELECT state, attempts, lease_owner, last_error_code, lease_expires_at, finished_at, fencing_generation AS fencing
		FROM knowledge_embedding_jobs WHERE id = ?`, jobID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.State, row.Attempts, row.LeaseOwner, row.LastErrorCode, row.LeaseExpires, row.FinishedAt, row.Fencing
}

func testEvalVector(t *testing.T, text string) []float32 {
	t.Helper()
	profile := embedding.Profile{ID: embPrimaryID, Provider: "voyage", Model: embedding.VoyageLiteModel, Dimension: 1024, Role: embedding.RolePrimary, AdapterVersion: embedding.AdapterVersion}
	vector, err := embedding.NewDeterministicEmbedder(profile).EmbedQuery(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	return vector
}

func TestKnowledgeEmbeddingMigrationPostgresPreflightAndRollback(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	admin.SQL.SetMaxOpenConns(1)
	admin.SQL.SetMaxIdleConns(1)
	schema := fmt.Sprintf("emb_mig_%d", time.Now().UnixNano())
	if _, err := admin.SQL.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, "SET search_path TO "+schema+", public"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.SQL.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close()
	})
	for version := int64(1); version <= 14; version++ {
		applyKnowledgeMigration(t, admin.SQL, version, "up")
	}

	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO embedding_configs (id, provider, model, dimension, status) VALUES ($1, 'legacy', 'legacy-model', 512, 'candidate')`, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if err := applyKnowledgeMigrationResult(admin.SQL, 15, "up"); err == nil || !strings.Contains(err.Error(), "dimension 1024") {
		t.Fatalf("migration accepted non-1024 existing config: %v", err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `DELETE FROM embedding_configs WHERE provider = 'legacy'`); err != nil {
		t.Fatal(err)
	}

	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO embedding_configs (id, provider, model, dimension, status) VALUES ($1, 'voyage', 'voyage-4-lite', 1024, 'candidate')`, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if err := applyKnowledgeMigrationResult(admin.SQL, 15, "up"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("migration accepted conflicting profile identity: %v", err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `DELETE FROM embedding_configs WHERE id <> '11111111-1111-4111-8111-111111111111' AND provider = 'voyage'`); err != nil {
		t.Fatal(err)
	}

	applyKnowledgeMigration(t, admin.SQL, 15, "up")
	var profiles int
	if err := admin.SQL.QueryRowContext(ctx, `SELECT count(*) FROM embedding_configs WHERE role IN ('primary', 'fallback', 'evaluation') AND status = 'candidate' AND dimension = 1024 AND adapter_version = '1'`).Scan(&profiles); err != nil || profiles != 3 {
		t.Fatalf("seeded profiles = %d err=%v", profiles, err)
	}
	var dimensionValue int
	if err := admin.SQL.QueryRowContext(ctx, `SELECT dimension FROM embedding_configs WHERE id = $1`, embPrimaryID).Scan(&dimensionValue); err != nil || dimensionValue != 1024 {
		t.Fatalf("primary dimension = %d err=%v", dimensionValue, err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `UPDATE embedding_configs SET dimension = 512 WHERE id = $1`, embPrimaryID); err == nil {
		t.Fatal("non-1024 dimension update accepted")
	}

	// Identity is immutable once a job references the profile.
	userID, unitID, docID, versionID, chunkID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO users (id,email,display_name) VALUES ($1,$2,'Migration Tester')`, userID, userID.String()+"@test"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO education_units (id,code,name,slug) VALUES ($1,$2,'Migration Unit',$3)`, unitID, "M-"+unitID.String()[:8], "migration-unit-"+unitID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by) VALUES ($1,'Migration doc',$2,'general','published',$3)`, docID, unitID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO knowledge_document_versions (id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,published_at,approved_at) VALUES ($1,$2,1,'published',$3,'a.txt','text/plain',$4,now(),now())`, versionID, docID, "knowledge/"+versionID.String(), userID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO knowledge_chunks (id,version_id,sequence,content) VALUES ($1,$2,0,'migration content')`, chunkID, versionID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `INSERT INTO knowledge_embedding_jobs (chunk_id,embedding_config_id,content_sha256) VALUES ($1,$2,$3)`, chunkID, embPrimaryID, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `UPDATE embedding_configs SET provider = 'other' WHERE id = $1`, embPrimaryID); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("identity mutation was not rejected: %v", err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `UPDATE embedding_configs SET settings = '{"min_cosine_similarity":0.5}'::jsonb WHERE id = $1`, embPrimaryID); err != nil {
		t.Fatalf("settings update rejected: %v", err)
	}

	// Down removes schema, rows, and seeded profiles, then up is repeatable.
	applyKnowledgeMigration(t, admin.SQL, 15, "down")
	var remaining int
	if err := admin.SQL.QueryRowContext(ctx, `SELECT count(*) FROM embedding_configs`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("down left configs=%d err=%v", remaining, err)
	}
	var tableExists bool
	if err := admin.SQL.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = $1 AND table_name = 'knowledge_chunk_embeddings')`, schema).Scan(&tableExists); err != nil || tableExists {
		t.Fatalf("down left embeddings table=%v err=%v", tableExists, err)
	}
	applyKnowledgeMigration(t, admin.SQL, 15, "up")
	if err := admin.SQL.QueryRowContext(ctx, `SELECT dimension FROM embedding_configs WHERE id = $1`, embPrimaryID).Scan(&dimensionValue); err != nil || dimensionValue != 1024 {
		t.Fatalf("re-up primary dimension = %d err=%v", dimensionValue, err)
	}
	var indexCount int
	if err := admin.SQL.QueryRowContext(ctx, `SELECT count(*) FROM pg_indexes WHERE schemaname = $1 AND indexname LIKE 'knowledge_chunk_emb_%_hnsw'`, schema).Scan(&indexCount); err != nil || indexCount != 3 {
		t.Fatalf("per-profile hnsw indexes = %d err=%v", indexCount, err)
	}
}

func TestKnowledgeEmbeddingQueueClaimFencingRetryPostgres(t *testing.T) {
	fixture := newEmbPgFixture(t)
	fixture.activateProfiles(t, embPrimaryID, embFallbackID)
	primaryID := uuid.MustParse(embPrimaryID)
	fallbackID := uuid.MustParse(embFallbackID)
	_, _, chunkA := fixture.insertChunk(t, defaultEmbChunkSpec("Queue A", "queue content a"), 0)
	_, _, chunkB := fixture.insertChunk(t, defaultEmbChunkSpec("Queue B", "queue content b"), 1)

	jobA := fixture.enqueueJob(t, chunkA, primaryID, 3)
	jobB := fixture.enqueueJob(t, chunkB, primaryID, 3)
	// Fallback has an older available_at so the first claim target is the
	// fallback profile; batches never mix profiles.
	fallbackJob := fixture.enqueueJob(t, chunkA, fallbackID, 2)
	now := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET available_at = ? WHERE id = ?`, now.Add(-2*time.Minute), jobA).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET available_at = ? WHERE id = ?`, now.Add(-time.Minute), jobB).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET available_at = ? WHERE id = ?`, now.Add(-3*time.Minute), fallbackJob).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "", Limit: 1, LeaseFor: time.Minute, Now: now}); err == nil {
		t.Fatal("empty lease owner accepted")
	}
	if _, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "owner", Limit: 0, LeaseFor: time.Minute, Now: now}); err == nil {
		t.Fatal("zero claim limit accepted")
	}
	if _, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "owner", Limit: 1, LeaseFor: 0, Now: now}); err == nil {
		t.Fatal("zero lease accepted")
	}

	first, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{
		LeaseOwner: "worker-a", Limit: 10, LeaseFor: time.Minute, Now: now, ProfileID: &primaryID,
	})
	if err != nil || len(first) != 2 {
		t.Fatalf("primary claim = %+v err=%v", first, err)
	}
	if first[0].JobID != jobA || first[1].JobID != jobB {
		t.Fatalf("claim order = %s, %s", first[0].JobID, first[1].JobID)
	}
	for _, lease := range first {
		if lease.Attempts != 1 || lease.MaxAttempts != 3 || lease.LeaseOwner != "worker-a" || lease.FencingGeneration != 2 {
			t.Fatalf("lease = %+v", lease)
		}
		if lease.Profile.ID != embPrimaryID || lease.Profile.Provider != "voyage" || lease.Profile.Model != embedding.VoyageLiteModel || !lease.LeaseExpiresAt.Equal(now.Add(time.Minute)) {
			t.Fatalf("lease profile/expiry = %+v", lease)
		}
	}
	if first[0].ContentSHA256 != sha256Hex([]byte("queue content a")) {
		t.Fatalf("lease hash = %s", first[0].ContentSHA256)
	}

	// Fallback mixes with primary only if unfiltered, and claim must still
	// return one profile only.
	mixed, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-b", Limit: 10, LeaseFor: time.Minute, Now: now})
	if err != nil || len(mixed) != 1 || mixed[0].JobID != fallbackJob || mixed[0].Profile.ID != embFallbackID {
		t.Fatalf("mixed claim = %+v err=%v", mixed, err)
	}

	// Fencing: a stale owner cannot prepare, complete, fail, or release.
	oldLease := first[0]
	expiredNow := now.Add(2 * time.Minute)
	reclaimed, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-c", Limit: 1, LeaseFor: time.Minute, Now: expiredNow, ProfileID: &primaryID})
	if err != nil || len(reclaimed) != 1 || reclaimed[0].JobID != oldLease.JobID || reclaimed[0].Attempts != 2 || reclaimed[0].FencingGeneration != oldLease.FencingGeneration+1 {
		t.Fatalf("reclaim = %+v err=%v", reclaimed, err)
	}
	if _, err := fixture.repo.PrepareEmbeddingJob(fixture.ctx, oldLease); err == nil {
		t.Fatal("stale prepare succeeded")
	} else {
		assertDomainCode(t, err, "REVISION_CONFLICT")
	}
	if err := fixture.repo.CompleteEmbeddingJob(fixture.ctx, EmbeddingSuccessInput{JobID: oldLease.JobID, LeaseOwner: oldLease.LeaseOwner, FencingGeneration: oldLease.FencingGeneration, Vector: testEvalVector(t, "x")}); err == nil {
		t.Fatal("stale complete succeeded")
	} else {
		assertDomainCode(t, err, "REVISION_CONFLICT")
	}
	if err := fixture.repo.FailEmbeddingJob(fixture.ctx, EmbeddingFailureInput{JobID: oldLease.JobID, LeaseOwner: oldLease.LeaseOwner, FencingGeneration: oldLease.FencingGeneration, FailureCode: "STALE"}); err == nil {
		t.Fatal("stale failure succeeded")
	} else {
		assertDomainCode(t, err, "REVISION_CONFLICT")
	}
	if err := fixture.repo.ReleaseEmbeddingJob(fixture.ctx, EmbeddingReleaseInput{JobID: oldLease.JobID, LeaseOwner: oldLease.LeaseOwner, FencingGeneration: oldLease.FencingGeneration}); err == nil {
		t.Fatal("stale release succeeded")
	} else {
		assertDomainCode(t, err, "REVISION_CONFLICT")
	}

	// Release returns the reclaimed attempt without consuming it.
	if err := fixture.repo.ReleaseEmbeddingJob(fixture.ctx, EmbeddingReleaseInput{JobID: reclaimed[0].JobID, LeaseOwner: "worker-c", FencingGeneration: reclaimed[0].FencingGeneration}); err != nil {
		t.Fatal(err)
	}
	state, attempts, owner, code, leaseExpires, finished, fencing := fixture.jobRow(t, reclaimed[0].JobID)
	if state != "queued" || attempts != 1 || owner != nil || code != nil || leaseExpires != nil || finished != nil || fencing <= reclaimed[0].FencingGeneration {
		t.Fatalf("released job state=%s attempts=%d owner=%v code=%v lease=%v finished=%v fencing=%d", state, attempts, owner, code, leaseExpires, finished, fencing)
	}

	// Retryable failure backs off, then becomes claimable with a new attempt.
	// Keep jobB out of the way until its own reclaim assertion below.
	readyAt := expiredNow.Add(10 * time.Minute)
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET available_at = ? WHERE id = ?`, readyAt.Add(15*time.Minute), jobB).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET available_at = ? WHERE id = ?`, readyAt, oldLease.JobID).Error; err != nil {
		t.Fatal(err)
	}
	retryLease, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-d", Limit: 1, LeaseFor: time.Minute, Now: readyAt, ProfileID: &primaryID})
	if err != nil || len(retryLease) != 1 || retryLease[0].Attempts != 2 {
		t.Fatalf("retry claim = %+v err=%v", retryLease, err)
	}
	if err := fixture.repo.FailEmbeddingJob(fixture.ctx, EmbeddingFailureInput{
		JobID: retryLease[0].JobID, LeaseOwner: retryLease[0].LeaseOwner, FencingGeneration: retryLease[0].FencingGeneration,
		FailureCode: embedding.CodeProviderRateLimited, Retryable: true, Now: readyAt,
	}); err != nil {
		t.Fatal(err)
	}
	state, attempts, owner, code, leaseExpires, finished, _ = fixture.jobRow(t, retryLease[0].JobID)
	if state != "queued" || attempts != 2 || owner != nil || code == nil || *code != embedding.CodeProviderRateLimited || leaseExpires != nil || finished != nil {
		t.Fatalf("retryable failure state=%s attempts=%d owner=%v code=%v lease=%v finished=%v", state, attempts, owner, code, leaseExpires, finished)
	}
	var availableAt time.Time
	if err := fixture.client.DB.Raw(`SELECT available_at FROM knowledge_embedding_jobs WHERE id = ?`, retryLease[0].JobID).Scan(&availableAt).Error; err != nil {
		t.Fatal(err)
	}
	if !availableAt.Equal(readyAt.Add(10 * time.Second)) {
		t.Fatalf("retry available_at = %s want %s", availableAt, readyAt.Add(10*time.Second))
	}
	if claims, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-e", Limit: 10, LeaseFor: time.Minute, Now: readyAt.Add(9 * time.Second), ProfileID: &primaryID}); err != nil {
		t.Fatalf("claim before backoff err=%v", err)
	} else {
		for _, claim := range claims {
			if claim.JobID == oldLease.JobID {
				t.Fatalf("retry job claimed before backoff: %+v", claim)
			}
		}
	}
	// Failure after the final permitted attempt is terminal even if flagged
	// retryable: mark the job at its limit first.
	finalAttempt, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-e", Limit: 1, LeaseFor: time.Minute, Now: readyAt.Add(11 * time.Second), ProfileID: &primaryID})
	if err != nil || len(finalAttempt) != 1 || finalAttempt[0].Attempts != 3 {
		t.Fatalf("final attempt claim = %+v err=%v", finalAttempt, err)
	}
	if err := fixture.repo.FailEmbeddingJob(fixture.ctx, EmbeddingFailureInput{
		JobID: finalAttempt[0].JobID, LeaseOwner: finalAttempt[0].LeaseOwner, FencingGeneration: finalAttempt[0].FencingGeneration,
		FailureCode: embedding.CodeProviderUnavailable, Retryable: true, Now: readyAt.Add(11 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	state, attempts, owner, code, leaseExpires, finished, _ = fixture.jobRow(t, finalAttempt[0].JobID)
	if state != "failed" || attempts != 3 || owner != nil || code == nil || *code != embedding.CodeProviderUnavailable || leaseExpires != nil || finished == nil {
		t.Fatalf("terminal failure state=%s attempts=%d owner=%v code=%v lease=%v finished=%v", state, attempts, owner, code, leaseExpires, finished)
	}

	// Non-retryable failure is immediately terminal.
	secondJob := jobB
	state, _, _, _, _, _, _ = fixture.jobRow(t, secondJob)
	if state != "leased" {
		t.Fatalf("jobB initial state = %s", state)
	}
	// jobB was never reclaimed after expiry; reclaim it now.
	reclaimedB, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-f", Limit: 1, LeaseFor: time.Minute, Now: readyAt.Add(20 * time.Minute), ProfileID: &primaryID})
	if err != nil || len(reclaimedB) != 1 || reclaimedB[0].JobID != jobB {
		t.Fatalf("reclaim B = %+v err=%v", reclaimedB, err)
	}
	if err := fixture.repo.FailEmbeddingJob(fixture.ctx, EmbeddingFailureInput{
		JobID: jobB, LeaseOwner: "worker-f", FencingGeneration: reclaimedB[0].FencingGeneration,
		FailureCode: embedding.CodeProviderUnauthorized, Retryable: false, Now: readyAt.Add(20 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	state, _, owner, code, _, finished, _ = fixture.jobRow(t, jobB)
	if state != "failed" || owner != nil || code == nil || *code != embedding.CodeProviderUnauthorized || finished == nil {
		t.Fatalf("non-retryable state=%s owner=%v code=%v finished=%v", state, owner, code, finished)
	}

	// Expired final-attempt lease is finalized as failed on the next claim.
	t.Run("expired final attempt terminal", func(t *testing.T) {
		_, _, chunkC := fixture.insertChunk(t, defaultEmbChunkSpec("Queue C", "queue content c"), 2)
		finalJob := fixture.enqueueJob(t, chunkC, primaryID, 1)
		t0 := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
		claim, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-g", Limit: 1, LeaseFor: time.Second, Now: t0, ProfileID: &primaryID})
		if err != nil || len(claim) != 1 || claim[0].JobID != finalJob {
			t.Fatalf("final claim = %+v err=%v", claim, err)
		}
		claims, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-h", Limit: 1, LeaseFor: time.Second, Now: t0.Add(2 * time.Second), ProfileID: &primaryID})
		if err != nil || len(claims) != 0 {
			t.Fatalf("expired final claimed = %+v err=%v", claims, err)
		}
		state, attempts, owner, code, leaseExpires, finished, _ := fixture.jobRow(t, finalJob)
		if state != "failed" || attempts != 1 || owner != nil || code == nil || *code != "EMBEDDING_LEASE_EXPIRED" || leaseExpires != nil || finished == nil {
			t.Fatalf("expired final job state=%s attempts=%d owner=%v code=%v lease=%v finished=%v", state, attempts, owner, code, leaseExpires, finished)
		}
	})

	// Retired configs are never claimed.
	t.Run("retired profile skipped", func(t *testing.T) {
		if err := fixture.client.DB.Exec(`UPDATE embedding_configs SET status = 'retired' WHERE id = ?`, fallbackID).Error; err != nil {
			t.Fatal(err)
		}
		_, _, chunkD := fixture.insertChunk(t, defaultEmbChunkSpec("Queue D", "queue content d"), 3)
		retiredJob := fixture.enqueueJob(t, chunkD, fallbackID, 2)
		future := time.Now().UTC().Add(24 * time.Hour)
		claims, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-i", Limit: 10, LeaseFor: time.Minute, Now: future, ProfileID: &fallbackID})
		if err != nil || len(claims) != 0 {
			t.Fatalf("retired profile claimed = %+v err=%v", claims, err)
		}
		state, _, _, _, _, _, _ := fixture.jobRow(t, retiredJob)
		if state != "queued" {
			t.Fatalf("retired job state = %s", state)
		}
	})
}

func TestKnowledgeEmbeddingSourceStaleAndCompletionPostgres(t *testing.T) {
	fixture := newEmbPgFixture(t)
	fixture.activateProfiles(t, embPrimaryID, embFallbackID)
	primaryID := uuid.MustParse(embPrimaryID)
	fallbackID := uuid.MustParse(embFallbackID)
	now := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond)

	claimOne := func(t *testing.T, profileID uuid.UUID) EmbeddingJobLease {
		t.Helper()
		claims, err := fixture.repo.ClaimEmbeddingJobs(fixture.ctx, ClaimEmbeddingJobsInput{LeaseOwner: "worker-stale", Limit: 1, LeaseFor: time.Minute, Now: now, ProfileID: &profileID})
		if err != nil || len(claims) != 1 {
			t.Fatalf("claim = %+v err=%v", claims, err)
		}
		return claims[0]
	}

	staleCases := []struct {
		name    string
		mutate  func(t *testing.T, docID, versionID, chunkID uuid.UUID)
		profile uuid.UUID
	}{
		{name: "content hash changed", profile: primaryID, mutate: func(t *testing.T, _, _, chunkID uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_chunks SET content = 'changed after enqueue' WHERE id = ?`, chunkID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "archived", profile: primaryID, mutate: func(t *testing.T, docID, _, _ uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_documents SET archived_at = now() WHERE id = ?`, docID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "document draft", profile: primaryID, mutate: func(t *testing.T, docID, _, _ uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_documents SET status = 'draft' WHERE id = ?`, docID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "superseded version", profile: primaryID, mutate: func(t *testing.T, _, versionID, _ uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_document_versions SET status = 'superseded' WHERE id = ?`, versionID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "blank title", profile: primaryID, mutate: func(t *testing.T, docID, _, _ uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_documents SET title = '   ' WHERE id = ?`, docID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unitless document", profile: primaryID, mutate: func(t *testing.T, docID, _, _ uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_documents SET education_unit_id = NULL WHERE id = ?`, docID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "empty content", profile: primaryID, mutate: func(t *testing.T, _, _, chunkID uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE knowledge_chunks SET content = '   ' WHERE id = ?`, chunkID).Error; err != nil {
				t.Fatal(err)
			}
		}},
		{name: "retired profile", profile: fallbackID, mutate: func(t *testing.T, _, _, _ uuid.UUID) {
			if err := fixture.client.DB.Exec(`UPDATE embedding_configs SET status = 'retired' WHERE id = ?`, fallbackID).Error; err != nil {
				t.Fatal(err)
			}
		}},
	}
	for index, item := range staleCases {
		t.Run(item.name, func(t *testing.T) {
			_, versionID, chunkID := fixture.insertChunk(t, defaultEmbChunkSpec("Stale doc", "original stale content"), index)
			var docIDValue string
			if err := fixture.client.DB.Raw(`SELECT document_id FROM knowledge_document_versions WHERE id = ?`, versionID).Scan(&docIDValue).Error; err != nil {
				t.Fatal(err)
			}
			docID, err := uuid.Parse(docIDValue)
			if err != nil {
				t.Fatal(err)
			}
			jobID := fixture.enqueueJob(t, chunkID, item.profile, 3)
			lease := claimOne(t, item.profile)
			if lease.JobID != jobID {
				t.Fatalf("claimed job = %s want %s", lease.JobID, jobID)
			}
			item.mutate(t, docID, versionID, chunkID)
			if _, err := fixture.repo.PrepareEmbeddingJob(fixture.ctx, lease); !errors.Is(err, ErrEmbeddingJobStale) {
				t.Fatalf("prepare err = %v, want stale", err)
			}
			state, _, owner, code, leaseExpires, finished, _ := fixture.jobRow(t, jobID)
			if state != "cancelled" || owner != nil || code == nil || *code != "EMBEDDING_STALE_SOURCE" || leaseExpires != nil || finished == nil {
				t.Fatalf("stale job state=%s owner=%v code=%v lease=%v finished=%v", state, owner, code, leaseExpires, finished)
			}
			if item.name == "retired profile" {
				if err := fixture.client.DB.Exec(`UPDATE embedding_configs SET status = 'active' WHERE id = ?`, fallbackID).Error; err != nil {
					t.Fatal(err)
				}
			}
		})
	}

	t.Run("future validity remains indexable while retrieval filters it", func(t *testing.T) {
		spec := defaultEmbChunkSpec("Future doc", "future valid content")
		future := time.Now().UTC().AddDate(0, 0, 2)
		spec.validFrom = &future
		_, _, chunkID := fixture.insertChunk(t, spec, 0)
		jobID := fixture.enqueueJob(t, chunkID, primaryID, 3)
		lease := claimOne(t, primaryID)
		if lease.JobID != jobID {
			t.Fatalf("claim = %s want %s", lease.JobID, jobID)
		}
		work, err := fixture.repo.PrepareEmbeddingJob(fixture.ctx, lease)
		if err != nil || work.Content != "future valid content" || work.Lease.ContentSHA256 != sha256Hex([]byte("future valid content")) {
			t.Fatalf("prepare future = %+v err=%v", work, err)
		}
		if err := fixture.repo.CompleteEmbeddingJob(fixture.ctx, EmbeddingSuccessInput{
			JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, Vector: testEvalVector(t, work.Content),
		}); err != nil {
			t.Fatal(err)
		}
		state, _, owner, code, _, finished, _ := fixture.jobRow(t, jobID)
		if state != "succeeded" || owner != nil || code != nil || finished == nil {
			t.Fatalf("completed job state=%s owner=%v code=%v finished=%v", state, owner, code, finished)
		}
		// Completing an already-succeeded fenced job fails the lease check.
		if err := fixture.repo.CompleteEmbeddingJob(fixture.ctx, EmbeddingSuccessInput{
			JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, Vector: testEvalVector(t, work.Content),
		}); err == nil {
			t.Fatal("second completion of succeeded job was accepted")
		} else {
			assertDomainCode(t, err, "REVISION_CONFLICT")
		}
		var storedHash string
		var dimensions int
		if err := fixture.client.DB.Raw(`SELECT content_sha256 FROM knowledge_chunk_embeddings WHERE chunk_id = ? AND embedding_config_id = ?`, chunkID, primaryID).Scan(&storedHash).Error; err != nil {
			t.Fatal(err)
		}
		if storedHash != sha256Hex([]byte("future valid content")) {
			t.Fatalf("stored hash = %q", storedHash)
		}
		if err := fixture.client.DB.Raw(`SELECT vector_dims(embedding) FROM knowledge_chunk_embeddings WHERE chunk_id = ?`, chunkID).Scan(&dimensions).Error; err != nil || dimensions != 1024 {
			t.Fatalf("stored dims = %d err=%v", dimensions, err)
		}
		// Retrieval must still exclude future-valid chunks.
		candidates, err := fixture.store.SearchPublishedChunkVectors(fixture.ctx, &fixture.unitID, embedding.Profile{ID: embPrimaryID, Provider: "voyage", Model: embedding.VoyageLiteModel, Dimension: 1024, Role: embedding.RolePrimary, AdapterVersion: embedding.AdapterVersion}, testEvalVector(t, "future valid content"), 20)
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range candidates {
			if candidate.ChunkID == chunkID {
				t.Fatalf("future-valid vector leaked into retrieval: %+v", candidates)
			}
		}
	})

	t.Run("completion after source change cancels without storing vector", func(t *testing.T) {
		_, _, chunkID := fixture.insertChunk(t, defaultEmbChunkSpec("Complete stale", "completion original"), 1)
		jobID := fixture.enqueueJob(t, chunkID, primaryID, 3)
		lease := claimOne(t, primaryID)
		if lease.JobID != jobID {
			t.Fatalf("claim = %s want %s", lease.JobID, jobID)
		}
		if _, err := fixture.repo.PrepareEmbeddingJob(fixture.ctx, lease); err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`UPDATE knowledge_chunks SET content = 'completion changed' WHERE id = ?`, chunkID).Error; err != nil {
			t.Fatal(err)
		}
		if err := fixture.repo.CompleteEmbeddingJob(fixture.ctx, EmbeddingSuccessInput{
			JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, Vector: testEvalVector(t, "completion original"),
		}); !errors.Is(err, ErrEmbeddingJobStale) {
			t.Fatalf("complete stale err = %v", err)
		}
		var vectors int
		if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_chunk_embeddings WHERE chunk_id = ?`, chunkID).Scan(&vectors).Error; err != nil || vectors != 0 {
			t.Fatalf("stale completion stored %d vectors err=%v", vectors, err)
		}
		state, _, _, code, _, finished, _ := fixture.jobRow(t, jobID)
		if state != "cancelled" || code == nil || *code != "EMBEDDING_STALE_SOURCE" || finished == nil {
			t.Fatalf("stale complete state=%s code=%v finished=%v", state, code, finished)
		}
	})

	t.Run("invalid vector is rejected before storage", func(t *testing.T) {
		_, _, chunkID := fixture.insertChunk(t, defaultEmbChunkSpec("Invalid vector", "invalid vector content"), 2)
		jobID := fixture.enqueueJob(t, chunkID, primaryID, 3)
		lease := claimOne(t, primaryID)
		if lease.JobID != jobID {
			t.Fatalf("claim = %s want %s", lease.JobID, jobID)
		}
		if _, err := fixture.repo.PrepareEmbeddingJob(fixture.ctx, lease); err != nil {
			t.Fatal(err)
		}
		err := fixture.repo.CompleteEmbeddingJob(fixture.ctx, EmbeddingSuccessInput{JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, Vector: make([]float32, 1023)})
		if err == nil || embedding.ErrorCode(err) != embedding.CodeInvalidVector {
			t.Fatalf("invalid vector err = %v", err)
		}
		state, _, _, _, _, _, _ := fixture.jobRow(t, jobID)
		if state != "leased" {
			t.Fatalf("job changed on invalid vector: %s", state)
		}
	})
}

func TestKnowledgeEmbeddingBackfillStatusRequeuePostgres(t *testing.T) {
	fixture := newEmbPgFixture(t)
	fixture.activateProfiles(t, embPrimaryID, embFallbackID)
	primaryID := uuid.MustParse(embPrimaryID)
	fallbackID := uuid.MustParse(embFallbackID)

	_, _, eligibleNew := fixture.insertChunk(t, defaultEmbChunkSpec("Eligible new", "eligible new content"), 0)
	_, _, eligibleFutureValidity := fixture.insertChunk(t, func() embChunkSpec {
		spec := defaultEmbChunkSpec("Eligible future validity", "eligible future validity content")
		future := time.Now().UTC().AddDate(0, 0, 5)
		spec.validFrom = &future
		return spec
	}(), 1)
	_, _, eligibleExisting := fixture.insertChunk(t, defaultEmbChunkSpec("Eligible existing", "eligible existing content"), 2)
	_, _, eligibleStaleVector := fixture.insertChunk(t, defaultEmbChunkSpec("Eligible stale vector", "eligible stale vector content"), 3)
	_, _, draftChunk := fixture.insertChunk(t, func() embChunkSpec {
		spec := defaultEmbChunkSpec("Draft", "draft content")
		spec.docStatus = "draft"
		return spec
	}(), 4)
	_, _, archivedChunk := fixture.insertChunk(t, func() embChunkSpec {
		spec := defaultEmbChunkSpec("Archived", "archived content")
		spec.archived = true
		return spec
	}(), 5)
	_, _, supersededChunk := fixture.insertChunk(t, func() embChunkSpec {
		spec := defaultEmbChunkSpec("Superseded", "superseded content")
		spec.versionStatus = "superseded"
		return spec
	}(), 6)
	_, _, blankTitleChunk := fixture.insertChunk(t, defaultEmbChunkSpec("   ", "blank title content"), 7)
	_, _, emptyContentChunk := fixture.insertChunk(t, defaultEmbChunkSpec("Empty content", "   "), 8)
	_, _, unitlessChunk := fixture.insertChunk(t, func() embChunkSpec {
		spec := defaultEmbChunkSpec("Unitless", "unitless content")
		spec.unitless = true
		return spec
	}(), 9)

	insertVector := func(chunkID, profileID uuid.UUID, text string) {
		t.Helper()
		literal, err := embedding.VectorLiteral(testEvalVector(t, text))
		if err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_chunk_embeddings (chunk_id, embedding_config_id, embedding, content_sha256)
			VALUES (?, ?, ?::vector, ?)`, chunkID, profileID, literal, sha256Hex([]byte(text))).Error; err != nil {
			t.Fatal(err)
		}
	}
	insertVector(eligibleExisting, primaryID, "eligible existing content")
	insertVector(eligibleStaleVector, primaryID, "old stale vector content")

	// Dry run reports counts without enqueueing.
	dry, err := fixture.repo.BackfillEmbeddings(fixture.ctx, EmbeddingBackfillInput{ProfileID: primaryID, DryRun: true, MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	if dry.EligibleChunks != 4 || dry.ExistingVectors != 1 || dry.ActiveJobs != 0 || dry.PendingChunks != 3 || dry.Enqueued != 0 || !dry.DryRun {
		t.Fatalf("dry backfill = %+v", dry)
	}
	if dry.Provider != "voyage" || dry.Model != embedding.VoyageLiteModel {
		t.Fatalf("backfill profile = %+v", dry)
	}
	var jobCount int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_embedding_jobs`).Scan(&jobCount).Error; err != nil || jobCount != 0 {
		t.Fatalf("dry run inserted %d jobs err=%v", jobCount, err)
	}
	if dry.EstimatedTokens <= 0 {
		t.Fatalf("estimated tokens = %d", dry.EstimatedTokens)
	}

	// Non-dry run enqueues only pending eligible chunks for the profile.
	first, err := fixture.repo.BackfillEmbeddings(fixture.ctx, EmbeddingBackfillInput{ProfileID: primaryID, MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	if first.Enqueued != 3 || first.PendingChunks != 3 || first.ActiveJobs != 0 || first.DryRun {
		t.Fatalf("first backfill = %+v", first)
	}
	resumed, err := fixture.repo.BackfillEmbeddings(fixture.ctx, EmbeddingBackfillInput{ProfileID: primaryID, MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Enqueued != 0 || resumed.PendingChunks != 0 || resumed.ActiveJobs != 3 {
		t.Fatalf("resume backfill = %+v", resumed)
	}
	state, attempts, _, _, _, _, fencing := fixture.jobRow(t, fixture.enqueueJobIDFor(t, eligibleFutureValidity, primaryID))
	if state != "queued" || attempts != 0 || fencing != 1 {
		t.Fatalf("queued job = %s attempts=%d fencing=%d", state, attempts, fencing)
	}
	var maxAttempts int
	if err := fixture.client.DB.Raw(`SELECT max_attempts FROM knowledge_embedding_jobs WHERE chunk_id = ? AND embedding_config_id = ?`, eligibleFutureValidity, primaryID).Scan(&maxAttempts).Error; err != nil || maxAttempts != 3 {
		t.Fatalf("job max attempts = %d err=%v", maxAttempts, err)
	}
	for _, skipped := range []uuid.UUID{draftChunk, archivedChunk, supersededChunk, blankTitleChunk, emptyContentChunk, unitlessChunk, eligibleExisting} {
		var count int
		if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_embedding_jobs WHERE chunk_id = ?`, skipped).Scan(&count).Error; err != nil || count != 0 {
			t.Fatalf("ineligible/existing chunk %s got %d jobs err=%v", skipped, count, err)
		}
	}

	// Fallback profile backfill is separate and can also resume.
	fallbackResult, err := fixture.repo.BackfillEmbeddings(fixture.ctx, EmbeddingBackfillInput{ProfileID: fallbackID, MaxAttempts: 2})
	if err != nil || fallbackResult.Enqueued != 4 || fallbackResult.ActiveJobs != 0 {
		t.Fatalf("fallback backfill = %+v err=%v", fallbackResult, err)
	}
	var totalJobs int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_embedding_jobs`).Scan(&totalJobs).Error; err != nil || totalJobs != 7 {
		t.Fatalf("total jobs = %d err=%v", totalJobs, err)
	}
	// Retired/missing profiles are rejected.
	if _, err := fixture.repo.BackfillEmbeddings(fixture.ctx, EmbeddingBackfillInput{ProfileID: uuid.New()}); !errors.Is(err, ErrEmbeddingProfileMissing) {
		t.Fatalf("missing profile err = %v", err)
	}
	if err := fixture.client.DB.Exec(`UPDATE embedding_configs SET status = 'retired' WHERE id = ?`, fallbackID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.repo.BackfillEmbeddings(fixture.ctx, EmbeddingBackfillInput{ProfileID: fallbackID, DryRun: true}); !errors.Is(err, ErrEmbeddingProfileRetired) {
		t.Fatalf("retired profile err = %v", err)
	}
	if err := fixture.client.DB.Exec(`UPDATE embedding_configs SET status = 'active' WHERE id = ?`, fallbackID).Error; err != nil {
		t.Fatal(err)
	}

	// Status reports coverage and job counts for all or one profile.
	statusAll, err := fixture.repo.EmbeddingStatus(fixture.ctx, nil, time.Now().UTC())
	if err != nil || len(statusAll.Profiles) != 3 {
		t.Fatalf("status all = %+v err=%v", statusAll, err)
	}
	primaryStatus, err := fixture.repo.EmbeddingStatus(fixture.ctx, &primaryID, time.Now().UTC())
	if err != nil || len(primaryStatus.Profiles) != 1 {
		t.Fatalf("status primary = %+v err=%v", primaryStatus, err)
	}
	ps := primaryStatus.Profiles[0]
	if ps.ProfileID != primaryID || ps.Provider != "voyage" || ps.Role != "primary" || ps.Status != "active" {
		t.Fatalf("status profile = %+v", ps)
	}
	if ps.EligibleChunks != 4 || ps.VectorizedChunks != 1 || ps.Coverage != 0.25 || ps.QueuedJobs != 3 || ps.LeasedJobs != 0 || ps.SucceededJobs != 0 || ps.FailedJobs != 0 || ps.CancelledJobs != 0 {
		t.Fatalf("primary status = %+v", ps)
	}
	if ps.OldestQueuedAt == nil || ps.LastErrorCode != nil {
		t.Fatalf("primary queue metadata = %+v", ps)
	}
	if _, err := fixture.repo.EmbeddingStatus(fixture.ctx, ptrUUID(uuid.New()), time.Now().UTC()); !errors.Is(err, ErrEmbeddingProfileMissing) {
		t.Fatalf("missing status err = %v", err)
	}

	// Requeue behavior: latest failed/cancelled job with no active job and no
	// matching vector; other profiles and active chunks untouched.
	requeueChunkA := eligibleNew
	requeueChunkB := eligibleFutureValidity
	requeueChunkC := eligibleStaleVector
	requeueJobA := fixture.enqueueJobIDFor(t, requeueChunkA, primaryID)
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET state = 'failed', attempts = 3, finished_at = now(), last_error_code = 'OLD' WHERE id = ?`, requeueJobA).Error; err != nil {
		t.Fatal(err)
	}
	// B has an older queued job plus two failed jobs; only the latest failed
	// job is requeued after the queued job is marked failed.
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET state = 'failed', finished_at = now(), last_error_code = 'OLD' WHERE chunk_id = ? AND embedding_config_id = ? AND state = 'queued'`, requeueChunkB, primaryID).Error; err != nil {
		t.Fatal(err)
	}
	olderB, newerB := uuid.New(), uuid.New()
	for _, job := range []struct {
		id     uuid.UUID
		offset int
	}{{olderB, 2}, {newerB, 3}} {
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_embedding_jobs (id, chunk_id, embedding_config_id, content_sha256, state, attempts, max_attempts, available_at, finished_at, last_error_code, updated_at)
			VALUES (?, ?, ?, ?, 'failed', 2, 3, now() - interval '1 hour', now(), 'OLD', now() + (? * interval '1 minute'))`,
			job.id, requeueChunkB, primaryID, sha256Hex([]byte("eligible future validity content")), job.offset).Error; err != nil {
			t.Fatal(err)
		}
	}
	// existing queued job for C, plus another failed old job for C: no active
	// duplicate should be created.
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET state = 'cancelled', attempts = 1, finished_at = now(), last_error_code = 'CANCELLED' WHERE chunk_id = ? AND embedding_config_id = ?`, requeueChunkC, primaryID).Error; err != nil {
		t.Fatal(err)
	}
	// Requeue requeues C (cancelled + stale vector doesn't match job hash).
	// Add a queued job for eligibleExisting? It has matching vector so no job.
	// Create a failed job for chunkA on fallback to prove profile isolation.
	fallbackFailed := fixture.enqueueJobIDFor(t, requeueChunkA, fallbackID)
	if err := fixture.client.DB.Exec(`UPDATE knowledge_embedding_jobs SET state = 'failed', finished_at = now() WHERE id = ?`, fallbackFailed).Error; err != nil {
		t.Fatal(err)
	}

	requeued, err := fixture.repo.RequeueEmbeddingJobs(fixture.ctx, RequeueEmbeddingInput{ProfileID: primaryID})
	if err != nil {
		t.Fatal(err)
	}
	if requeued.Requeued != 3 {
		t.Fatalf("requeued = %+v", requeued)
	}
	state, attempts, owner, code, leaseExpires, finished, fencingAfter := fixture.jobRow(t, requeueJobA)
	if state != "queued" || attempts != 0 || owner != nil || code != nil || leaseExpires != nil || finished != nil || fencingAfter <= fencing {
		t.Fatalf("requeued A state=%s attempts=%d owner=%v code=%v lease=%v finished=%v fencing=%d", state, attempts, owner, code, leaseExpires, finished, fencingAfter)
	}
	olderState, _, _, _, _, _, _ := fixture.jobRow(t, olderB)
	newerState, newerAttempts, _, newerCode, _, newerFinished, _ := fixture.jobRow(t, newerB)
	if olderState != "failed" || newerState != "queued" || newerAttempts != 0 || newerCode != nil || newerFinished != nil {
		t.Fatalf("B jobs older=%s newer=%s attempts=%d code=%v finished=%v", olderState, newerState, newerAttempts, newerCode, newerFinished)
	}
	fallbackState, _, _, _, _, _, _ := fixture.jobRow(t, fallbackFailed)
	if fallbackState != "failed" {
		t.Fatalf("fallback job changed to %s", fallbackState)
	}
	// Second requeue is a no-op while jobs are queued.
	again, err := fixture.repo.RequeueEmbeddingJobs(fixture.ctx, RequeueEmbeddingInput{ProfileID: primaryID})
	if err != nil || again.Requeued != 0 {
		t.Fatalf("second requeue = %+v err=%v", again, err)
	}
	if _, err := fixture.repo.RequeueEmbeddingJobs(fixture.ctx, RequeueEmbeddingInput{ProfileID: uuid.New()}); !errors.Is(err, ErrEmbeddingProfileMissing) {
		t.Fatalf("missing requeue profile err = %v", err)
	}
}

func (f *embPgFixture) enqueueJobIDFor(t *testing.T, chunkID, profileID uuid.UUID) uuid.UUID {
	t.Helper()
	var idValue string
	if err := f.client.DB.Raw(`SELECT id FROM knowledge_embedding_jobs WHERE chunk_id = ? AND embedding_config_id = ? AND state IN ('queued', 'leased') ORDER BY created_at DESC LIMIT 1`, chunkID, profileID).Scan(&idValue).Error; err != nil {
		t.Fatal(err)
	}
	id, err := uuid.Parse(idValue)
	if err != nil {
		t.Fatalf("no job found for chunk %s profile %s: %v", chunkID, profileID, err)
	}
	return id
}

func ptrUUID(value uuid.UUID) *uuid.UUID { return &value }

func TestKnowledgeEmbeddingVectorSearchPostgres(t *testing.T) {
	fixture := newEmbPgFixture(t)
	fixture.activateProfiles(t, embPrimaryID, embFallbackID)
	primaryID := uuid.MustParse(embPrimaryID)
	fallbackID := uuid.MustParse(embFallbackID)
	primaryProfile := embedding.Profile{ID: embPrimaryID, Provider: "voyage", Model: embedding.VoyageLiteModel, Dimension: 1024, Role: embedding.RolePrimary, AdapterVersion: embedding.AdapterVersion}

	unitB := uuid.New()
	if err := fixture.client.DB.Exec(`INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Other Unit', ?)`, unitB, "O-"+unitB.String()[:8], "other-unit-"+unitB.String()).Error; err != nil {
		t.Fatal(err)
	}
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	tomorrow := time.Now().UTC().AddDate(0, 0, 1)
	contents := map[uuid.UUID]string{}
	insert := func(spec embChunkSpec, sequence int) uuid.UUID {
		_, _, chunkID := fixture.insertChunk(t, spec, sequence)
		contents[chunkID] = spec.content
		return chunkID
	}
	specFor := func(title, content string) embChunkSpec { return defaultEmbChunkSpec(title, content) }
	eligibleA := insert(specFor("Pendaftaran A", "pendaftaran informasi biaya"), 0)
	eligibleB := insert(specFor("Pendaftaran B", "pendaftaran informasi jadwal"), 1)
	expired := insert(func() embChunkSpec {
		spec := specFor("Expired", "pendaftaran expired")
		spec.validUntil = &yesterday
		return spec
	}(), 2)
	future := insert(func() embChunkSpec {
		spec := specFor("Future", "pendaftaran future")
		spec.validFrom = &tomorrow
		return spec
	}(), 3)
	draft := insert(func() embChunkSpec {
		spec := specFor("Draft", "pendaftaran draft")
		spec.docStatus = "draft"
		return spec
	}(), 4)
	archived := insert(func() embChunkSpec {
		spec := specFor("Archived", "pendaftaran archived")
		spec.archived = true
		return spec
	}(), 5)
	superseded := insert(func() embChunkSpec {
		spec := specFor("Superseded", "pendaftaran superseded")
		spec.versionStatus = "superseded"
		return spec
	}(), 6)
	blankTitle := insert(specFor("   ", "pendaftaran blank title"), 7)
	emptyContent := insert(specFor("Empty content", "   "), 8)
	otherUnit := insert(func() embChunkSpec {
		spec := specFor("Other unit", "pendaftaran other unit")
		spec.unitID = &unitB
		return spec
	}(), 9)
	unitless := insert(func() embChunkSpec {
		spec := specFor("Unitless", "pendaftaran unitless")
		spec.unitless = true
		return spec
	}(), 11)
	staleHash := insert(specFor("Stale hash", "pendaftaran informasi stale hash"), 12)

	vectorFor := func(text string) []float32 { return testEvalVector(t, text) }
	insertVector := func(chunkID, profileID uuid.UUID, vector []float32, hashText string) {
		t.Helper()
		literal, err := embedding.VectorLiteral(vector)
		if err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_chunk_embeddings (chunk_id, embedding_config_id, embedding, content_sha256)
			VALUES (?, ?, ?::vector, ?)`, chunkID, profileID, literal, sha256Hex([]byte(hashText))).Error; err != nil {
			t.Fatal(err)
		}
	}
	query := vectorFor("pendaftaran informasi")
	negatedQuery := make([]float32, len(query))
	for index, value := range query {
		negatedQuery[index] = -value
	}
	allChunks := []uuid.UUID{eligibleA, eligibleB, expired, future, draft, archived, superseded, blankTitle, emptyContent, otherUnit, unitless}
	for _, chunkID := range allChunks {
		stored := query
		if chunkID == eligibleB {
			stored = negatedQuery
		}
		insertVector(chunkID, primaryID, stored, contents[chunkID])
	}
	// A vector whose stored content hash no longer matches the current chunk
	// content must be excluded from scoped and all-unit vector candidates.
	insertVector(staleHash, primaryID, query, "pendaftaran informasi old stale hash")
	// Fallback-profile vectors must not leak into a primary search.
	insertVector(eligibleA, fallbackID, query, contents[eligibleA])
	insertVector(otherUnit, fallbackID, query, contents[otherUnit])
	candidates, err := fixture.store.SearchPublishedChunkVectors(fixture.ctx, &fixture.unitID, primaryProfile, query, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		if candidate.ChunkID == staleHash {
			t.Fatalf("stale-hash vector leaked into scoped candidates: %+v", candidates)
		}
	}
	if len(candidates) != 2 || candidates[0].ChunkID != eligibleA || candidates[1].ChunkID != eligibleB {
		t.Fatalf("scoped vector candidates = %+v", candidates)
	}
	if candidates[0].Distance < -1e-6 || candidates[0].Distance > 1e-5 || candidates[0].PublishedAt.IsZero() || candidates[0].Sequence != 0 {
		t.Fatalf("candidate metadata = %+v", candidates[0])
	}
	if candidates[1].Distance < 2-1e-5 || candidates[1].Distance > 2+1e-5 {
		t.Fatalf("opposite-vector distance = %v", candidates[1].Distance)
	}

	allUnits, err := fixture.store.SearchPublishedChunkVectors(fixture.ctx, nil, primaryProfile, query, 20)
	if err != nil || len(allUnits) != 3 {
		t.Fatalf("all-unit candidates = %+v err=%v", allUnits, err)
	}
	foundOtherUnit := false
	for _, candidate := range allUnits {
		if candidate.ChunkID == otherUnit {
			foundOtherUnit = true
		}
		for _, forbidden := range []uuid.UUID{expired, future, draft, archived, superseded, blankTitle, emptyContent, unitless, staleHash} {
			if candidate.ChunkID == forbidden {
				t.Fatalf("ineligible or stale-hash chunk %s leaked", forbidden)
			}
		}
	}
	if !foundOtherUnit {
		t.Fatal("other-unit candidate missing from all-units search")
	}

	// Per-profile min_cosine_similarity filters by maximum cosine distance.
	floored := primaryProfile
	floored.Settings = []byte(`{"min_cosine_similarity":0.5}`)
	if err := floored.ParseSettings(); err != nil {
		t.Fatal(err)
	}
	flooredCandidates, err := fixture.store.SearchPublishedChunkVectors(fixture.ctx, &fixture.unitID, floored, query, 20)
	if err != nil || len(flooredCandidates) != 1 || flooredCandidates[0].ChunkID != eligibleA {
		t.Fatalf("floored candidates = %+v err=%v", flooredCandidates, err)
	}

	if _, err := fixture.store.SearchPublishedChunkVectors(fixture.ctx, &fixture.unitID, primaryProfile, make([]float32, 3), 20); embedding.ErrorCode(err) != embedding.CodeInvalidVector {
		t.Fatalf("invalid query vector err = %v", err)
	}
	invalidProfile := primaryProfile
	invalidProfile.ID = "not-a-uuid"
	if _, err := fixture.store.SearchPublishedChunkVectors(fixture.ctx, &fixture.unitID, invalidProfile, query, 20); embedding.ErrorCode(err) != embedding.CodeInvalidProfile {
		t.Fatalf("invalid profile err = %v", err)
	}

	// Fetch by IDs enforces the same scope/eligibility predicates.
	fetched, err := fixture.store.FetchPublishedChunksByIDs(fixture.ctx, &fixture.unitID, []uuid.UUID{eligibleA, eligibleB, expired, draft, otherUnit})
	if err != nil {
		t.Fatal(err)
	}
	if len(fetched) != 2 {
		t.Fatalf("fetched = %+v", fetched)
	}
	for _, result := range fetched {
		if result.ChunkID != eligibleA && result.ChunkID != eligibleB {
			t.Fatalf("unexpected fetched chunk %s", result.ChunkID)
		}
		if result.Score != 0 || result.Title == "" || result.Content == "" || result.DocumentID == uuid.Nil || result.EducationUnitID != fixture.unitID {
			t.Fatalf("fetched result = %+v", result)
		}
	}
	allFetched, err := fixture.store.FetchPublishedChunksByIDs(fixture.ctx, nil, []uuid.UUID{eligibleA, otherUnit, expired})
	if err != nil || len(allFetched) != 2 {
		t.Fatalf("all fetched = %+v err=%v", allFetched, err)
	}
	emptyFetched, err := fixture.store.FetchPublishedChunksByIDs(fixture.ctx, &fixture.unitID, nil)
	if err != nil || len(emptyFetched) != 0 {
		t.Fatalf("empty fetched = %+v err=%v", emptyFetched, err)
	}

	// The plan must use the profile-pinned partial HNSW index.
	plan, err := fixture.store.ExplainVectorQuery(fixture.ctx, &fixture.unitID, primaryProfile, query, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "Index Scan using knowledge_chunk_emb_11111111111141118111111111111111_hnsw") {
		t.Fatalf("vector plan did not use primary HNSW index:\n%s", plan)
	}
}

func TestKnowledgeEmbeddingPublishEnqueuesJobsAtomicallyPostgres(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	fixture.store.ConfigureEmbeddingMaxAttempts(3)
	if err := fixture.client.DB.Exec(`UPDATE embedding_configs SET status = 'active' WHERE id IN (?, ?)`, embPrimaryID, embFallbackID).Error; err != nil {
		t.Fatal(err)
	}
	created, err := fixture.service.CreateDocument(fixture.ctx, fixture.documentInput("Embedding publish", "admissions", "embedding publish knowledge text"))
	if err != nil {
		t.Fatal(err)
	}
	leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-one", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(leases) != 1 {
		t.Fatalf("extraction claim = %+v err=%v", leases, err)
	}
	extracted, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{
		JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration,
		Text: "embedding publish knowledge text", Extractor: "txt-v1", ExtractorVersion: "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Review(fixture.ctx, ReviewInput{
		Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID,
		ExpectedRevision: extracted.Revision, Decision: ReviewApproved,
	}); err != nil {
		t.Fatal(err)
	}
	approvedDoc, err := fixture.service.GetDocument(fixture.ctx, fixture.actor, created.Document.ID)
	if err != nil {
		t.Fatal(err)
	}
	revision := approvedDoc.LatestVersion.Revision

	// Fault injection after chunks are inserted must roll back chunks and jobs.
	fixture.store.afterPublishChunks = func(*gorm.DB) error { return errors.New("injected publish failure") }
	if _, err := fixture.service.Publish(fixture.ctx, PublishInput{
		Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID,
		ExpectedRevision: revision, ValidFrom: datePtr(2026, 1, 1), ValidUntil: datePtr(2026, 12, 31),
	}); err == nil {
		t.Fatal("injected publish failure was not returned")
	}
	fixture.store.afterPublishChunks = nil
	var chunksBefore, jobsBefore int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_chunks WHERE version_id = ?`, created.Version.ID).Scan(&chunksBefore).Error; err != nil || chunksBefore != 0 {
		t.Fatalf("rolled-back chunks = %d err=%v", chunksBefore, err)
	}
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_embedding_jobs`).Scan(&jobsBefore).Error; err != nil || jobsBefore != 0 {
		t.Fatalf("rolled-back jobs = %d err=%v", jobsBefore, err)
	}

	published, err := fixture.service.Publish(fixture.ctx, PublishInput{
		Actor: fixture.actor, Request: RequestMeta{RequestID: "req-publish-embedding"},
		DocumentID: created.Document.ID, VersionID: created.Version.ID,
		ExpectedRevision: revision, ValidFrom: datePtr(2026, 1, 1), ValidUntil: datePtr(2026, 12, 31),
	})
	if err != nil || published.PublishedVersion == nil || published.PublishedVersion.ID != created.Version.ID {
		t.Fatalf("publish = %+v err=%v", published, err)
	}
	var rows []struct {
		ChunkID   uuid.UUID
		Content   string
		Embedding *string
	}
	if err := fixture.client.DB.Raw(`SELECT id AS chunk_id, content, embedding::text AS embedding FROM knowledge_chunks WHERE version_id = ?`, created.Version.ID).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("publish inserted no chunks")
	}
	for _, row := range rows {
		if row.ChunkID == uuid.Nil || row.Embedding != nil {
			t.Fatalf("chunk row = %+v", row)
		}
		var jobs []struct {
			ProfileID  uuid.UUID
			Hash       string
			MaxAttempt int
			State      string
		}
		if err := fixture.client.DB.Raw(`SELECT embedding_config_id AS profile_id, content_sha256 AS hash, max_attempts AS max_attempt, state FROM knowledge_embedding_jobs WHERE chunk_id = ? ORDER BY embedding_config_id`, row.ChunkID).Scan(&jobs).Error; err != nil {
			t.Fatal(err)
		}
		if len(jobs) != 2 {
			t.Fatalf("chunk %s jobs = %+v", row.ChunkID, jobs)
		}
		for _, job := range jobs {
			if job.ProfileID.String() != embPrimaryID && job.ProfileID.String() != embFallbackID {
				t.Fatalf("evaluation or unknown profile enqueued: %+v", job)
			}
			if job.Hash != sha256Hex([]byte(row.Content)) || job.MaxAttempt != 3 || job.State != "queued" {
				t.Fatalf("job = %+v", job)
			}
		}
	}
	var evaluationJobs int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_embedding_jobs WHERE embedding_config_id = ?`, embEvaluationID).Scan(&evaluationJobs).Error; err != nil || evaluationJobs != 0 {
		t.Fatalf("evaluation jobs = %d err=%v", evaluationJobs, err)
	}
}

func TestKnowledgeEmbeddingHybridServicePostgres(t *testing.T) {
	fixture := newEmbPgFixture(t)
	// Before activation, hybrid retrieval must equal FTS-only.
	_, _, chunkA := fixture.insertChunk(t, defaultEmbChunkSpec("Pendaftaran A", "pendaftaran pendaftaran informasi biaya"), 0)
	_, _, chunkB := fixture.insertChunk(t, defaultEmbChunkSpec("Pendaftaran B", "pendaftaran informasi jadwal"), 1)
	_, _, expired := fixture.insertChunk(t, func() embChunkSpec {
		spec := defaultEmbChunkSpec("Pendaftaran Expired", "pendaftaran informasi expired")
		yesterday := time.Now().UTC().AddDate(0, 0, -1)
		spec.validUntil = &yesterday
		return spec
	}(), 2)
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	_ = yesterday

	primaryProfile := embedding.Profile{ID: embPrimaryID, Provider: "voyage", Model: embedding.VoyageLiteModel, Dimension: 1024, Role: embedding.RolePrimary, AdapterVersion: embedding.AdapterVersion}
	fallbackProfile := embedding.Profile{ID: embFallbackID, Provider: "neuralwatt", Model: embedding.QwenFallbackModel, Dimension: 1024, Role: embedding.RoleFallback, AdapterVersion: embedding.AdapterVersion}
	queryVector := testEvalVector(t, "pendaftaran informasi")
	queryCalls := map[string]int{}
	var primaryErr error
	primary := &embedding.FakeEmbedder{ProfileValue: primaryProfile, Query: func(context.Context, string) ([]float32, error) {
		queryCalls[embPrimaryID]++
		if primaryErr != nil {
			return nil, primaryErr
		}
		return queryVector, nil
	}}
	fallback := &embedding.FakeEmbedder{ProfileValue: fallbackProfile, Query: func(context.Context, string) ([]float32, error) {
		queryCalls[embFallbackID]++
		return queryVector, nil
	}}
	providers := embedding.NewFakeProviders(map[string]embedding.Embedder{embPrimaryID: primary, embFallbackID: fallback})
	service := NewServiceWithOptions(fixture.store, nil, ServiceOptions{EmbeddingEnabled: true, VectorBudget: time.Second, Providers: providers})

	ftsOnly, err := service.searchScoped(fixture.ctx, fixture.unitID, "pendaftaran", 5)
	if err != nil || len(ftsOnly) == 0 {
		t.Fatalf("fts-only search = %+v err=%v", ftsOnly, err)
	}
	if len(queryCalls) != 0 {
		t.Fatalf("disabled profiles called provider: %+v", queryCalls)
	}

	negativeQuery := make([]float32, len(queryVector))
	for index, value := range queryVector {
		negativeQuery[index] = -value
	}
	for _, chunkID := range []uuid.UUID{chunkA, chunkB, expired} {
		stored := queryVector
		if chunkID == chunkB || chunkID == expired {
			stored = negativeQuery
		}
		literal, err := embedding.VectorLiteral(stored)
		if err != nil {
			t.Fatal(err)
		}
		var content string
		if err := fixture.client.DB.Raw(`SELECT content FROM knowledge_chunks WHERE id = ?`, chunkID).Scan(&content).Error; err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_chunk_embeddings (chunk_id, embedding_config_id, embedding, content_sha256)
			VALUES (?, ?, ?::vector, ?)`, chunkID, embPrimaryID, literal, sha256Hex([]byte(content))).Error; err != nil {
			t.Fatal(err)
		}
	}
	fixture.activateProfiles(t, embPrimaryID, embFallbackID)

	hybrid, err := service.searchScoped(fixture.ctx, fixture.unitID, "pendaftaran", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hybrid) != 2 {
		t.Fatalf("hybrid results = %+v", hybrid)
	}
	seen := map[uuid.UUID]bool{}
	for _, result := range hybrid {
		seen[result.ChunkID] = true
		if result.ChunkID == expired {
			t.Fatalf("expired chunk leaked: %+v", result)
		}
	}
	if !seen[chunkA] || !seen[chunkB] {
		t.Fatalf("hybrid missing eligible chunks: %+v", hybrid)
	}
	// Candidate A ranks first in both FTS and vector order, so RRF score is
	// 2/61 versus B's 2/62.
	if hybrid[0].ChunkID != chunkA || hybrid[1].ChunkID != chunkB || hybrid[0].Score <= hybrid[1].Score {
		t.Fatalf("hybrid order/scores = %+v", hybrid)
	}
	if hybrid[0].Score < 0.032 || hybrid[0].Score > 0.034 || hybrid[1].Score < 0.031 || hybrid[1].Score > 0.033 {
		t.Fatalf("hybrid RRF scores = %+v", hybrid)
	}
	if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 0 {
		t.Fatalf("provider calls = %+v", queryCalls)
	}

	// Primary failure falls back to the fallback profile.
	queryCalls = map[string]int{}
	primaryErr = &embedding.ProviderError{Code: embedding.CodeProviderUnavailable, Retryable: true}
	fallbackResult, err := service.searchScoped(fixture.ctx, fixture.unitID, "pendaftaran", 5)
	if err != nil || len(fallbackResult) != 2 {
		t.Fatalf("fallback search = %+v err=%v", fallbackResult, err)
	}
	if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 1 {
		t.Fatalf("fallback provider calls = %+v", queryCalls)
	}
	// Fallback vectors are absent, so FTS-only fallback results preserve FTS
	// scores and ordering.
	if len(fallbackResult) != len(ftsOnly) {
		t.Fatalf("fallback len = %d want %d", len(fallbackResult), len(ftsOnly))
	}
	if fallbackResult[0].Score != ftsOnly[0].Score || fallbackResult[0].ChunkID != ftsOnly[0].ChunkID {
		t.Fatalf("fallback FTS score/order changed: %+v vs %+v", fallbackResult[0], ftsOnly[0])
	}

	// All providers failing degrades to FTS-only.
	queryCalls = map[string]int{}
	fallbackErr := errors.New("provider down")
	fallback.Query = func(context.Context, string) ([]float32, error) {
		queryCalls[embFallbackID]++
		return nil, fallbackErr
	}
	degraded, err := service.searchScoped(fixture.ctx, fixture.unitID, "pendaftaran", 5)
	if err != nil || len(degraded) != len(ftsOnly) || degraded[0].Score != ftsOnly[0].Score {
		t.Fatalf("degraded search = %+v err=%v", degraded, err)
	}
	if queryCalls[embPrimaryID] != 1 || queryCalls[embFallbackID] != 1 {
		t.Fatalf("degraded provider calls = %+v", queryCalls)
	}

	// Disabled flag keeps FTS-only regardless of active profiles/providers.
	disabled := NewServiceWithOptions(fixture.store, nil, ServiceOptions{EmbeddingEnabled: false, Providers: providers})
	disabledResults, err := disabled.searchScoped(fixture.ctx, fixture.unitID, "pendaftaran", 5)
	if err != nil || len(disabledResults) != len(ftsOnly) || disabledResults[0].Score != ftsOnly[0].Score {
		t.Fatalf("disabled search = %+v err=%v", disabledResults, err)
	}
}

func TestKnowledgeEmbeddingWorkerDisabledPostgres(t *testing.T) {
	fixture := newEmbPgFixture(t)
	fixture.activateProfiles(t, embPrimaryID)
	_, _, chunkID := fixture.insertChunk(t, defaultEmbChunkSpec("Disabled worker", "disabled worker content"), 0)
	jobID := fixture.enqueueJob(t, chunkID, uuid.MustParse(embPrimaryID), 3)

	profile := embedding.Profile{
		ID: embPrimaryID, Provider: "voyage", Model: embedding.VoyageLiteModel,
		Dimension: embedding.Dimensions, Role: embedding.RolePrimary,
		AdapterVersion: embedding.AdapterVersion,
	}
	providerCalls := 0
	embedder := &embedding.FakeEmbedder{ProfileValue: profile, Documents: func(context.Context, []string) ([][]float32, error) {
		providerCalls++
		return [][]float32{workerTestVector(0)}, nil
	}}
	providers := embedding.NewFakeProviders(map[string]embedding.Embedder{embPrimaryID: embedder})
	options := EmbeddingWorkerOptions{
		Owner: "embedding-worker-disabled", Batch: 10, Lease: time.Minute,
		Interval: time.Hour, ShutdownTimeout: time.Second, Enabled: false,
		Now: func() time.Time { return time.Now().UTC() },
	}
	disabled, err := NewEmbeddingWorker(fixture.repo, providers, options, nil)
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := disabled.ProcessBatch(fixture.ctx); err != nil || claimed != 0 {
		t.Fatalf("disabled ProcessBatch = %d, %v", claimed, err)
	}
	if providerCalls != 0 {
		t.Fatalf("disabled worker provider calls = %d", providerCalls)
	}
	state, attempts, owner, _, _, _, _ := fixture.jobRow(t, jobID)
	if state != "queued" || attempts != 0 || owner != nil {
		t.Fatalf("disabled worker changed job: state=%s attempts=%d owner=%v", state, attempts, owner)
	}

	options.Owner = "embedding-worker-enabled"
	options.Enabled = true
	enabled, err := NewEmbeddingWorker(fixture.repo, providers, options, nil)
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := enabled.ProcessBatch(fixture.ctx); err != nil || claimed != 1 {
		t.Fatalf("enabled ProcessBatch = %d, %v", claimed, err)
	}
	if providerCalls != 1 {
		t.Fatalf("enabled worker provider calls = %d", providerCalls)
	}
	state, attempts, owner, _, _, _, _ = fixture.jobRow(t, jobID)
	if state != "succeeded" || attempts != 1 || owner != nil {
		t.Fatalf("enabled worker job state=%s attempts=%d owner=%v", state, attempts, owner)
	}
	var embeddingCount int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_chunk_embeddings WHERE chunk_id = ? AND embedding_config_id = ?`, chunkID, embPrimaryID).Scan(&embeddingCount).Error; err != nil || embeddingCount != 1 {
		t.Fatalf("enabled worker embeddings = %d err=%v", embeddingCount, err)
	}
}
