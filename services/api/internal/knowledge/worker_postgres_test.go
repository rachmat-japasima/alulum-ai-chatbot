package knowledge

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

type k4Fixture struct {
	ctx         context.Context
	schema      string
	admin       *database.Client
	client      *database.Client
	service     *IntakeService
	objects     *FSObjectStore
	coordinator *JobCoordinator
	actor       access.Principal
	unitID      uuid.UUID
}

func TestKnowledgeWorkerPostgresLeaseFencingRetry(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK4Fixture(t, databaseURL)
	worker := fixture.worker(t)

	t.Run("extraction success", func(t *testing.T) {
		created := fixture.create(t, "Worker success", "worker success knowledge")
		if claimed, err := worker.ProcessBatch(fixture.ctx); err != nil || claimed != 1 {
			t.Fatalf("process batch = %d, %v", claimed, err)
		}
		if status, extraction := fixture.versionState(t, created.Version.ID); status != "pending_review" || extraction != "worker success knowledge" {
			t.Fatalf("version = %q extraction = %q", status, extraction)
		}
		state, attempts, leaseOwner, lastError := fixture.jobState(t, created.Version.ID)
		if state != "succeeded" || attempts != 1 || leaseOwner != nil || lastError != nil {
			t.Fatalf("job = %q attempts=%d lease=%v error=%v", state, attempts, leaseOwner, lastError)
		}
		if jobs := fixture.jobCount(t, created.Version.ID); jobs != 1 {
			t.Fatalf("jobs = %d", jobs)
		}
		if documentStatus, _ := fixture.documentState(t, created.Document.ID); documentStatus != "pending_review" {
			t.Fatalf("document status = %q", documentStatus)
		}
	})

	t.Run("missing source exhausts three attempts", func(t *testing.T) {
		created := fixture.create(t, "Worker missing source", "vanishing knowledge")
		key := fixture.objectKey(t, created.Version.ID)
		if err := fixture.objects.Delete(fixture.ctx, key); err != nil {
			t.Fatal(err)
		}

		for attempt := 1; attempt <= 3; attempt++ {
			if attempt > 1 {
				if err := fixture.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET available_at = now() WHERE version_id = ?`, created.Version.ID).Error; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := worker.ProcessBatch(fixture.ctx); err != nil {
				t.Fatal(err)
			}
			state, attempts, _, lastError := fixture.jobState(t, created.Version.ID)
			if attempts != attempt {
				t.Fatalf("attempt %d recorded %d", attempt, attempts)
			}
			if attempt < 3 {
				if state != "queued" || lastError == nil || *lastError != FailureSourceUnavailable {
					t.Fatalf("attempt %d job = %q error=%v", attempt, state, lastError)
				}
				if status, extraction := fixture.versionState(t, created.Version.ID); status != "processing" || extraction != "" {
					t.Fatalf("attempt %d version = %q extraction=%q", attempt, status, extraction)
				}
				continue
			}
			if state != "failed" {
				t.Fatalf("terminal job state = %q", state)
			}
			if status, extraction := fixture.versionState(t, created.Version.ID); status != "failed" || extraction != "" {
				t.Fatalf("terminal version = %q extraction=%q", status, extraction)
			}
			var failureCode *string
			if err := fixture.client.DB.Raw(`SELECT failure_code FROM knowledge_document_versions WHERE id = ?`, created.Version.ID).Scan(&failureCode).Error; err != nil {
				t.Fatal(err)
			}
			if failureCode == nil || *failureCode != FailureSourceUnavailable {
				t.Fatalf("failure code = %v", failureCode)
			}
			if documentStatus, _ := fixture.documentState(t, created.Document.ID); documentStatus != "failed" {
				t.Fatalf("document status = %q", documentStatus)
			}
		}
		if jobs := fixture.jobCount(t, created.Version.ID); jobs != 1 {
			t.Fatalf("attempts created %d jobs", jobs)
		}
	})

	t.Run("archive fences an in-flight worker", func(t *testing.T) {
		created := fixture.create(t, "Worker archive", "archived knowledge")
		leases, err := fixture.coordinator.Claim(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(leases) != 1 {
			t.Fatalf("claim = %+v err=%v", leases, err)
		}
		if _, err := fixture.service.Archive(fixture.ctx, ArchiveInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "k4-archive"}, DocumentID: created.Document.ID, ExpectedRevision: 1, Reason: "archive during extraction"}); err != nil {
			t.Fatal(err)
		}
		worker.processLease(fixture.ctx, leases[0])

		if status, extraction := fixture.versionState(t, created.Version.ID); status != "archived" || extraction != "" {
			t.Fatalf("version = %q extraction = %q", status, extraction)
		}
		state, _, _, _ := fixture.jobState(t, created.Version.ID)
		if state != "cancelled" {
			t.Fatalf("job state = %q", state)
		}
		var sources int
		if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_document_versions WHERE id = ? AND source_object_key IS NOT NULL`, created.Version.ID).Scan(&sources).Error; err != nil || sources != 1 {
			t.Fatalf("archived source retained = %d err=%v", sources, err)
		}
	})

	t.Run("stale worker write is rejected after reclaim", func(t *testing.T) {
		created := fixture.create(t, "Worker stale", "reclaimed knowledge")
		first, err := fixture.coordinator.Claim(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-a", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(first) != 1 {
			t.Fatalf("first claim = %+v err=%v", first, err)
		}
		if err := fixture.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET lease_expires_at = now() - interval '1 second' WHERE id = ?`, first[0].JobID).Error; err != nil {
			t.Fatal(err)
		}
		second, err := fixture.coordinator.Claim(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-b", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(second) != 1 {
			t.Fatalf("second claim = %+v err=%v", second, err)
		}
		if second[0].FencingGeneration <= first[0].FencingGeneration {
			t.Fatalf("fencing did not advance: %d -> %d", first[0].FencingGeneration, second[0].FencingGeneration)
		}

		worker.processLease(fixture.ctx, first[0])
		if status, extraction := fixture.versionState(t, created.Version.ID); status != "processing" || extraction != "" {
			t.Fatalf("stale write landed: status=%q extraction=%q", status, extraction)
		}
		worker.processLease(fixture.ctx, second[0])
		if status, extraction := fixture.versionState(t, created.Version.ID); status != "pending_review" || extraction != "reclaimed knowledge" {
			t.Fatalf("current write = %q extraction=%q", status, extraction)
		}
	})

	t.Run("shutdown release requeues without a duplicate job", func(t *testing.T) {
		created := fixture.create(t, "Worker shutdown", "shutdown knowledge")
		leases, err := fixture.coordinator.Claim(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(leases) != 1 {
			t.Fatalf("claim = %+v err=%v", leases, err)
		}
		worker.releaseOnShutdown(leases[0])
		state, attempts, leaseOwner, lastError := fixture.jobState(t, created.Version.ID)
		if state != "queued" || attempts != 0 || leaseOwner != nil || lastError != nil {
			t.Fatalf("released job = %q attempts=%d lease=%v error=%v", state, attempts, leaseOwner, lastError)
		}
		if jobs := fixture.jobCount(t, created.Version.ID); jobs != 1 {
			t.Fatalf("jobs = %d", jobs)
		}
		var finishedAt *time.Time
		var fencing int64
		if err := fixture.client.DB.Raw(`SELECT finished_at, fencing_generation FROM knowledge_ingestion_jobs WHERE id = ?`, leases[0].JobID).Row().Scan(&finishedAt, &fencing); err != nil {
			t.Fatal(err)
		}
		if finishedAt != nil || fencing <= leases[0].FencingGeneration {
			t.Fatalf("released job finished_at=%v fencing=%d old=%d", finishedAt, fencing, leases[0].FencingGeneration)
		}
		if _, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration, Text: "stale shutdown write", Extractor: "txt-v1", ExtractorVersion: "1"}); err == nil {
			t.Fatal("stale shutdown lease completed after release")
		} else {
			assertDomainCode(t, err, "REVISION_CONFLICT")
		}
		if err := fixture.service.ReleaseExtraction(fixture.ctx, ExtractReleaseInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration}); err == nil {
			t.Fatal("stale shutdown lease released twice")
		} else {
			assertDomainCode(t, err, "REVISION_CONFLICT")
		}
		reclaimed, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(reclaimed) != 1 || reclaimed[0].JobID != leases[0].JobID || reclaimed[0].Attempts != 1 || reclaimed[0].FencingGeneration <= fencing {
			t.Fatalf("reclaimed = %+v err=%v", reclaimed, err)
		}
		if _, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: reclaimed[0].JobID, LeaseOwner: reclaimed[0].LeaseOwner, FencingGeneration: reclaimed[0].FencingGeneration, Text: "shutdown knowledge", Extractor: "txt-v1", ExtractorVersion: "1"}); err != nil {
			t.Fatal(err)
		}
		if status, extraction := fixture.versionState(t, created.Version.ID); status != "pending_review" || extraction != "shutdown knowledge" {
			t.Fatalf("retried job = %q extraction=%q", status, extraction)
		}
		if jobs := fixture.jobCount(t, created.Version.ID); jobs != 1 {
			t.Fatalf("reclaimed jobs = %d", jobs)
		}
	})

	t.Run("release reclaims final permitted attempt and archive fences release", func(t *testing.T) {
		created := fixture.create(t, "Worker final attempt", "final attempt knowledge")
		for attempt := 1; attempt <= 2; attempt++ {
			leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
			if err != nil || len(leases) != 1 || leases[0].Attempts != attempt {
				t.Fatalf("attempt %d claim = %+v err=%v", attempt, leases, err)
			}
			if err := fixture.service.FailExtraction(fixture.ctx, ExtractFailureInput{JobID: leases[0].JobID, LeaseOwner: leases[0].LeaseOwner, FencingGeneration: leases[0].FencingGeneration, FailureCode: FailureSourceUnavailable, Retryable: true}); err != nil {
				t.Fatal(err)
			}
			if err := fixture.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET available_at = now() WHERE id = ?`, leases[0].JobID).Error; err != nil {
				t.Fatal(err)
			}
		}
		leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(leases) != 1 || leases[0].Attempts != 3 || leases[0].Attempts != leases[0].MaxAttempts {
			t.Fatalf("final attempt claim = %+v err=%v", leases, err)
		}
		finalLease := leases[0]
		if err := fixture.service.ReleaseExtraction(fixture.ctx, ExtractReleaseInput{JobID: finalLease.JobID, LeaseOwner: finalLease.LeaseOwner, FencingGeneration: finalLease.FencingGeneration}); err != nil {
			t.Fatal(err)
		}
		state, attempts, leaseOwner, lastError := fixture.jobState(t, created.Version.ID)
		if state != "queued" || attempts != 2 || leaseOwner != nil || lastError != nil {
			t.Fatalf("final attempt release = %q attempts=%d lease=%v error=%v", state, attempts, leaseOwner, lastError)
		}
		var jobs int
		if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs WHERE version_id = ?`, created.Version.ID).Scan(&jobs).Error; err != nil || jobs != 1 {
			t.Fatalf("release created duplicate jobs=%d err=%v", jobs, err)
		}
		reclaimed, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(reclaimed) != 1 || reclaimed[0].JobID != finalLease.JobID || reclaimed[0].Attempts != 3 || reclaimed[0].FencingGeneration <= finalLease.FencingGeneration {
			t.Fatalf("final attempt reclaim = %+v err=%v", reclaimed, err)
		}
		if _, err := fixture.service.CompleteExtraction(fixture.ctx, ExtractSuccessInput{JobID: reclaimed[0].JobID, LeaseOwner: reclaimed[0].LeaseOwner, FencingGeneration: reclaimed[0].FencingGeneration, Text: "final attempt knowledge", Extractor: "txt-v1", ExtractorVersion: "1"}); err != nil {
			t.Fatal(err)
		}
		state, attempts, _, _ = fixture.jobState(t, created.Version.ID)
		if state != "succeeded" || attempts != 3 {
			t.Fatalf("final attempt completion = %q attempts=%d", state, attempts)
		}

		archiveCreated := fixture.create(t, "Worker archive release", "archive release knowledge")
		archiveLease, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "worker-pg", Limit: 1, LeaseFor: time.Minute, Now: time.Now().UTC()})
		if err != nil || len(archiveLease) != 1 || archiveLease[0].VersionID != archiveCreated.Version.ID {
			t.Fatalf("archive release claim = %+v err=%v", archiveLease, err)
		}
		if _, err := fixture.service.Archive(fixture.ctx, ArchiveInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "archive-release"}, DocumentID: archiveCreated.Document.ID, ExpectedRevision: 1, Reason: "archive before shutdown release"}); err != nil {
			t.Fatal(err)
		}
		if err := fixture.service.ReleaseExtraction(fixture.ctx, ExtractReleaseInput{JobID: archiveLease[0].JobID, LeaseOwner: archiveLease[0].LeaseOwner, FencingGeneration: archiveLease[0].FencingGeneration}); err == nil {
			t.Fatal("release succeeded after archive")
		} else {
			assertDomainCode(t, err, "REVISION_CONFLICT")
		}
		state, _, _, _ = fixture.jobState(t, archiveCreated.Version.ID)
		if state != "cancelled" {
			t.Fatalf("archived job state = %q", state)
		}
	})
}

func newK4Fixture(t *testing.T, databaseURL string) *k4Fixture {
	t.Helper()
	ctx := context.Background()
	admin, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("k4_worker_%d", time.Now().UnixNano())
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
	if err := client.DB.Exec(`INSERT INTO users (id,email,display_name) VALUES (?, ?, ?)`, userID, userID.String()+"@test", "Worker Uploader").Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO education_units (id,code,name,slug) VALUES (?, ?, 'Worker Unit', ?)`, unitID, "W-"+unitID.String()[:8], "worker-unit-"+unitID.String()).Error; err != nil {
		t.Fatal(err)
	}
	actor := access.Principal{UserID: userID, DisplayName: "Worker Uploader", OrganizationID: uuid.MustParse("10000000-0000-0000-0000-000000000001"), Assignments: []access.Assignment{{ID: uuid.New(), Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}}, Permissions: []string{PermissionRead, PermissionCreate, PermissionReview, PermissionPublish}}}}
	objects, err := NewFSObjectStore(filepath.Join(t.TempDir(), "objects"))
	if err != nil {
		t.Fatal(err)
	}
	store := NewPostgresIntakeRepository(client.DB)
	service := NewIntakeService(store, objects, DefaultIntakePolicy())
	return &k4Fixture{ctx: ctx, schema: schema, admin: admin, client: client, service: service, objects: objects, coordinator: NewJobCoordinator(service), actor: actor, unitID: unitID}
}

func (f *k4Fixture) worker(t *testing.T) *Worker {
	t.Helper()
	worker, err := NewWorker(f.coordinator, f.objects, DefaultIntakePolicy(), WorkerOptions{
		Owner: "worker-pg", Batch: 5, Lease: time.Minute, Interval: time.Millisecond,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func (f *k4Fixture) create(t *testing.T, title, text string) CreateIntakeResult {
	t.Helper()
	created, err := f.service.CreateDocument(f.ctx, CreateDocumentInput{
		Actor: f.actor, Request: RequestMeta{RequestID: "k4-create", TraceID: "k4-trace"},
		IdempotencyKey: "k4-" + uuid.NewString(), UploadAttempt: 1, Title: title, EducationUnitID: f.unitID,
		Category: "general", Language: "id", Filename: "source.txt", DeclaredContentType: "text/plain",
		Size: int64(len(text)), Source: bytes.NewReader([]byte(text)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func (f *k4Fixture) versionState(t *testing.T, versionID uuid.UUID) (string, string) {
	t.Helper()
	var row struct {
		Status     string
		Extraction *string
	}
	if err := f.client.DB.Raw(`SELECT status, extraction FROM knowledge_document_versions WHERE id = ?`, versionID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	extraction := ""
	if row.Extraction != nil {
		extraction = *row.Extraction
	}
	return row.Status, extraction
}

func (f *k4Fixture) documentState(t *testing.T, documentID uuid.UUID) (string, string) {
	t.Helper()
	var row struct {
		Status        string
		ArchiveReason *string
	}
	if err := f.client.DB.Raw(`SELECT status, archive_reason FROM knowledge_documents WHERE id = ?`, documentID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	reason := ""
	if row.ArchiveReason != nil {
		reason = *row.ArchiveReason
	}
	return row.Status, reason
}

func (f *k4Fixture) jobState(t *testing.T, versionID uuid.UUID) (string, int, *string, *string) {
	t.Helper()
	var row struct {
		State         string
		Attempts      int
		LeaseOwner    *string
		LastErrorCode *string
	}
	if err := f.client.DB.Raw(`SELECT state, attempts, lease_owner, last_error_code FROM knowledge_ingestion_jobs WHERE version_id = ? ORDER BY updated_at DESC, id DESC LIMIT 1`, versionID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.State, row.Attempts, row.LeaseOwner, row.LastErrorCode
}

func (f *k4Fixture) jobCount(t *testing.T, versionID uuid.UUID) int {
	t.Helper()
	var count int
	if err := f.client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs WHERE version_id = ?`, versionID).Scan(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count
}

func (f *k4Fixture) objectKey(t *testing.T, versionID uuid.UUID) string {
	t.Helper()
	var key string
	if err := f.client.DB.Raw(`SELECT source_object_key FROM knowledge_document_versions WHERE id = ?`, versionID).Scan(&key).Error; err != nil {
		t.Fatal(err)
	}
	return key
}
