package knowledge

import (
	"bytes"
	"os"
	"testing"
	"time"
)

func TestKnowledgeJobsRetryBudgetAndTerminalFailure(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newK3Fixture(t, databaseURL)
	created, err := fixture.service.CreateDocument(fixture.ctx, fixture.documentInput("Retry budget", "general", "retry compile"))
	if err != nil {
		t.Fatal(err)
	}
	jobID := created.Version.LatestJob.ID
	if err := fixture.client.DB.Exec(`INSERT INTO knowledge_ingestion_jobs (version_id, job_kind, state) SELECT version_id, 'extract', 'queued' FROM knowledge_ingestion_jobs WHERE id = ?`, jobID).Error; err == nil {
		t.Fatal("duplicate active job was accepted")
	}
	for attempt := 1; attempt <= 3; attempt++ {
		leases, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "retry-worker", Limit: 1, LeaseFor: time.Minute})
		if err != nil || len(leases) != 1 {
			t.Fatalf("attempt %d claim = %+v err=%v", attempt, leases, err)
		}
		lease := leases[0]
		if lease.JobID != jobID || lease.Attempts != attempt {
			t.Fatalf("attempt %d lease = %+v", attempt, lease)
		}
		if err := fixture.service.FailExtraction(fixture.ctx, ExtractFailureInput{JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration, FailureCode: FailureSourceUnavailable, Retryable: true}); err != nil {
			t.Fatal(err)
		}
		if attempt < 3 {
			immediate, err := fixture.service.ClaimJobs(fixture.ctx, ClaimJobsInput{LeaseOwner: "early-worker", Limit: 1, LeaseFor: time.Minute})
			if err != nil || len(immediate) != 0 {
				t.Fatalf("attempt %d retried before available_at: %+v err=%v", attempt, immediate, err)
			}
			if err := fixture.client.DB.Exec(`UPDATE knowledge_ingestion_jobs SET available_at = now() WHERE id = ?`, jobID).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	var job struct {
		State         string
		Attempts      int
		MaxAttempts   int
		LastErrorCode *string
		FinishedAt    *time.Time
		LeaseOwner    *string
	}
	if err := fixture.client.DB.Raw(`SELECT state, attempts, max_attempts, last_error_code, finished_at, lease_owner FROM knowledge_ingestion_jobs WHERE id = ?`, jobID).Scan(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.State != string(JobFailed) || job.Attempts != 3 || job.MaxAttempts != 3 || job.LastErrorCode == nil || *job.LastErrorCode != FailureSourceUnavailable || job.FinishedAt == nil || job.LeaseOwner != nil {
		t.Fatalf("terminal job = %+v", job)
	}
	scope, err := fixture.store.LoadVersionScope(fixture.ctx, created.Document.ID, created.Version.ID)
	if err != nil || scope.VersionStatus != "failed" {
		t.Fatalf("terminal version = %+v err=%v", scope, err)
	}
	var retryAudits, failureAudits int
	if err := fixture.client.DB.Raw(`SELECT count(*) FILTER (WHERE action = 'knowledge.extraction.retry'), count(*) FILTER (WHERE action = 'knowledge.extraction.failed') FROM audit_logs`).Row().Scan(&retryAudits, &failureAudits); err != nil {
		t.Fatal(err)
	}
	if retryAudits < 2 || failureAudits != 1 {
		t.Fatalf("retry audits=%d failure audits=%d", retryAudits, failureAudits)
	}
	attention, err := fixture.service.ListDocuments(fixture.ctx, ListDocumentsInput{Actor: fixture.actor, Request: RequestMeta{RequestID: "attention"}, JobAttention: true, Limit: 10})
	if err != nil || len(attention.Data) != 1 || attention.Data[0].LatestVersion.LatestJob == nil || !attention.Data[0].LatestVersion.LatestJob.Attention {
		t.Fatalf("attention page = %+v err=%v", attention, err)
	}

	other := fixture.documentInput("Another job", "general", "other")
	other.IdempotencyKey = "other-job-key"
	other.Source = bytes.NewReader([]byte("other"))
	other.Size = int64(len("other"))
	if _, err := fixture.service.CreateDocument(fixture.ctx, other); err != nil {
		t.Fatal(err)
	}
}
