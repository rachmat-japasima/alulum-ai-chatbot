package knowledge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"gorm.io/gorm"
)

type k3Fixture struct {
	ctx        context.Context
	schema     string
	admin      *database.Client
	client     *database.Client
	store      *PostgresIntakeRepository
	service    *IntakeService
	actor      access.Principal
	otherActor access.Principal
	unitID     uuid.UUID
}

func TestKnowledgeIntakePostgresLifecycle(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	input := fixture.documentInput("Admissions rules", "admissions", "v1 knowledge")
	notes := "  Initial policy draft  "
	input.VersionNotes = &notes
	created, err := fixture.service.CreateDocument(fixture.ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if created.Version.CreatedBy != fixture.actor.UserID || created.Version.Status != "processing" || created.Document.Status != "processing" {
		t.Fatalf("unexpected create result: %+v", created)
	}
	if created.Version.VersionNotes == nil || *created.Version.VersionNotes != "Initial policy draft" {
		t.Fatalf("version notes were not trimmed and persisted: %+v", created.Version.VersionNotes)
	}
	if created.Version.ContentSHA256 != nil {
		t.Fatalf("content hash must be null before extraction: %+v", *created.Version.ContentSHA256)
	}
	if created.Document.LatestReviewDecision != nil {
		t.Fatalf("document must start with no review decision: %+v", created.Document.LatestReviewDecision)
	}
	var storedNotes string
	if err := fixture.client.DB.Raw(`SELECT version_notes FROM knowledge_document_versions WHERE id = ?`, created.Version.ID).Scan(&storedNotes).Error; err != nil || storedNotes != "Initial policy draft" {
		t.Fatalf("stored version notes = %q err=%v", storedNotes, err)
	}
	var auditNotes string
	if err := fixture.client.DB.Raw(`SELECT metadata->>'version_notes' FROM audit_logs WHERE action = 'knowledge.document.create' ORDER BY created_at LIMIT 1`).Scan(&auditNotes).Error; err != nil || auditNotes != "Initial policy draft" {
		t.Fatalf("audit version notes = %q err=%v", auditNotes, err)
	}
	if created.Version.CreatedByDisplayName != fixture.actor.DisplayName {
		t.Fatalf("uploader display = %q", created.Version.CreatedByDisplayName)
	}
	if _, err := fixture.objects().Stat(fixture.ctx, fixture.objectKeyForVersion(t, created.Version.ID)); err != nil {
		t.Fatalf("source object was not published: %v", err)
	}
	unitlessDocument, unitlessVersion := uuid.New(), uuid.New()
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_documents (id,title,category,status,created_by) VALUES (?, 'Unitless legacy', 'general', 'processing', ?)`, unitlessDocument, fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_document_versions (id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by) VALUES (?, ?, 1, 'processing', ?, 'legacy.txt', 'text/plain', ?)`, unitlessVersion, unitlessDocument, fmt.Sprintf("knowledge/%s/%s/v1/%s.txt", uuid.New(), unitlessDocument, unitlessVersion), fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by) VALUES (?, 'Versionless legacy', ?, 'general', 'draft', ?)`, uuid.New(), fixture.unitID, fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}
	generalPage, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "visible-list"}, Limit: 20})
	if err != nil || len(generalPage.Data) != 1 || generalPage.Data[0].ID != created.Document.ID {
		t.Fatalf("legacy rows were visible: %+v err=%v", generalPage, err)
	}

	replay, err := fixture.service.CreateDocument(fixture.ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if replay.Document.ID != created.Document.ID || replay.Version.ID != created.Version.ID {
		t.Fatalf("replay created duplicate identity: %+v", replay)
	}
	if !replay.Replayed {
		t.Fatal("idempotent replay was not identified")
	}
	changed := input
	changed.Source = bytes.NewReader([]byte("different source"))
	changed.Size = int64(len("different source"))
	_, err = fixture.service.CreateDocument(fixture.ctx, changed)
	assertDomainCode(t, err, "IDEMPOTENCY_KEY_REUSED")

	leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-one", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(leases) != 1 {
		t.Fatalf("claim = %+v err=%v", leases, err)
	}
	firstLease := leases[0]
	if err := fixture.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET lease_expires_at = now() - interval '1 second' WHERE id = ?`, firstLease.JobID).Error; err != nil {
		t.Fatal(err)
	}
	leases, err = fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-two", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(leases) != 1 {
		t.Fatalf("reclaim = %+v err=%v", leases, err)
	}
	secondLease := leases[0]
	if secondLease.FencingGeneration <= firstLease.FencingGeneration {
		t.Fatalf("fencing did not increase: %+v -> %+v", firstLease, secondLease)
	}
	_, err = fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: firstLease.JobID, LeaseOwner: "worker-one", FencingGeneration: firstLease.FencingGeneration, Text: "stale write", Extractor: "txt-v1", ExtractorVersion: "1"})
	assertDomainCode(t, err, "REVISION_CONFLICT")
	version, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: secondLease.JobID, LeaseOwner: "worker-two", FencingGeneration: secondLease.FencingGeneration, Text: "v1 knowledge", Extractor: "txt-v1", ExtractorVersion: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if version.Status != "pending_review" || version.Revision != 2 {
		t.Fatalf("extraction success version = %+v", version)
	}
	if _, err := fixture.service.Review(fixture.ctx, ReviewInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 1, Decision: ReviewApproved}); err == nil {
		t.Fatal("stale review revision was accepted")
	} else {
		assertDomainCode(t, err, "REVISION_CONFLICT")
	}
	if _, err := fixture.service.UpdateExtraction(fixture.ctx, UpdateExtractionInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 2, Text: "", Reason: "empty edit"}); err == nil {
		t.Fatal("empty extraction update was accepted")
	} else {
		assertDomainCode(t, err, "EXTRACTION_EMPTY")
	}
	if _, err := fixture.service.UpdateExtraction(fixture.ctx, UpdateExtractionInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 2, Text: strings.Repeat("x", int(DefaultMaxExtractionBytes)+1), Reason: "oversized edit"}); err == nil {
		t.Fatal("oversized extraction update was accepted")
	} else {
		assertDomainCode(t, err, "EXTRACTION_TOO_LARGE")
	}

	preview, err := fixture.service.ExtractionPreview(fixture.ctx, ExtractionPreviewInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID, Offset: 1, Limit: 4})
	if err != nil || preview.Text != "1 kn" || preview.TotalChars != len([]rune("v1 knowledge")) {
		t.Fatalf("preview = %+v err=%v", preview, err)
	}
	update, err := fixture.service.UpdateExtraction(fixture.ctx, UpdateExtractionInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-edit", TraceID: "trace-edit"}, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 2, Text: "manual corrected knowledge", Reason: "manual correction"})
	if err != nil {
		t.Fatal(err)
	}
	if update.Version.Status != "pending_review" || update.Version.Revision != 3 || update.PreviousSHA256 == nil {
		t.Fatalf("update = %+v", update)
	}

	changes, err := fixture.service.Review(fixture.ctx, ReviewInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-changes"}, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 3, Decision: ReviewChangesRequested, Notes: "clarify"})
	if err != nil {
		t.Fatal(err)
	}
	if changes.Version.Revision != 4 || changes.Version.Status != "pending_review" || changes.Version.ReviewedBy == nil || *changes.Version.ReviewedBy != fixture.actor.UserID {
		t.Fatalf("changes review = %+v", changes)
	}
	changesDoc, err := fixture.service.GetDocument(fixture.ctx, fixture.actor, created.Document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if changesDoc.LatestReviewDecision == nil || *changesDoc.LatestReviewDecision != ReviewChangesRequested {
		t.Fatalf("document latest review decision after changes request = %+v", changesDoc.LatestReviewDecision)
	}
	approved, err := fixture.service.Review(fixture.ctx, ReviewInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-approve"}, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 4, Decision: ReviewApproved, Notes: "self reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	if approved.Version.Status != "approved" || approved.Version.ApprovedAt == nil || approved.Version.Revision != 5 {
		t.Fatalf("approved review = %+v", approved)
	}
	if _, err := fixture.service.Publish(fixture.ctx, PublishInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 5, ValidFrom: datePtr(2026, 12, 2), ValidUntil: datePtr(2026, 12, 1)}); err == nil {
		t.Fatal("invalid validity window was accepted")
	} else {
		assertDomainCode(t, err, "INVALID_VALIDITY_WINDOW")
	}

	detailed, err := fixture.service.GetVersion(fixture.ctx, fixture.actor, created.Document.ID, created.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detailed.ExtractionMetadata.ContentSHA256 != sha256Hex([]byte("manual corrected knowledge")) || detailed.LastReview == nil || detailed.LastReview.Decision != ReviewApproved {
		t.Fatalf("version detail = %+v", detailed)
	}
	if detailed.ContentSHA256 == nil || *detailed.ContentSHA256 != sha256Hex([]byte("manual corrected knowledge")) {
		t.Fatalf("version summary content hash = %+v", detailed.ContentSHA256)
	}
	if detailed.VersionNotes == nil || *detailed.VersionNotes != "Initial policy draft" {
		t.Fatalf("version detail notes = %+v", detailed.VersionNotes)
	}
	if detailed.ReviewCount != 2 || len(detailed.Reviews) != 2 {
		t.Fatalf("review history count = %d rows=%d", detailed.ReviewCount, len(detailed.Reviews))
	}
	if detailed.Reviews[0].Decision != ReviewApproved || detailed.Reviews[1].Decision != ReviewChangesRequested {
		t.Fatalf("review history not newest first: %+v", detailed.Reviews)
	}
	if detailed.Reviews[0].ReviewerDisplayName != fixture.actor.DisplayName {
		t.Fatalf("review history reviewer = %q", detailed.Reviews[0].ReviewerDisplayName)
	}
	approvedDoc, err := fixture.service.GetDocument(fixture.ctx, fixture.actor, created.Document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if approvedDoc.LatestReviewDecision == nil || *approvedDoc.LatestReviewDecision != ReviewApproved {
		t.Fatalf("document detail latest review decision = %+v", approvedDoc.LatestReviewDecision)
	}
	published, err := fixture.service.Publish(fixture.ctx, PublishInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-publish"}, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: 5, ValidFrom: datePtr(2026, 1, 1), ValidUntil: datePtr(2026, 12, 31)})
	if err != nil {
		t.Fatal(err)
	}
	if published.Version.Status != "published" || published.PublishedVersion == nil || published.Version.Revision != 6 {
		t.Fatalf("published result = %+v", published)
	}
	var chunkCount int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_chunks WHERE version_id = ? AND embedding IS NULL`, created.Version.ID).Scan(&chunkCount).Error; err != nil || chunkCount == 0 {
		t.Fatalf("chunks=%d err=%v", chunkCount, err)
	}

	v2Input := CreateVersionInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-v2"}, DocumentID: created.Document.ID, IdempotencyKey: "version-two-key", UploadAttempt: 1, Filename: "v2.txt", DeclaredContentType: "text/plain", Size: int64(len("v2 pending")), Source: bytes.NewReader([]byte("v2 pending"))}
	v2, err := fixture.service.CreateVersion(fixture.ctx, v2Input)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Version.VersionNumber != 2 || v2.Document.Status != "published" {
		t.Fatalf("v2 create = %+v", v2)
	}
	if _, err := fixture.service.CreateVersion(fixture.ctx, CreateVersionInput{Actor: fixture.actor, DocumentID: created.Document.ID, IdempotencyKey: "parallel-v3", UploadAttempt: 1, Filename: "v3.txt", DeclaredContentType: "text/plain", Size: 3, Source: bytes.NewReader([]byte("v3!"))}); err == nil {
		t.Fatal("parallel workflow version was accepted")
	} else {
		assertDomainCode(t, err, "INVALID_STATE_TRANSITION")
	}
	leases, err = fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-three", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(leases) != 1 {
		t.Fatalf("v2 claim = %+v err=%v", leases, err)
	}
	v2Lease := leases[0]
	v2Version, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: v2Lease.JobID, LeaseOwner: v2Lease.LeaseOwner, FencingGeneration: v2Lease.FencingGeneration, Text: "v2 pending", Extractor: "txt-v1", ExtractorVersion: "1"})
	if err != nil {
		t.Fatal(err)
	}
	manualV2, err := fixture.service.UpdateExtraction(fixture.ctx, UpdateExtractionInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-v2-manual"}, DocumentID: created.Document.ID, VersionID: v2.Version.ID, ExpectedRevision: v2Version.Revision, Text: "v2 manually reviewed", Reason: "manual v2 correction"})
	if err != nil {
		t.Fatal(err)
	}
	v2Version = manualV2.Version
	page, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-list"}, LatestStatuses: []string{"pending_review"}, Limit: 10})
	if err != nil || len(page.Data) != 1 || page.Data[0].PublishedVersion == nil || page.Data[0].LatestVersionStatus != "pending_review" {
		t.Fatalf("pending page = %+v err=%v", page, err)
	}

	reprocess, err := fixture.service.Reprocess(fixture.ctx, ReprocessInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-reprocess"}, DocumentID: created.Document.ID, VersionID: v2.Version.ID, ExpectedRevision: v2Version.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if reprocess.Version.Status != "processing" || !reprocess.DiscardedManualEdit {
		t.Fatalf("reprocess = %+v", reprocess)
	}
	leases, err = fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-four", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
	if err != nil || len(leases) != 1 {
		t.Fatalf("reprocess claim = %+v err=%v", leases, err)
	}
	failLease := leases[0]
	if err := fixture.service.FailExtraction(fixture.ctx, ExtractFailureInput{JobID: failLease.JobID, LeaseOwner: failLease.LeaseOwner, FencingGeneration: failLease.FencingGeneration, FailureCode: FailureExtractCorrupt, Retryable: false}); err != nil {
		t.Fatal(err)
	}
	failedScope, err := fixture.store.LoadVersionScope(fixture.ctx, created.Document.ID, v2.Version.ID)
	if err != nil || failedScope.VersionStatus != "failed" {
		t.Fatalf("failed scope = %+v err=%v", failedScope, err)
	}
	failedPage, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "failed-list"}, LatestStatuses: []string{"failed"}, Limit: 10})
	if err != nil || len(failedPage.Data) != 1 || failedPage.Data[0].Status != "published" || failedPage.Data[0].LatestVersionStatus != "failed" || failedPage.Data[0].PublishedVersion == nil {
		t.Fatalf("failed page = %+v err=%v", failedPage, err)
	}
	history, err := fixture.service.ListVersions(fixture.ctx, ListVersionsInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "history"}, DocumentID: created.Document.ID, Limit: 10})
	if err != nil || len(history.Data) != 2 || history.Data[0].VersionNumber != 2 || history.Data[1].VersionNumber != 1 {
		t.Fatalf("history = %+v err=%v", history, err)
	}
	v3, err := fixture.service.CreateVersion(fixture.ctx, CreateVersionInput{Actor: fixture.actor, DocumentID: created.Document.ID, IdempotencyKey: "version-three-key", UploadAttempt: 1, Filename: "v3.txt", DeclaredContentType: "text/plain", Size: int64(len("v3 rejected")), Source: bytes.NewReader([]byte("v3 rejected"))})
	if err != nil {
		t.Fatal(err)
	}
	leases, err = fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-five", Limit: 1, LeaseFor: time.Minute})
	if err != nil || len(leases) != 1 {
		t.Fatalf("v3 claim = %+v err=%v", leases, err)
	}
	v3Version, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration, Text: "v3 rejected", Extractor: "txt-v1", ExtractorVersion: "1"})
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := fixture.service.Review(fixture.ctx, ReviewInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: v3.Version.ID, ExpectedRevision: v3Version.Revision, Decision: ReviewRejected, Notes: "policy mismatch"})
	if err != nil || rejected.Version.Status != "rejected" {
		t.Fatalf("rejected review = %+v err=%v", rejected, err)
	}
	if _, err := fixture.service.Publish(fixture.ctx, PublishInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: v3.Version.ID, ExpectedRevision: rejected.Version.Revision}); err == nil {
		t.Fatal("rejected version was published")
	} else {
		assertDomainCode(t, err, "INVALID_STATE_TRANSITION")
	}

	v4, err := fixture.service.CreateVersion(fixture.ctx, CreateVersionInput{Actor: fixture.actor, DocumentID: created.Document.ID, IdempotencyKey: "version-four-key", UploadAttempt: 1, Filename: "v4.txt", DeclaredContentType: "text/plain", Size: int64(len("v4 failed")), Source: bytes.NewReader([]byte("v4 failed"))})
	if err != nil {
		t.Fatal(err)
	}
	leases, err = fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-six", Limit: 1, LeaseFor: time.Minute})
	if err != nil || len(leases) != 1 {
		t.Fatalf("v4 claim = %+v err=%v", leases, err)
	}
	if err := fixture.service.FailExtraction(fixture.ctx, ExtractFailureInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration, FailureCode: FailureExtractCorrupt, Retryable: false}); err != nil {
		t.Fatal(err)
	}
	v4Failed, err := fixture.store.LoadVersionScope(fixture.ctx, created.Document.ID, v4.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	v4Reprocess, err := fixture.service.Reprocess(fixture.ctx, ReprocessInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: v4.Version.ID, ExpectedRevision: v4Failed.VersionRevision})
	if err != nil {
		t.Fatal(err)
	}
	if v4Reprocess.DiscardedManualEdit {
		t.Fatal("failed extraction without a manual edit was marked discarded")
	}
	var previousNull bool
	if err := fixture.client.DB.Raw(`SELECT previous_extraction_sha256 IS NULL FROM knowledge_document_versions WHERE id = ?`, v4.Version.ID).Scan(&previousNull).Error; err != nil || !previousNull {
		t.Fatalf("previous hash null=%t err=%v", previousNull, err)
	}
	var reviewCount int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_reviews`).Scan(&reviewCount).Error; err != nil || reviewCount != 3 {
		t.Fatalf("review rows=%d err=%v", reviewCount, err)
	}
	processingPage, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "processing-list"}, LatestStatuses: []string{"processing"}, Limit: 10})
	if err != nil || len(processingPage.Data) != 1 || processingPage.Data[0].Status != "published" || processingPage.Data[0].PublishedVersion == nil || processingPage.Data[0].LatestVersionStatus != "processing" {
		t.Fatalf("processing page = %+v err=%v", processingPage, err)
	}
	documentDetail, err := fixture.service.GetDocument(fixture.ctx, fixture.actor, created.Document.ID)
	if err != nil || documentDetail.LatestVersionStatus != "processing" || documentDetail.PublishedVersion == nil || documentDetail.Archive != nil {
		t.Fatalf("document detail = %+v err=%v", documentDetail, err)
	}

	archiveScope, err := fixture.store.LoadDocumentScope(fixture.ctx, created.Document.ID)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := fixture.service.Archive(fixture.ctx, ArchiveInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "req-archive"}, DocumentID: created.Document.ID, ExpectedRevision: archiveScope.Revision, Reason: "replace policy"})
	if err != nil {
		t.Fatal(err)
	}
	if archived.Document.Status != "archived" || len(archived.ArchivedVersionIDs) != 3 || len(archived.CancelledJobIDs) == 0 {
		t.Fatalf("archive result = %+v", archived)
	}
	source, err := fixture.service.Source(fixture.ctx, fixture.actor, created.Document.ID, created.Version.ID)
	if err != nil || source.ObjectKey != fixture.objectKeyForVersion(t, created.Version.ID) {
		t.Fatalf("archived source lookup = %+v err=%v", source, err)
	}

	badActor := fixture.otherActor
	if _, err := fixture.service.GetDocument(fixture.ctx, badActor, created.Document.ID); err == nil {
		t.Fatal("wrong-unit read was accepted")
	} else {
		assertDomainCode(t, err, "SCOPE_FORBIDDEN")
	}
	var auditActions int
	if err := fixture.client.DB.Raw(`SELECT count(DISTINCT action) FROM audit_logs WHERE resource_id IS NOT NULL`).Scan(&auditActions).Error; err != nil || auditActions < 6 {
		t.Fatalf("audit action count=%d err=%v", auditActions, err)
	}
	var auditReason, auditHash string
	if err := fixture.client.DB.Raw(`SELECT metadata->>'reason', metadata->>'content_sha256' FROM audit_logs WHERE action = 'knowledge.extraction.update' ORDER BY created_at LIMIT 1`).Row().Scan(&auditReason, &auditHash); err != nil || auditReason == "" || auditHash == "" {
		t.Fatalf("extraction audit reason=%q hash=%q err=%v", auditReason, auditHash, err)
	}
	var priorStateCount int
	if err := fixture.client.DB.Raw(`SELECT jsonb_array_length(metadata->'prior_version_states') FROM audit_logs WHERE action = 'knowledge.document.archive' ORDER BY created_at DESC LIMIT 1`).Scan(&priorStateCount).Error; err != nil || priorStateCount != 4 {
		t.Fatalf("archive prior states=%d err=%v", priorStateCount, err)
	}
}

func TestKnowledgePublishRollsBackAfterSupersedeFailure(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	documentID, v1ID, v2ID := uuid.New(), uuid.New(), uuid.New()
	if err := fixture.client.DB.Exec(`
		INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by)
		VALUES (?, 'Rollback policy', ?, 'general', 'published', ?)`, documentID, fixture.unitID, fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}
	v1Key := fmt.Sprintf("knowledge/%s/%s/v1/%s.txt", fixture.unitID, documentID, v1ID)
	v2Key := fmt.Sprintf("knowledge/%s/%s/v2/%s.txt", fixture.unitID, documentID, v2ID)
	if err := fixture.client.DB.Exec(`
		INSERT INTO knowledge_document_versions
			(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,
			 extraction,published_by,published_at,approved_at,valid_from)
		VALUES
			(?, ?, 1, 'published', ?, 'v1.txt', 'text/plain', ?, 'old material', ?, now(), now(), CURRENT_DATE),
			(?, ?, 2, 'approved', ?, 'v2.txt', 'text/plain', ?, 'new material', NULL, NULL, now(), CURRENT_DATE)`, v1ID, documentID, v1Key, fixture.actor.UserID, fixture.actor.UserID, v2ID, documentID, v2Key, fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_chunks (version_id,sequence,content) VALUES (?, 0, 'old material')`, v1ID).Error; err != nil {
		t.Fatal(err)
	}
	fixture.store.afterSupersede = func(*gorm.DB) error { return errors.New("forced after supersede") }
	_, err := fixture.service.Publish(fixture.ctx, PublishInput{Actor: fixture.actor, DocumentID: documentID, VersionID: v2ID, ExpectedRevision: 1})
	if err == nil {
		t.Fatal("forced publish failure was not returned")
	}
	var states []string
	if err := fixture.client.DB.Raw(`SELECT status FROM knowledge_document_versions WHERE document_id = ? ORDER BY version_number`, documentID).Scan(&states).Error; err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 || states[0] != "published" || states[1] != "approved" {
		t.Fatalf("rollback states = %v", states)
	}
	var v2Chunks int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_chunks WHERE version_id = ?`, v2ID).Scan(&v2Chunks).Error; err != nil || v2Chunks != 0 {
		t.Fatalf("v2 chunks after rollback=%d err=%v", v2Chunks, err)
	}
	fixture.store.afterSupersede = nil
	result, err := fixture.service.Publish(fixture.ctx, PublishInput{Actor: fixture.actor, DocumentID: documentID, VersionID: v2ID, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Version.Status != "published" {
		t.Fatalf("publish result = %+v", result)
	}
	if err := fixture.client.DB.Raw(`SELECT status FROM knowledge_document_versions WHERE document_id = ? ORDER BY version_number`, documentID).Scan(&states).Error; err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 || states[0] != "superseded" || states[1] != "published" {
		t.Fatalf("published states = %v", states)
	}
	var v1Chunks int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_chunks WHERE version_id = ?`, v1ID).Scan(&v1Chunks).Error; err != nil || v1Chunks != 1 {
		t.Fatalf("prior chunks=%d err=%v", v1Chunks, err)
	}
}

type failOnceObjectStore struct {
	ObjectStore
	fail bool
}

func (s *failOnceObjectStore) Put(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
	if s.fail {
		s.fail = false
		return newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", errors.New("forced temporary storage failure"))
	}
	return s.ObjectStore.Put(ctx, key, reader, size, contentType)
}

func TestKnowledgeIntakeLookupRetryAndMissingSource(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	manualReservation, err := fixture.store.ReserveIntake(fixture.ctx, IntakeReservationRequest{
		Actor: fixture.actor, Operation: OperationCreateDocument, EducationUnitID: fixture.unitID,
		ScopeKey: "global", IdempotencyKey: "in-progress-key", UploadAttempt: 1,
		RequestFingerprint: strings.Repeat("a", 64), FileSHA256: strings.Repeat("b", 64),
		Filename: "manual.txt",
	})
	if err != nil || manualReservation.ID == uuid.Nil {
		t.Fatalf("manual reservation = %+v err=%v", manualReservation, err)
	}
	manualLookup, err := fixture.store.LookupIntake(fixture.ctx, fixture.actor, OperationCreateDocument, nil, "in-progress-key", DefaultIntakePolicy())
	if err != nil || !manualLookup.Found || manualLookup.State == nil || *manualLookup.State != "in_progress" {
		t.Fatalf("in-progress lookup = %+v err=%v", manualLookup, err)
	}
	if _, err := fixture.store.ReserveIntake(fixture.ctx, IntakeReservationRequest{Actor: fixture.actor, Operation: OperationCreateDocument, EducationUnitID: fixture.unitID, ScopeKey: "global", IdempotencyKey: "in-progress-key", UploadAttempt: 1, RequestFingerprint: strings.Repeat("a", 64), FileSHA256: strings.Repeat("b", 64), Filename: "manual.txt"}); err == nil {
		t.Fatal("duplicate in-progress reservation was accepted")
	} else {
		assertDomainCode(t, err, "IDEMPOTENCY_IN_PROGRESS")
	}
	if err := fixture.client.DB.Exec(`UPDATE knowledge_intake_requests SET in_progress_until = now() - interval '1 second' WHERE id = ?`, manualReservation.ID).Error; err != nil {
		t.Fatal(err)
	}
	manualLookup, err = fixture.store.LookupIntake(fixture.ctx, fixture.actor, OperationCreateDocument, nil, "in-progress-key", DefaultIntakePolicy())
	if err != nil || manualLookup.Found || manualLookup.State != nil {
		t.Fatalf("expired lookup = %+v err=%v", manualLookup, err)
	}
	flaky := &failOnceObjectStore{ObjectStore: fixture.objects(), fail: true}
	service := NewIntakeService(fixture.store, flaky, DefaultIntakePolicy())
	input := fixture.documentInput("Retry policy", "general", "retry content")
	input.IdempotencyKey = "retry-key"
	if _, err := service.CreateDocument(fixture.ctx, input); err == nil {
		t.Fatal("forced storage failure was accepted")
	} else {
		assertDomainCode(t, err, "STORAGE_UNAVAILABLE")
	}
	lookup, err := service.LookupIntake(fixture.ctx, LookupIntakeInput{Actor: fixture.actor, Operation: OperationCreateDocument, IdempotencyKey: input.IdempotencyKey})
	if err != nil || lookup.Found || lookup.Attempts != 1 || lookup.State != nil {
		t.Fatalf("unmatched lookup = %+v err=%v", lookup, err)
	}
	changed := input
	changed.Source = bytes.NewReader([]byte("changed content"))
	changed.Size = int64(len("changed content"))
	if _, err := service.CreateDocument(fixture.ctx, changed); err == nil {
		t.Fatal("changed fingerprint after failed attempt was accepted")
	} else {
		assertDomainCode(t, err, "IDEMPOTENCY_KEY_REUSED")
	}
	retry := input
	retry.UploadAttempt = 2
	retry.Source = bytes.NewReader([]byte("retry content"))
	created, err := service.CreateDocument(fixture.ctx, retry)
	if err != nil {
		t.Fatal(err)
	}
	var documents int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_documents`).Scan(&documents).Error; err != nil || documents != 1 {
		t.Fatalf("documents=%d err=%v", documents, err)
	}
	lookup, err = service.LookupIntake(fixture.ctx, LookupIntakeInput{Actor: fixture.actor, Operation: OperationCreateDocument, IdempotencyKey: "retry-key"})
	if err != nil || !lookup.Found || lookup.State == nil || *lookup.State != "completed" || lookup.Result == nil || lookup.Result.Document.ID != created.Document.ID {
		t.Fatalf("completed lookup = %+v err=%v", lookup, err)
	}
	if err := fixture.objects().Delete(fixture.ctx, fixture.objectKeyForVersion(t, created.Version.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Source(fixture.ctx, fixture.actor, created.Document.ID, created.Version.ID); err == nil {
		t.Fatal("missing source object was accepted")
	} else {
		assertDomainCode(t, err, "SOURCE_OBJECT_NOT_FOUND")
	}
	if err := fixture.client.DB.Exec(`CREATE FUNCTION reject_k3_audit() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'forced audit failure'; END; $$ LANGUAGE plpgsql`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`CREATE TRIGGER reject_k3_audit_insert BEFORE INSERT ON audit_logs FOR EACH ROW EXECUTE FUNCTION reject_k3_audit()`).Error; err != nil {
		t.Fatal(err)
	}
	ambiguous := fixture.documentInput("Orphan resume", "general", "orphan source")
	ambiguous.IdempotencyKey = "orphan-resume-key"
	if _, err := service.CreateDocument(fixture.ctx, ambiguous); err == nil {
		t.Fatal("forced finalize failure was accepted")
	}
	if err := fixture.client.DB.Exec(`DROP TRIGGER reject_k3_audit_insert ON audit_logs`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`DROP FUNCTION reject_k3_audit()`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.DB.Exec(`UPDATE knowledge_intake_requests SET in_progress_until = now() - interval '1 second' WHERE idempotency_key = 'orphan-resume-key'`).Error; err != nil {
		t.Fatal(err)
	}
	lookup, err = service.LookupIntake(fixture.ctx, LookupIntakeInput{Actor: fixture.actor, Operation: OperationCreateDocument, IdempotencyKey: "orphan-resume-key"})
	if err != nil || lookup.Found {
		t.Fatalf("orphan lookup = %+v err=%v", lookup, err)
	}
	ambiguous.UploadAttempt = 2
	ambiguous.Source = bytes.NewReader([]byte("orphan source"))
	resumed, err := service.CreateDocument(fixture.ctx, ambiguous)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Version.ID == uuid.Nil {
		t.Fatal("orphan object retry did not finalize the planned identity")
	}
	exhausted := fixture.documentInput("Attempt cap", "general", "attempt cap")
	exhausted.IdempotencyKey = "attempt-four-key"
	exhausted.UploadAttempt = 4
	if _, err := service.CreateDocument(fixture.ctx, exhausted); err == nil {
		t.Fatal("attempt four was accepted")
	} else {
		assertDomainCode(t, err, "INVALID_UPLOAD_ATTEMPT")
	}
}

func TestKnowledgeArchiveEveryLifecycleState(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	documentID := uuid.New()
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by) VALUES (?, 'Archive matrix', ?, 'general', 'published', ?)`, documentID, fixture.unitID, fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}
	statuses := []string{"processing", "pending_review", "approved", "failed", "published", "rejected", "superseded", "archived"}
	versionIDs := make([]uuid.UUID, len(statuses))
	for index, status := range statuses {
		versionIDs[index] = uuid.New()
		key := fmt.Sprintf("knowledge/%s/%s/v%d/%s.txt", fixture.unitID, documentID, index+1, versionIDs[index])
		publishedBy, publishedAt, approvedAt := any(nil), any(nil), any(nil)
		if status == "published" {
			publishedBy, publishedAt, approvedAt = fixture.actor.UserID, time.Now().UTC(), time.Now().UTC()
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_document_versions
				(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,
				 extraction,published_by,published_at,approved_at)
			VALUES (?, ?, ?, ?, ?, ?, 'text/plain', ?, ?, ?, ?, ?)`, versionIDs[index], documentID, index+1, status, key, status+".txt", fixture.actor.UserID, status, publishedBy, publishedAt, approvedAt).Error; err != nil {
			t.Fatal(err)
		}
		if status == "processing" || status == "pending_review" || status == "approved" {
			if err := fixture.client.DB.Exec(`INSERT INTO knowledge_ingestion_jobs (version_id, job_kind, state) VALUES (?, 'extract', 'queued')`, versionIDs[index]).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	scope, err := fixture.store.LoadDocumentScope(fixture.ctx, documentID)
	if err != nil {
		t.Fatal(err)
	}
	result, err := fixture.service.Archive(fixture.ctx, ArchiveInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "archive-matrix"}, DocumentID: documentID, ExpectedRevision: scope.Revision, Reason: "retention matrix"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Document.Status != "archived" || len(result.ArchivedVersionIDs) != 5 || len(result.CancelledJobIDs) != 3 {
		t.Fatalf("archive matrix result = %+v", result)
	}
	var rows []struct {
		VersionNumber int
		Status        string
		Fenced        *int64
	}
	if err := fixture.client.DB.Raw(`SELECT versions.version_number, versions.status, jobs.fencing_generation AS fenced FROM knowledge_document_versions AS versions LEFT JOIN knowledge_ingestion_jobs AS jobs ON jobs.version_id = versions.id WHERE versions.document_id = ? ORDER BY versions.version_number`, documentID).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	wantStatuses := []string{"archived", "archived", "archived", "archived", "archived", "rejected", "superseded", "archived"}
	for index, row := range rows {
		if row.Status != wantStatuses[index] {
			t.Fatalf("version %d status = %s, want %s", index+1, row.Status, wantStatuses[index])
		}
		if index < 3 && (row.Fenced == nil || *row.Fenced != 2) {
			t.Fatalf("version %d cancelled job fence = %v, want 2", index+1, row.Fenced)
		}
	}
	var activeJobs int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs WHERE version_id IN ? AND state IN ('queued','leased')`, versionIDs).Scan(&activeJobs).Error; err != nil || activeJobs != 0 {
		t.Fatalf("active jobs=%d err=%v", activeJobs, err)
	}
	var sources int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_document_versions WHERE document_id = ? AND source_object_key IS NOT NULL`, documentID).Scan(&sources).Error; err != nil || sources != len(statuses) {
		t.Fatalf("retained sources=%d err=%v", sources, err)
	}
}

func TestKnowledgeListDocumentFilters(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	insertDocument := func(title, category, documentStatus, versionStatus string) (uuid.UUID, uuid.UUID) {
		t.Helper()
		documentID, versionID := uuid.New(), uuid.New()
		key := fmt.Sprintf("knowledge/%s/%s/v1/%s.txt", fixture.unitID, documentID, versionID)
		var publishedBy any
		var publishedAt, approvedAt any
		if versionStatus == "published" {
			publishedBy = fixture.actor.UserID
			publishedAt, approvedAt = time.Now().UTC(), time.Now().UTC()
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by)
			VALUES (?, ?, ?, ?, ?, ?)`, documentID, title, fixture.unitID, category, documentStatus, fixture.actor.UserID).Error; err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_document_versions
				(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,
				 extraction,published_by,published_at,approved_at)
			VALUES (?, ?, 1, ?, ?, 'source.txt', 'text/plain', ?, 'seeded', ?, ?, ?)`,
			versionID, documentID, versionStatus, key, fixture.actor.UserID, publishedBy, publishedAt, approvedAt).Error; err != nil {
			t.Fatal(err)
		}
		return documentID, versionID
	}

	publishedID, _ := insertDocument("Alpha policy handbook", "alpha", "published", "published")
	insertDocument("Alpha pending rule", "alpha", "processing", "pending_review")
	staleID, failedVersionID := insertDocument("Alpha stale policy", "alpha", "processing", "failed")
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_ingestion_jobs (version_id, state, last_error_code) VALUES (?, 'failed', 'EXTRACT_CORRUPT')`, failedVersionID).Error; err != nil {
		t.Fatal(err)
	}
	insertDocument("Beta policy handbook", "beta", "processing", "failed")
	otherDocumentID := uuid.New()
	if err := fixture.unitInsertOtherDocument(t, otherDocumentID); err != nil {
		t.Fatal(err)
	}

	list := func(input ListDocumentsInput) DocumentPage {
		t.Helper()
		input.Actor = fixture.actor
		input.Request = RequestMeta{RequestID: "filter-list"}
		if input.Limit == 0 {
			input.Limit = 20
		}
		page, err := fixture.service.ListDocuments(fixture.ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	alpha := list(ListDocumentsInput{Category: "alpha"})
	if alpha.Meta.Pagination.Total != 3 || len(alpha.Data) != 3 {
		t.Fatalf("alpha total=%d len=%d", alpha.Meta.Pagination.Total, len(alpha.Data))
	}
	published := true
	withPublished := list(ListDocumentsInput{HasPublishedVersion: &published})
	if withPublished.Meta.Pagination.Total != 1 || len(withPublished.Data) != 1 || withPublished.Data[0].ID != publishedID {
		t.Fatalf("published filter = %+v", withPublished)
	}
	unpublished := false
	withoutPublished := list(ListDocumentsInput{HasPublishedVersion: &unpublished})
	if withoutPublished.Meta.Pagination.Total != 3 {
		t.Fatalf("unpublished total=%d", withoutPublished.Meta.Pagination.Total)
	}
	explicitUnit := list(ListDocumentsInput{EducationUnitID: &fixture.unitID})
	if explicitUnit.Meta.Pagination.Total != 4 {
		t.Fatalf("explicit unit total=%d", explicitUnit.Meta.Pagination.Total)
	}
	otherUnitID := fixture.otherActor.Assignments[0].Scope.EducationUnitIDs[0]
	if _, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, EducationUnitID: &otherUnitID, Limit: 20}); err == nil {
		t.Fatal("out-of-scope unit filter was accepted")
	} else {
		assertDomainCode(t, err, "SCOPE_FORBIDDEN")
	}

	combined := list(ListDocumentsInput{Category: "alpha", HasPublishedVersion: &unpublished, LatestStatuses: []string{"failed"}, Query: "policy", JobAttention: true, Limit: 1})
	if combined.Meta.Pagination.Total != 1 || len(combined.Data) != 1 || combined.Data[0].ID != staleID || combined.Data[0].PublishedVersion != nil {
		t.Fatalf("combined filter total=%d data=%+v", combined.Meta.Pagination.Total, combined.Data)
	}
	paged := list(ListDocumentsInput{Category: "alpha", Limit: 2, Offset: 2})
	if paged.Meta.Pagination.Total != 3 || len(paged.Data) != 1 {
		t.Fatalf("paged total=%d len=%d", paged.Meta.Pagination.Total, len(paged.Data))
	}
	if _, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, Category: strings.Repeat("😀", 101), Limit: 20}); err == nil {
		t.Fatal("101-rune category filter was accepted")
	} else {
		assertDomainCode(t, err, "INVALID_REQUEST")
	}
}

func TestKnowledgeListDocumentReviewDecisionFilter(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	now := time.Now().UTC()
	insertDocument := func(actor access.Principal, unitID uuid.UUID, title, documentStatus, versionStatus string) (uuid.UUID, uuid.UUID) {
		t.Helper()
		documentID, versionID := uuid.New(), uuid.New()
		key := fmt.Sprintf("knowledge/%s/%s/v1/%s.txt", unitID, documentID, versionID)
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by)
			VALUES (?, ?, ?, 'policy', ?, ?)`, documentID, title, unitID, documentStatus, actor.UserID).Error; err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_document_versions
				(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,extraction)
			VALUES (?, ?, 1, ?, ?, 'source.txt', 'text/plain', ?, 'seeded')`,
			versionID, documentID, versionStatus, key, actor.UserID).Error; err != nil {
			t.Fatal(err)
		}
		return documentID, versionID
	}
	insertReview := func(actor access.Principal, versionID uuid.UUID, decision string, createdAt time.Time) {
		t.Helper()
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_reviews (id,version_id,reviewer_id,decision,notes,created_at)
			VALUES (?, ?, ?, ?, '', ?)`, uuid.New(), versionID, actor.UserID, decision, createdAt).Error; err != nil {
			t.Fatal(err)
		}
	}

	nullID, _ := insertDocument(fixture.actor, fixture.unitID, "Never reviewed", "pending_review", "pending_review")
	changesID, changesVersionID := insertDocument(fixture.actor, fixture.unitID, "Changes correction", "pending_review", "pending_review")
	insertReview(fixture.actor, changesVersionID, "approved", now.Add(-2*time.Hour))
	insertReview(fixture.actor, changesVersionID, "changes_requested", now.Add(-time.Hour))
	changesTwoID, changesTwoVersionID := insertDocument(fixture.actor, fixture.unitID, "Changes correction two", "pending_review", "pending_review")
	insertReview(fixture.actor, changesTwoVersionID, "changes_requested", now.Add(-time.Hour))
	changesThreeID, changesThreeVersionID := insertDocument(fixture.actor, fixture.unitID, "Changes correction three", "pending_review", "pending_review")
	insertReview(fixture.actor, changesThreeVersionID, "changes_requested", now.Add(-time.Hour))
	approvedID, approvedVersionID := insertDocument(fixture.actor, fixture.unitID, "Approved policy", "approved", "approved")
	insertReview(fixture.actor, approvedVersionID, "approved", now.Add(-time.Hour))
	rejectedID, rejectedVersionID := insertDocument(fixture.actor, fixture.unitID, "Rejected policy", "rejected", "rejected")
	insertReview(fixture.actor, rejectedVersionID, "rejected", now.Add(-time.Hour))
	approvedAfterChangesID, approvedAfterChangesVersionID := insertDocument(fixture.actor, fixture.unitID, "Approved after changes", "approved", "approved")
	insertReview(fixture.actor, approvedAfterChangesVersionID, "changes_requested", now.Add(-2*time.Hour))
	insertReview(fixture.actor, approvedAfterChangesVersionID, "approved", now.Add(-time.Hour))
	changesNonPendingID, changesNonPendingVersionID := insertDocument(fixture.actor, fixture.unitID, "Changes while approved", "approved", "approved")
	insertReview(fixture.actor, changesNonPendingVersionID, "changes_requested", now.Add(-time.Hour))

	oldReviewID, oldReviewVersionID := insertDocument(fixture.actor, fixture.unitID, "Old version reviewed", "pending_review", "superseded")
	insertReview(fixture.actor, oldReviewVersionID, "changes_requested", now.Add(-time.Hour))
	newVersionID := uuid.New()
	if err := fixture.client.DB.Exec(`
		INSERT INTO knowledge_document_versions
			(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,extraction)
		VALUES (?, ?, 2, 'pending_review', ?, 'source.txt', 'text/plain', ?, 'seeded')`,
		newVersionID, oldReviewID, fmt.Sprintf("knowledge/%s/%s/v2/%s.txt", fixture.unitID, oldReviewID, newVersionID), fixture.actor.UserID).Error; err != nil {
		t.Fatal(err)
	}

	otherUnitID := fixture.otherActor.Assignments[0].Scope.EducationUnitIDs[0]
	otherID, otherVersionID := insertDocument(fixture.otherActor, otherUnitID, "Other unit changes", "pending_review", "pending_review")
	insertReview(fixture.otherActor, otherVersionID, "changes_requested", now.Add(-time.Hour))

	list := func(actor access.Principal, input ListDocumentsInput) DocumentPage {
		t.Helper()
		input.Actor = actor
		input.Request = RequestMeta{RequestID: "decision-filter-list"}
		if input.Limit == 0 {
			input.Limit = 20
		}
		page, err := fixture.service.ListDocuments(fixture.ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	idsOf := func(page DocumentPage) map[uuid.UUID]bool {
		ids := make(map[uuid.UUID]bool, len(page.Data))
		for _, item := range page.Data {
			ids[item.ID] = true
		}
		return ids
	}

	all := list(fixture.actor, ListDocumentsInput{})
	if all.Meta.Pagination.Total != 9 || len(all.Data) != 9 {
		t.Fatalf("unfiltered total=%d len=%d", all.Meta.Pagination.Total, len(all.Data))
	}
	nullFound := false
	for _, item := range all.Data {
		if item.ID == nullID {
			nullFound = true
			if item.LatestReviewDecision != nil {
				t.Fatalf("null decision document = %+v", item.LatestReviewDecision)
			}
		}
	}
	if !nullFound {
		t.Fatal("null decision document was not listed without filter")
	}

	changes := list(fixture.actor, ListDocumentsInput{LatestReviewDecision: "changes_requested"})
	if changes.Meta.Pagination.Total != 4 || len(changes.Data) != 4 {
		t.Fatalf("changes_requested total=%d len=%d", changes.Meta.Pagination.Total, len(changes.Data))
	}
	changesIDs := idsOf(changes)
	for _, want := range []uuid.UUID{changesID, changesTwoID, changesThreeID, changesNonPendingID} {
		if !changesIDs[want] {
			t.Fatalf("changes_requested missing %s: %v", want, changesIDs)
		}
	}
	for _, unwanted := range []uuid.UUID{nullID, approvedID, rejectedID, approvedAfterChangesID, oldReviewID, otherID} {
		if changesIDs[unwanted] {
			t.Fatalf("changes_requested included %s", unwanted)
		}
	}
	for _, item := range changes.Data {
		if item.LatestReviewDecision == nil || *item.LatestReviewDecision != ReviewChangesRequested {
			t.Fatalf("changes_requested item = %+v", item.LatestReviewDecision)
		}
	}

	approved := list(fixture.actor, ListDocumentsInput{LatestReviewDecision: "approved"})
	if approved.Meta.Pagination.Total != 2 || len(approved.Data) != 2 {
		t.Fatalf("approved total=%d len=%d", approved.Meta.Pagination.Total, len(approved.Data))
	}
	approvedIDs := idsOf(approved)
	if !approvedIDs[approvedID] || !approvedIDs[approvedAfterChangesID] {
		t.Fatalf("approved ids = %v", approvedIDs)
	}
	rejected := list(fixture.actor, ListDocumentsInput{LatestReviewDecision: "rejected"})
	if rejected.Meta.Pagination.Total != 1 || len(rejected.Data) != 1 || rejected.Data[0].ID != rejectedID {
		t.Fatalf("rejected page = %+v", rejected)
	}

	combined := list(fixture.actor, ListDocumentsInput{LatestStatuses: []string{"pending_review"}, LatestReviewDecision: "changes_requested"})
	if combined.Meta.Pagination.Total != 3 || len(combined.Data) != 3 {
		t.Fatalf("combined total=%d len=%d", combined.Meta.Pagination.Total, len(combined.Data))
	}
	combinedIDs := idsOf(combined)
	if combinedIDs[changesNonPendingID] || !combinedIDs[changesID] || !combinedIDs[changesTwoID] || !combinedIDs[changesThreeID] {
		t.Fatalf("combined ids = %v", combinedIDs)
	}
	for _, item := range combined.Data {
		if item.LatestVersionStatus != "pending_review" || item.LatestReviewDecision == nil || *item.LatestReviewDecision != ReviewChangesRequested {
			t.Fatalf("combined item = %+v", item)
		}
	}

	pageOne := list(fixture.actor, ListDocumentsInput{LatestReviewDecision: "changes_requested", Limit: 2, Offset: 0})
	pageTwo := list(fixture.actor, ListDocumentsInput{LatestReviewDecision: "changes_requested", Limit: 2, Offset: 2})
	if pageOne.Meta.Pagination.Total != 4 || len(pageOne.Data) != 2 || pageTwo.Meta.Pagination.Total != 4 || len(pageTwo.Data) != 2 {
		t.Fatalf("pagination page1=%+v page2=%+v", pageOne.Meta.Pagination, pageTwo.Meta.Pagination)
	}
	seen := idsOf(pageOne)
	for id := range idsOf(pageTwo) {
		if seen[id] {
			t.Fatalf("duplicate id %s across pages", id)
		}
		seen[id] = true
	}
	if len(seen) != 4 {
		t.Fatalf("paged ids = %v", seen)
	}
	combinedPage := list(fixture.actor, ListDocumentsInput{LatestStatuses: []string{"pending_review"}, LatestReviewDecision: "changes_requested", Limit: 2, Offset: 2})
	if combinedPage.Meta.Pagination.Total != 3 || len(combinedPage.Data) != 1 {
		t.Fatalf("combined pagination = %+v len=%d", combinedPage.Meta.Pagination, len(combinedPage.Data))
	}

	otherPage := list(fixture.otherActor, ListDocumentsInput{LatestReviewDecision: "changes_requested"})
	if otherPage.Meta.Pagination.Total != 1 || len(otherPage.Data) != 1 || otherPage.Data[0].ID != otherID {
		t.Fatalf("other actor page = %+v", otherPage)
	}
	if _, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, LatestReviewDecision: "changes_requested", EducationUnitID: &otherUnitID, Limit: 20}); err == nil {
		t.Fatal("out-of-scope unit filter with decision was accepted")
	} else {
		assertDomainCode(t, err, "SCOPE_FORBIDDEN")
	}
}

func (f *k3Fixture) unitInsertOtherDocument(t *testing.T, documentID uuid.UUID) error {
	t.Helper()
	otherUnitID := f.otherActor.Assignments[0].Scope.EducationUnitIDs[0]
	versionID := uuid.New()
	key := fmt.Sprintf("knowledge/%s/%s/v1/%s.txt", otherUnitID, documentID, versionID)
	if err := f.client.DB.Exec(`
		INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by)
		VALUES (?, 'Other unit alpha policy', ?, 'alpha', 'published', ?)`, documentID, otherUnitID, f.otherActor.UserID).Error; err != nil {
		return err
	}
	return f.client.DB.Exec(`
		INSERT INTO knowledge_document_versions
			(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,
			 extraction,published_by,published_at,approved_at)
		VALUES (?, ?, 1, 'published', ?, 'source.txt', 'text/plain', ?, 'seeded', ?, now(), now())`,
		versionID, documentID, key, f.otherActor.UserID, f.otherActor.UserID).Error
}

func TestKnowledgeIntakeNullableSizeSourceFallback(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	created, err := fixture.service.CreateDocument(fixture.ctx, fixture.documentInput("Nullable size source", "general", "source fallback"))
	if err != nil {
		t.Fatal(err)
	}
	key := fixture.objectKeyForVersion(t, created.Version.ID)
	stat, err := fixture.objects().Stat(fixture.ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	insertLegacyVersion := func(title string, sizeBytes any) (uuid.UUID, uuid.UUID) {
		t.Helper()
		documentID, versionID := uuid.New(), uuid.New()
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_documents (id,title,education_unit_id,category,status,created_by)
			VALUES (?, ?, ?, 'general', 'processing', ?)`, documentID, title, fixture.unitID, fixture.actor.UserID).Error; err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.DB.Exec(`
			INSERT INTO knowledge_document_versions
				(id,document_id,version_number,status,source_object_key,original_filename,mime_type,created_by,size_bytes)
			VALUES (?, ?, 1, 'processing', ?, 'legacy.txt', 'text/plain', ?, ?)`, versionID, documentID, key, fixture.actor.UserID, sizeBytes).Error; err != nil {
			t.Fatal(err)
		}
		return documentID, versionID
	}
	nullDocumentID, nullVersionID := insertLegacyVersion("Migrated null size", nil)
	source, err := fixture.service.Source(fixture.ctx, fixture.actor, nullDocumentID, nullVersionID)
	if err != nil {
		t.Fatal(err)
	}
	if source.SizeBytes == nil || *source.SizeBytes != stat.Size || *source.SizeBytes != int64(len("source fallback")) {
		t.Fatalf("fallback size = %v stat=%d", source.SizeBytes, stat.Size)
	}
	mismatchDocumentID, mismatchVersionID := insertLegacyVersion("Stored mismatch", stat.Size+1)
	if _, err := fixture.service.Source(fixture.ctx, fixture.actor, mismatchDocumentID, mismatchVersionID); err == nil {
		t.Fatal("stored size mismatch was accepted")
	} else {
		assertDomainCode(t, err, "STORAGE_INTEGRITY_ERROR")
	}
	if err := fixture.objects().Delete(fixture.ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.Source(fixture.ctx, fixture.actor, nullDocumentID, nullVersionID); err == nil {
		t.Fatal("nullable metadata accepted missing source object")
	} else {
		assertDomainCode(t, err, "SOURCE_OBJECT_NOT_FOUND")
	}
}

func TestKnowledgeIntakeCompletionPreservesReprocessTransitionMetadata(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	for _, testCase := range []struct {
		name        string
		manualFirst bool
	}{
		{name: "manual edit discarded", manualFirst: true},
		{name: "non-manual reprocess", manualFirst: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newK3Fixture(t, databaseURL)
			created, err := fixture.service.CreateDocument(fixture.ctx, fixture.documentInput("Transition metadata", "general", "initial extraction"))
			if err != nil {
				t.Fatal(err)
			}
			leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "metadata-worker", Limit: 1, LeaseFor: time.Minute})
			if err != nil || len(leases) != 1 {
				t.Fatalf("initial claim = %+v err=%v", leases, err)
			}
			completed, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration, Text: "initial extraction", Extractor: "txt-v1", ExtractorVersion: "1"})
			if err != nil {
				t.Fatal(err)
			}
			revision := completed.Revision
			if testCase.manualFirst {
				updated, err := fixture.service.UpdateExtraction(fixture.ctx, UpdateExtractionInput{Actor: fixture.actor, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: revision, Text: "manual extraction", Reason: "manual correction"})
				if err != nil {
					t.Fatal(err)
				}
				revision = updated.Version.Revision
				before, err := fixture.service.GetVersion(fixture.ctx, fixture.actor, created.Document.ID, created.Version.ID)
				if err != nil {
					t.Fatal(err)
				}
				if before.ExtractionMetadata.ManualEditedBy == nil || before.ExtractionMetadata.ManualEditedAt == nil {
					t.Fatalf("manual edit metadata missing before reprocess: %+v", before.ExtractionMetadata)
				}
			}
			reprocess, err := fixture.service.Reprocess(fixture.ctx, ReprocessInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "metadata-reprocess"}, DocumentID: created.Document.ID, VersionID: created.Version.ID, ExpectedRevision: revision})
			if err != nil {
				t.Fatal(err)
			}
			if reprocess.DiscardedManualEdit != testCase.manualFirst || reprocess.Job.ID == uuid.Nil {
				t.Fatalf("reprocess = %+v", reprocess)
			}
			leases, err = fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "metadata-worker", Limit: 1, LeaseFor: time.Minute})
			if err != nil || len(leases) != 1 {
				t.Fatalf("reprocess claim = %+v err=%v", leases, err)
			}
			if _, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration, Text: "reprocessed extraction", Extractor: "txt-v1", ExtractorVersion: "1"}); err != nil {
				t.Fatal(err)
			}
			detail, err := fixture.service.GetVersion(fixture.ctx, fixture.actor, created.Document.ID, created.Version.ID)
			if err != nil {
				t.Fatal(err)
			}
			metadata := detail.ExtractionMetadata
			if metadata.LatestExtractionTransitionReason == nil || *metadata.LatestExtractionTransitionReason != "reprocess" {
				t.Fatalf("transition reason lost: %+v", metadata.LatestExtractionTransitionReason)
			}
			if metadata.DiscardedManualEdit != testCase.manualFirst {
				t.Fatalf("discarded manual edit = %t want %t", metadata.DiscardedManualEdit, testCase.manualFirst)
			}
			if metadata.ManualEditedBy != nil || metadata.ManualEditedAt != nil {
				t.Fatalf("stale manual editor metadata survived completion: %+v", metadata)
			}
			if detail.ExtractionMetadata.ContentSHA256 != sha256Hex([]byte("reprocessed extraction")) || detail.Status != "pending_review" {
				t.Fatalf("completed detail = %+v", detail)
			}
		})
	}
}

func TestKnowledgeArchiveWorkerLeaseConcurrencyNoDeadlock(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	for _, testCase := range []struct {
		name   string
		action string
	}{
		{name: "archive versus complete", action: "complete"},
		{name: "archive versus fail", action: "fail"},
		{name: "archive versus release", action: "release"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newK3Fixture(t, databaseURL)
			created, err := fixture.service.CreateDocument(fixture.ctx, fixture.documentInput("Archive race", "general", "race extraction"))
			if err != nil {
				t.Fatal(err)
			}
			leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "race-worker", Limit: 1, LeaseFor: time.Minute})
			if err != nil || len(leases) != 1 {
				t.Fatalf("claim = %+v err=%v", leases, err)
			}
			lease := leases[0]
			workerClient := openK3SchemaClient(t, databaseURL, fixture.schema)
			workerService := NewIntakeService(NewPostgresIntakeRepository(workerClient.DB), fixture.objects(), DefaultIntakePolicy())

			archiveLocked := make(chan struct{})
			proceedArchive := make(chan struct{})
			fixture.store.afterArchiveDocumentLock = func(*gorm.DB) error {
				close(archiveLocked)
				select {
				case <-proceedArchive:
					return nil
				case <-time.After(2 * time.Second):
					return errors.New("archive hook timed out")
				}
			}
			archiveDone := make(chan error, 1)
			go func() {
				_, err := fixture.service.Archive(fixture.ctx, ArchiveInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "race-archive"}, DocumentID: created.Document.ID, ExpectedRevision: 1, Reason: "archive during worker write"})
				archiveDone <- err
			}()
			select {
			case <-archiveLocked:
			case <-time.After(2 * time.Second):
				t.Fatal("archive never reached post-lock hook")
			}

			workerCtx, cancel := context.WithTimeout(fixture.ctx, 5*time.Second)
			defer cancel()
			workerDone := make(chan error, 1)
			go func() {
				switch testCase.action {
				case "fail":
					workerDone <- workerService.FailExtraction(workerCtx, ExtractFailureInput{JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, FailureCode: FailureInternal, Retryable: true, Request: RequestMeta{RequestID: "race-fail"}})
				case "release":
					workerDone <- workerService.ReleaseExtraction(workerCtx, ExtractReleaseInput{JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, Request: RequestMeta{RequestID: "race-release"}})
				default:
					_, err := workerService.CompleteExtraction(workerCtx, ExtractSuccessInput{JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, Text: "late write", Extractor: "txt-v1", ExtractorVersion: "1", Request: RequestMeta{RequestID: "race-complete"}})
					workerDone <- err
				}
			}()
			time.Sleep(200 * time.Millisecond)
			close(proceedArchive)

			select {
			case err := <-archiveDone:
				if err != nil {
					t.Fatalf("archive failed: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("archive deadlocked or timed out")
			}
			select {
			case err := <-workerDone:
				if err == nil {
					t.Fatal("worker write succeeded after archive")
				}
				assertDomainCode(t, err, "REVISION_CONFLICT")
			case <-time.After(5 * time.Second):
				t.Fatal("worker deadlocked or timed out")
			}

			var row struct {
				DocumentStatus string
				VersionStatus  string
				Extraction     *string
				JobState       string
				Attempts       int
			}
			if err := fixture.client.DB.Raw(`
				SELECT documents.status AS document_status, versions.status AS version_status,
					versions.extraction, jobs.state AS job_state, jobs.attempts
				FROM knowledge_documents AS documents
				JOIN knowledge_document_versions AS versions ON versions.document_id = documents.id
				JOIN knowledge_ingestion_jobs AS jobs ON jobs.version_id = versions.id
				WHERE documents.id = ? AND versions.id = ? AND jobs.id = ?`, created.Document.ID, created.Version.ID, lease.JobID).Scan(&row).Error; err != nil {
				t.Fatal(err)
			}
			if row.DocumentStatus != "archived" || row.VersionStatus != "archived" || row.JobState != "cancelled" || row.Attempts != 1 || row.Extraction != nil {
				t.Fatalf("post-race state = %+v extraction=%v", row, row.Extraction)
			}
		})
	}
}

func openK3SchemaClient(t *testing.T, databaseURL, schema string) *database.Client {
	t.Helper()
	ctx := context.Background()
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	client.SQL.SetMaxOpenConns(1)
	client.SQL.SetMaxIdleConns(1)
	if _, err := client.SQL.ExecContext(ctx, "SET search_path TO "+schema+", public"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func newK3Fixture(t *testing.T, databaseURL string) *k3Fixture {
	t.Helper()
	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("k3_intake_%d", time.Now().UnixNano())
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
	userA, userB, unitA, unitB := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := client.DB.Exec(`INSERT INTO users (id,email,display_name) VALUES (?, ?, ?), (?, ?, ?)`, userA, userA.String()+"@test", "Uploader A", userB, userB.String()+"@test", "Uploader B").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Unit A', ?), (?, ?, 'Unit B', ?)`, unitA, "A-"+unitA.String()[:8], "unit-a-"+unitA.String(), unitB, "B-"+unitB.String()[:8], "unit-b-"+unitB.String()).Error; err != nil {
		t.Fatal(err)
	}
	actor := access.Principal{UserID: userA, DisplayName: "Uploader A", OrganizationID: uuid.MustParse("10000000-0000-0000-0000-000000000001"), Assignments: []access.Assignment{{ID: uuid.New(), Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}}, Permissions: []string{PermissionRead, PermissionCreate, PermissionReview, PermissionPublish}}}}
	other := access.Principal{UserID: userB, DisplayName: "Uploader B", OrganizationID: actor.OrganizationID, Assignments: []access.Assignment{{ID: uuid.New(), Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitB}}, Permissions: []string{PermissionRead, PermissionCreate, PermissionReview, PermissionPublish}}}}
	objects, err := NewFSObjectStore(filepath.Join(t.TempDir(), "objects"))
	if err != nil {
		t.Fatal(err)
	}
	store := NewPostgresIntakeRepository(client.DB)
	service := NewIntakeService(store, objects, DefaultIntakePolicy())
	return &k3Fixture{ctx: ctx, schema: schema, admin: admin, client: client, store: store, service: service, actor: actor, otherActor: other, unitID: unitA}
}

func (f *k3Fixture) documentInput(title, category, text string) CreateDocumentInput {
	return CreateDocumentInput{Actor: f.actor, Request: RequestMeta{RequestID: "req-create", TraceID: "trace-create"}, IdempotencyKey: "create-document-key", UploadAttempt: 1, Title: title, EducationUnitID: f.unitID, Category: category, Language: "id", Filename: "source.txt", DeclaredContentType: "text/plain", Size: int64(len(text)), Source: bytes.NewReader([]byte(text))}
}

func (f *k3Fixture) objects() *FSObjectStore {
	// The constructed adapter is recoverable from the service contract in tests.
	return f.service.objects.(*FSObjectStore)
}

func (f *k3Fixture) objectKeyForVersion(t *testing.T, versionID uuid.UUID) string {
	t.Helper()
	var key string
	if err := f.client.DB.Raw(`SELECT source_object_key FROM knowledge_document_versions WHERE id = ?`, versionID).Scan(&key).Error; err != nil {
		t.Fatal(err)
	}
	return key
}

func datePtr(year int, month time.Month, day int) *time.Time {
	value := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return &value
}

var _ = strings.Builder{}
