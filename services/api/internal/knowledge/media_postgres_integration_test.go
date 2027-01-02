package knowledge

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func setupMediaMigrationSchema(t *testing.T, databaseURL string, upTo int64) *database.Client {
	t.Helper()
	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("media_%d", time.Now().UnixNano())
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
	for version := int64(1); version <= upTo; version++ {
		applyKnowledgeMigration(t, client.SQL, version, "up")
	}
	t.Cleanup(func() {
		_ = client.Close()
		_, _ = admin.SQL.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close()
	})
	return client
}

func TestKnowledgeMediaMigration000017UpAndDown(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client := setupMediaMigrationSchema(t, databaseURL, 16)

	userID := uuid.New()
	if err := client.DB.Exec(`INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Media Migrator')`, userID, userID.String()+"@test").Error; err != nil {
		t.Fatal(err)
	}
	documentID, versionID := uuid.New(), uuid.New()
	if err := client.DB.Exec(`INSERT INTO knowledge_documents (id,title,category,created_by) VALUES (?, 'Media migration', 'general', ?)`, documentID, userID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO knowledge_document_versions (id,document_id,version_number,source_object_key,original_filename,mime_type,created_by) VALUES (?, ?, 1, ?, 'source.png', 'image/png', ?)`,
		versionID, documentID, "knowledge/"+uuid.NewString()+"/"+documentID.String()+"/v1/"+versionID.String()+".png", userID).Error; err != nil {
		t.Fatal(err)
	}
	insertJob := func(kind string) error {
		return client.DB.Exec(`INSERT INTO knowledge_ingestion_jobs (version_id, job_kind, state) VALUES (?, ?, 'queued')`, versionID, kind).Error
	}
	if err := insertJob("extract"); err != nil {
		t.Fatalf("extract job before migration 17 failed: %v", err)
	}
	if err := insertJob("ocr"); err == nil {
		t.Fatal("ocr job accepted before migration 17")
	}

	applyKnowledgeMigration(t, client.SQL, 17, "up")
	if err := insertJob("ocr"); err != nil {
		t.Fatalf("ocr job rejected after migration 17: %v", err)
	}
	if err := insertJob("embed"); err == nil {
		t.Fatal("invalid job kind accepted after migration 17")
	}
	if err := applyKnowledgeMigrationResult(client.SQL, 17, "down"); err == nil {
		t.Fatal("down migration succeeded while ocr jobs existed")
	}
	if err := client.DB.Exec(`DELETE FROM knowledge_ingestion_jobs WHERE job_kind = 'ocr'`).Error; err != nil {
		t.Fatal(err)
	}
	applyKnowledgeMigration(t, client.SQL, 17, "down")
	if err := insertJob("ocr"); err == nil {
		t.Fatal("ocr job accepted after down migration")
	}
	var extractCount int64
	if err := client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs WHERE job_kind = 'extract'`).Scan(&extractCount).Error; err != nil || extractCount != 1 {
		t.Fatalf("extract rows after rollback = %d err=%v", extractCount, err)
	}
	applyKnowledgeMigration(t, client.SQL, 17, "up")
	if err := insertJob("ocr"); err != nil {
		t.Fatalf("ocr job rejected after re-applying migration 17: %v", err)
	}
}

type mediaDBFixture struct {
	ctx     context.Context
	client  *database.Client
	store   *PostgresIntakeRepository
	service *IntakeService
	actor   access.Principal
	unitID  uuid.UUID
}

func newMediaDBFixture(t *testing.T, databaseURL string) *mediaDBFixture {
	t.Helper()
	return newMediaDBFixtureAt(t, databaseURL, 17)
}

func newMediaDBFixtureAt(t *testing.T, databaseURL string, upTo int64) *mediaDBFixture {
	t.Helper()
	client := setupMediaMigrationSchema(t, databaseURL, upTo)
	ctx := context.Background()
	userID, unitID := uuid.New(), uuid.New()
	if err := client.DB.Exec(`INSERT INTO users (id,email,display_name) VALUES (?, ?, 'Media Uploader')`, userID, userID.String()+"@test").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Media Unit', ?)`, unitID, "M-"+unitID.String()[:8], "media-unit-"+unitID.String()).Error; err != nil {
		t.Fatal(err)
	}
	actor := access.Principal{
		UserID: userID, DisplayName: "Media Uploader",
		OrganizationID: uuid.MustParse("10000000-0000-0000-0000-000000000001"),
		Assignments: []access.Assignment{{
			ID: uuid.New(), Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
			Permissions: []string{PermissionRead, PermissionCreate, PermissionReview, PermissionPublish},
		}},
	}
	objects, err := NewFSObjectStore(filepath.Join(t.TempDir(), "objects"))
	if err != nil {
		t.Fatal(err)
	}
	policy := mediaPolicy(true)
	store := NewPostgresIntakeRepository(client.DB)
	return &mediaDBFixture{
		ctx: ctx, client: client, store: store, service: NewIntakeService(store, objects, policy),
		actor: actor, unitID: unitID,
	}
}

func (f *mediaDBFixture) createMediaDocument(t *testing.T, key, filename, mime string, data []byte) CreateIntakeResult {
	t.Helper()
	result, err := f.service.CreateDocument(f.ctx, CreateDocumentInput{
		Actor: f.actor, Request: RequestMeta{RequestID: "req-media", TraceID: "trace-media"},
		IdempotencyKey: key, UploadAttempt: 1,
		Title: "Media " + key, EducationUnitID: f.unitID, Category: "general", Language: "id",
		Filename: filename, DeclaredContentType: mime, Size: int64(len(data)), Source: bytes.NewReader(data),
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestKnowledgeMediaSampleOCRQueueUsesOldestCreatedAt(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	f := newMediaDBFixture(t, databaseURL)
	pngData := makeTestPNG(t, 2, 2)

	olderDocument := f.createMediaDocument(t, "older-ocr-doc", "older.png", "image/png", pngData)
	newerDocument := f.createMediaDocument(t, "newer-ocr-doc", "newer.png", "image/png", pngData)
	now := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	for _, job := range []struct {
		versionID uuid.UUID
		createdAt time.Time
	}{
		{versionID: olderDocument.Version.ID, createdAt: now.Add(-30 * time.Minute)},
		{versionID: newerDocument.Version.ID, createdAt: now.Add(-5 * time.Minute)},
	} {
		if err := f.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET created_at = ? WHERE version_id = ? AND job_kind = ?`, job.createdAt, job.versionID, JobKindOCR).Error; err != nil {
			t.Fatal(err)
		}
	}

	state, err := f.service.SampleOCRQueue(f.ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if state.Depth != 2 || state.MaxAge != 30*time.Minute {
		t.Fatalf("ocr queue = %+v, want depth=2 max_age=30m", state)
	}
}

func TestKnowledgeMediaOCRJobsMetadataLeasesReprocessAndArchive(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	f := newMediaDBFixture(t, databaseURL)
	pngData := makeTestPNG(t, 2, 2)

	media := f.createMediaDocument(t, "media-doc-key", "scan.png", "image/png", pngData)
	if media.Version.MIMEType != MIMEPNG || media.Version.LatestJob == nil || media.Version.LatestJob.Kind != JobKindOCR {
		t.Fatalf("media create = %+v latest=%+v", media.Version, media.Version.LatestJob)
	}
	replay := f.createMediaDocument(t, "media-doc-key", "scan.png", "image/png", pngData)
	if !replay.Replayed || replay.Version.ID != media.Version.ID || replay.Document.ID != media.Document.ID {
		t.Fatalf("media replay = %+v", replay)
	}
	text := f.createMediaDocument(t, "text-doc-key", "policy.txt", "text/plain", []byte("plain text policy"))
	if text.Version.LatestJob == nil || text.Version.LatestJob.Kind != JobKindExtract {
		t.Fatalf("text create job = %+v", text.Version.LatestJob)
	}

	// Queue sampling counts only queued OCR jobs and reports their age.
	queuedBeforeClaim, err := f.service.SampleOCRQueue(f.ctx, time.Now().UTC())
	if err != nil || queuedBeforeClaim.Depth != 1 || queuedBeforeClaim.MaxAge < 0 {
		t.Fatalf("ocr queue before claim = %+v err=%v", queuedBeforeClaim, err)
	}

	// Claim isolation: extract worker never sees OCR jobs and vice versa.
	extractLeases, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{LeaseOwner: "text-worker", Kind: JobKindExtract, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(extractLeases) != 1 || extractLeases[0].Kind != JobKindExtract || extractLeases[0].VersionID != text.Version.ID {
		t.Fatalf("extract claims = %+v err=%v", extractLeases, err)
	}
	ocrLeases, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{LeaseOwner: "ocr-worker-1", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(ocrLeases) != 1 || ocrLeases[0].Kind != JobKindOCR || ocrLeases[0].VersionID != media.Version.ID {
		t.Fatalf("ocr claims = %+v err=%v", ocrLeases, err)
	}
	lease := ocrLeases[0]
	queuedAfterClaim, err := f.service.SampleOCRQueue(f.ctx, time.Now().UTC())
	if err != nil || queuedAfterClaim.Depth != 0 {
		t.Fatalf("ocr queue after claim = %+v err=%v", queuedAfterClaim, err)
	}

	// Lease renewal succeeds only for the current owner/generation.
	expires, err := f.service.RenewLease(f.ctx, RenewLeaseInput{JobID: lease.JobID, LeaseOwner: "ocr-worker-1", FencingGeneration: lease.FencingGeneration, LeaseFor: 2 * time.Minute})
	if err != nil || !expires.After(time.Now().UTC()) {
		t.Fatalf("renew = %v err=%v", expires, err)
	}
	_, err = f.service.RenewLease(f.ctx, RenewLeaseInput{JobID: lease.JobID, LeaseOwner: "other-worker", FencingGeneration: lease.FencingGeneration, LeaseFor: time.Minute})
	assertDomainCode(t, err, "REVISION_CONFLICT")
	_, err = f.service.RenewLease(f.ctx, RenewLeaseInput{JobID: lease.JobID, LeaseOwner: "ocr-worker-1", FencingGeneration: lease.FencingGeneration + 1, LeaseFor: time.Minute})
	assertDomainCode(t, err, "REVISION_CONFLICT")

	// Completion persists additive media/OCR metadata and warnings.
	width, height := 2, 2
	mediaMeta := &ExtractionMedia{
		Kind: "image", Format: "png", PageCount: 1, Width: &width, Height: &height,
		OCRPages: 1, OCREmptyPages: 0,
	}
	ocrMeta := &ExtractionOCR{
		Provider: "deepseek", Purpose: "text_recognition", Attempts: 1,
		SucceededPages: 1, InputTokens: 100, OutputTokens: 30,
	}
	completed, err := f.service.CompleteExtraction(f.ctx, ExtractSuccessInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
		Text: "[Halaman 1]\nTeks hasil pindai sintetis.", Extractor: "png-v1", ExtractorVersion: "1",
		Metadata: ExtractionMetadata{Media: mediaMeta, OCR: ocrMeta},
		Warnings: []ExtractionWarning{{Code: "OCR_EMPTY_PAGE", Message: "Synthetic warning."}},
	})
	if err != nil {
		t.Fatalf("complete OCR extraction: %v", err)
	}
	if completed.Status != "pending_review" || completed.LatestJob == nil || completed.LatestJob.State != JobSucceeded {
		t.Fatalf("completed version = %+v", completed)
	}
	var metadataJSON string
	if err := f.client.DB.Raw(`SELECT extraction_metadata::text FROM knowledge_document_versions WHERE id = ?`, media.Version.ID).Scan(&metadataJSON).Error; err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{`"extractor": "png-v1"`, `"kind": "image"`, `"provider": "deepseek"`, `"purpose": "text_recognition"`, `"succeeded_pages": 1`, `"OCR_EMPTY_PAGE"`} {
		if !bytes.Contains([]byte(metadataJSON), []byte(fragment)) {
			t.Fatalf("stored extraction_metadata missing %s: %s", fragment, metadataJSON)
		}
	}
	detail, err := f.service.GetVersion(f.ctx, f.actor, media.Document.ID, media.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.ExtractionMetadata.Media == nil || detail.ExtractionMetadata.OCR == nil ||
		detail.ExtractionMetadata.Media.OCRPages != 1 || detail.ExtractionMetadata.OCR.Attempts != 1 ||
		detail.ExtractionMetadata.Media.Width == nil || *detail.ExtractionMetadata.Media.Width != 2 {
		t.Fatalf("decoded metadata = %+v", detail.ExtractionMetadata)
	}

	// Manual edit preserves media/OCR metadata and warning provenance.
	edited, err := f.service.UpdateExtraction(f.ctx, UpdateExtractionInput{
		Actor: f.actor, Request: RequestMeta{RequestID: "req-edit"}, DocumentID: media.Document.ID, VersionID: media.Version.ID,
		ExpectedRevision: completed.Revision, Text: "Manual corrected text.", Reason: "fix typo",
	})
	if err != nil {
		t.Fatal(err)
	}
	editedDetail, err := f.service.GetVersion(f.ctx, f.actor, media.Document.ID, media.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if editedDetail.ExtractionMetadata.Extractor != "manual-v1" || editedDetail.ExtractionMetadata.Media == nil ||
		editedDetail.ExtractionMetadata.OCR == nil || editedDetail.ExtractionMetadata.OCR.InputTokens != 100 ||
		len(editedDetail.ExtractionMetadata.Warnings) != 1 {
		t.Fatalf("manual edit metadata = %+v", editedDetail.ExtractionMetadata)
	}

	// Reprocess of a media version enqueues another ocr job.
	reprocessed, err := f.service.Reprocess(f.ctx, ReprocessInput{
		Actor: f.actor, Request: RequestMeta{RequestID: "req-reprocess"}, DocumentID: media.Document.ID, VersionID: media.Version.ID,
		ExpectedRevision: edited.Version.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reprocessed.Job.Kind != JobKindOCR || !reprocessed.DiscardedManualEdit {
		t.Fatalf("reprocess = %+v job=%+v", reprocessed, reprocessed.Job)
	}
	var reprocessKind string
	if err := f.client.DB.Raw(`SELECT job_kind FROM knowledge_ingestion_jobs WHERE id = ?`, reprocessed.Job.ID).Scan(&reprocessKind).Error; err != nil || reprocessKind != JobKindOCR {
		t.Fatalf("reprocess job kind = %q err=%v", reprocessKind, err)
	}

	// Expired lease reclaim and stale-write fencing.
	second := f.createMediaDocument(t, "media-lease-key", "scan.png", "image/png", pngData)
	firstClaim, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{LeaseOwner: "ocr-worker-a", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	var secondLease *JobLease
	for index := range firstClaim {
		if firstClaim[index].VersionID == second.Version.ID {
			secondLease = &firstClaim[index]
		}
	}
	if secondLease == nil {
		t.Fatalf("second media job not claimed: %+v", firstClaim)
	}
	if err := f.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET lease_expires_at = now() - interval '1 second' WHERE id = ?`, secondLease.JobID).Error; err != nil {
		t.Fatal(err)
	}
	reclaimed, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{LeaseOwner: "ocr-worker-b", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	var secondReclaim *JobLease
	for index := range reclaimed {
		if reclaimed[index].JobID == secondLease.JobID {
			secondReclaim = &reclaimed[index]
		}
	}
	if secondReclaim == nil || secondReclaim.Attempts <= secondLease.Attempts || secondReclaim.FencingGeneration <= secondLease.FencingGeneration {
		t.Fatalf("reclaim = %+v from %+v", secondReclaim, secondLease)
	}
	_, err = f.service.CompleteExtraction(f.ctx, ExtractSuccessInput{
		JobID: secondLease.JobID, LeaseOwner: secondLease.LeaseOwner, FencingGeneration: secondLease.FencingGeneration,
		Text: "stale write", Extractor: "png-v1", ExtractorVersion: "1",
	})
	assertDomainCode(t, err, "REVISION_CONFLICT")

	// Archive cancels active OCR jobs and blocks renewal.
	third := f.createMediaDocument(t, "media-archive-key", "scan.png", "image/png", pngData)
	documentDetail, err := f.service.GetDocument(f.ctx, f.actor, third.Document.ID)
	if err != nil {
		t.Fatal(err)
	}
	queuedBefore, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{LeaseOwner: "ocr-worker-idle", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	var thirdLease *JobLease
	for index := range queuedBefore {
		if queuedBefore[index].VersionID == third.Version.ID {
			thirdLease = &queuedBefore[index]
		}
	}
	if thirdLease == nil {
		t.Fatalf("third media job not claimed for archive test: %+v", queuedBefore)
	}
	archive, err := f.service.Archive(f.ctx, ArchiveInput{
		Actor: f.actor, Request: RequestMeta{RequestID: "req-archive"}, DocumentID: third.Document.ID,
		ExpectedRevision: documentDetail.Revision, Reason: "synthetic archive test",
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelled := false
	for _, id := range archive.CancelledJobIDs {
		if id == thirdLease.JobID {
			cancelled = true
		}
	}
	if !cancelled {
		t.Fatalf("archive did not cancel OCR job: %+v", archive.CancelledJobIDs)
	}
	_, err = f.service.RenewLease(f.ctx, RenewLeaseInput{JobID: thirdLease.JobID, LeaseOwner: thirdLease.LeaseOwner, FencingGeneration: thirdLease.FencingGeneration, LeaseFor: time.Minute})
	assertDomainCode(t, err, "REVISION_CONFLICT")
	afterArchive, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{LeaseOwner: "ocr-worker-after", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	for _, lease := range afterArchive {
		if lease.VersionID == third.Version.ID {
			t.Fatalf("archived OCR job was claimed: %+v", lease)
		}
	}
}

func TestKnowledgeOCRDisabledStoredResultsReadableAndUploadRejected(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	f := newMediaDBFixtureAt(t, databaseURL, 18)
	pngData := makeTestPNG(t, 2, 2)
	cached := int64(20)
	energy := 120.0
	cost := 0.000068

	seeds := []struct {
		name string
		ocr  *ExtractionOCR
	}{
		{
			name: "deepseek",
			ocr: &ExtractionOCR{
				Provider: OCRProviderDeepSeek, Purpose: OCRProviderPurpose, Attempts: 1,
				SucceededPages: 1, InputTokens: 100, OutputTokens: 30,
			},
		},
		{
			name: "neuralwatt",
			ocr: &ExtractionOCR{
				Provider: OCRProviderNameNeuralwatt, Purpose: OCRProviderPurpose, Attempts: 1,
				SucceededPages: 1, InputTokens: 100, OutputTokens: 30,
				Model: OCRModelDeepSeekV41FlashFlex, ServiceTier: OCRServiceTierFlex35,
				CachedInputTokens: &cached, EnergyJoules: &energy, EstimatedCostUSD: &cost,
			},
		},
	}
	disabled := NewIntakeService(f.store, nil, mediaPolicy(false))
	disabledPolicy := disabled.Policy()
	if disabledPolicy.OCREnabled {
		t.Fatalf("disabled policy enabled: %+v", disabledPolicy)
	}
	for _, seed := range seeds {
		t.Run(seed.name, func(t *testing.T) {
			if err := ValidateExtractionOCR(seed.ocr); err != nil {
				t.Fatalf("seed metadata invalid: %v", err)
			}
			created := f.createMediaDocument(t, "stored-"+seed.name, seed.name+".png", "image/png", pngData)
			leases, err := f.service.ClaimJobs(f.ctx, ClaimJobsInput{
				LeaseOwner: "ocr-worker-" + seed.name, Kind: JobKindOCR, Limit: 10,
				LeaseFor: time.Minute, Now: time.Now().UTC(),
			})
			if err != nil {
				t.Fatal(err)
			}
			var lease *JobLease
			for index := range leases {
				if leases[index].VersionID == created.Version.ID {
					lease = &leases[index]
				}
			}
			if lease == nil {
				t.Fatalf("missing OCR lease: %+v", leases)
			}
			width, height := 2, 2
			ocrCopy := *seed.ocr
			if _, err := f.service.CompleteExtraction(f.ctx, ExtractSuccessInput{
				JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
				Text: "Teks hasil pindai sintetis " + seed.name, Extractor: "png-v1", ExtractorVersion: "1",
				Metadata: ExtractionMetadata{
					Media: &ExtractionMedia{
						Kind: "image", Format: "png", PageCount: 1, Width: &width, Height: &height,
						OCRPages: 1, OCREmptyPages: 0,
					},
					OCR: &ocrCopy,
				},
			}); err != nil {
				t.Fatalf("complete %s extraction: %v", seed.name, err)
			}

			// Stored result remains readable with OCR disabled.
			detail, err := disabled.GetVersion(f.ctx, f.actor, created.Document.ID, created.Version.ID)
			if err != nil {
				t.Fatalf("disabled GetVersion %s: %v", seed.name, err)
			}
			if detail.ExtractionMetadata.OCR == nil || detail.ExtractionMetadata.Media == nil {
				t.Fatalf("disabled metadata = %+v", detail.ExtractionMetadata)
			}
			got := detail.ExtractionMetadata.OCR
			if got.Provider != seed.ocr.Provider || got.Purpose != OCRProviderPurpose ||
				got.Attempts != 1 || got.SucceededPages != 1 || got.InputTokens != 100 || got.OutputTokens != 30 {
				t.Fatalf("disabled OCR metadata = %+v", got)
			}
			if seed.name == "neuralwatt" {
				if got.Model != OCRModelDeepSeekV41FlashFlex || got.ServiceTier != OCRServiceTierFlex35 ||
					got.CachedInputTokens == nil || *got.CachedInputTokens != cached ||
					got.EnergyJoules == nil || *got.EnergyJoules != energy ||
					got.EstimatedCostUSD == nil || *got.EstimatedCostUSD != cost {
					t.Fatalf("disabled NeuralWatt metadata = %+v", got)
				}
				if err := ValidateExtractionOCR(got); err != nil {
					t.Fatalf("disabled NeuralWatt metadata invalid: %v", err)
				}
			} else if got.Model != "" || got.ServiceTier != "" || got.CachedInputTokens != nil ||
				got.EnergyJoules != nil || got.EstimatedCostUSD != nil {
				t.Fatalf("disabled DeepSeek metadata gained fields: %+v", got)
			}
			if _, err := disabled.GetDocument(f.ctx, f.actor, created.Document.ID); err != nil {
				t.Fatalf("disabled GetDocument %s: %v", seed.name, err)
			}
		})
	}

	// With OCR disabled, API upload admission still rejects media with
	// UNSUPPORTED_FILE_TYPE and creates no document or job.
	var docsBefore, jobsBefore int64
	if err := f.client.DB.Raw(`SELECT count(*) FROM knowledge_documents`).Scan(&docsBefore).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs`).Scan(&jobsBefore).Error; err != nil {
		t.Fatal(err)
	}
	rejectedInputs := []struct {
		filename, mime string
		data           []byte
	}{
		{"disabled.png", "image/png", pngData},
		{"disabled.pdf", "application/pdf", []byte("%PDF-1.7\nsynthetic\n")},
	}
	for _, input := range rejectedInputs {
		_, err := disabled.CreateDocument(f.ctx, CreateDocumentInput{
			Actor: f.actor, Request: RequestMeta{RequestID: "req-disabled-" + input.filename, TraceID: "trace-disabled"},
			IdempotencyKey: "disabled-upload-" + input.filename, UploadAttempt: 1,
			Title: "Disabled " + input.filename, EducationUnitID: f.unitID, Category: "general", Language: "id",
			Filename: input.filename, DeclaredContentType: input.mime, Size: int64(len(input.data)),
			Source: bytes.NewReader(input.data),
		})
		assertDomainCode(t, err, string(CodeUnsupportedFileType))
	}
	var docsAfter, jobsAfter int64
	if err := f.client.DB.Raw(`SELECT count(*) FROM knowledge_documents`).Scan(&docsAfter).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs`).Scan(&jobsAfter).Error; err != nil {
		t.Fatal(err)
	}
	if docsAfter != docsBefore || jobsAfter != jobsBefore {
		t.Fatalf("disabled upload created records: docs %d->%d jobs %d->%d", docsBefore, docsAfter, jobsBefore, jobsAfter)
	}
}
