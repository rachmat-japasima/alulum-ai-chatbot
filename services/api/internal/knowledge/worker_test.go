package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeQueue struct {
	claimFunc   func(context.Context, ClaimJobsInput) ([]JobLease, error)
	completeFn  func(context.Context, ExtractSuccessInput) (VersionSummary, error)
	failFn      func(context.Context, ExtractFailureInput) error
	releaseFunc func(context.Context, ExtractReleaseInput) error

	claimInputs    []ClaimJobsInput
	completeInputs []ExtractSuccessInput
	failInputs     []ExtractFailureInput
	failCtxErrs    []error
	releaseInputs  []ExtractReleaseInput
	releaseCtxErrs []error
}

func (q *fakeQueue) Claim(ctx context.Context, input ClaimJobsInput) ([]JobLease, error) {
	q.claimInputs = append(q.claimInputs, input)
	if q.claimFunc != nil {
		return q.claimFunc(ctx, input)
	}
	return nil, nil
}

func (q *fakeQueue) Complete(ctx context.Context, input ExtractSuccessInput) (VersionSummary, error) {
	q.completeInputs = append(q.completeInputs, input)
	if q.completeFn != nil {
		return q.completeFn(ctx, input)
	}
	return VersionSummary{ID: input.JobID, Status: "pending_review"}, nil
}

func (q *fakeQueue) Fail(ctx context.Context, input ExtractFailureInput) error {
	q.failInputs = append(q.failInputs, input)
	q.failCtxErrs = append(q.failCtxErrs, ctx.Err())
	if q.failFn != nil {
		return q.failFn(ctx, input)
	}
	return nil
}

func (q *fakeQueue) Release(ctx context.Context, input ExtractReleaseInput) error {
	q.releaseInputs = append(q.releaseInputs, input)
	q.releaseCtxErrs = append(q.releaseCtxErrs, ctx.Err())
	if q.releaseFunc != nil {
		return q.releaseFunc(ctx, input)
	}
	return nil
}

type fakeObjects struct {
	data    []byte
	openErr error
}

func (s *fakeObjects) Put(context.Context, string, io.Reader, int64, string) error { return nil }

func (s *fakeObjects) Open(context.Context, string) (io.ReadCloser, int64, error) {
	if s.openErr != nil {
		return nil, 0, s.openErr
	}
	return io.NopCloser(bytes.NewReader(s.data)), int64(len(s.data)), nil
}

func (s *fakeObjects) Stat(context.Context, string) (ObjectStat, error) {
	if s.openErr != nil {
		return ObjectStat{}, s.openErr
	}
	return ObjectStat{Size: int64(len(s.data))}, nil
}

func testWorker(t *testing.T, queue JobQueue, objects ObjectStore, options WorkerOptions) *Worker {
	t.Helper()
	options.Owner = "worker-test"
	options.Batch = 1
	options.Lease = time.Minute
	options.Interval = time.Millisecond
	worker, err := NewWorker(queue, objects, DefaultIntakePolicy(), options, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func testLease(filename, contentMIME string) JobLease {
	return JobLease{
		JobID: uuid.New(), VersionID: uuid.New(), DocumentID: uuid.New(), UnitID: uuid.New(),
		ObjectKey: "knowledge/" + uuid.New().String() + "/" + uuid.New().String() + "/v1/" + uuid.New().String() + ".txt",
		Filename:  filename, MIMEType: contentMIME,
		Attempts: 1, MaxAttempts: 3, FencingGeneration: 7,
		LeaseOwner: "worker-test", LeaseExpiresAt: time.Now().Add(time.Minute),
	}
}

func TestKnowledgeWorkerExtractionSuccess(t *testing.T) {
	lease := testLease("source.txt", "text/plain")
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		return []JobLease{lease}, nil
	}}
	worker := testWorker(t, queue, &fakeObjects{data: []byte("  hello knowledge  ")}, WorkerOptions{})

	claimed, err := worker.ProcessBatch(context.Background())
	if err != nil || claimed != 1 {
		t.Fatalf("process batch = %d, %v", claimed, err)
	}
	if len(queue.completeInputs) != 1 || len(queue.failInputs) != 0 {
		t.Fatalf("complete=%d fail=%d", len(queue.completeInputs), len(queue.failInputs))
	}
	completed := queue.completeInputs[0]
	if completed.Text != "hello knowledge" || completed.Extractor != "txt-v1" || completed.ExtractorVersion != WorkerExtractorVersion {
		t.Fatalf("completion = %+v", completed)
	}
	if completed.JobID != lease.JobID || completed.FencingGeneration != lease.FencingGeneration || completed.LeaseOwner != lease.LeaseOwner {
		t.Fatalf("completion lost lease identity: %+v", completed)
	}
	if got := queue.claimInputs[0]; got.LeaseOwner != "worker-test" || got.Limit != 1 || got.LeaseFor != time.Minute {
		t.Fatalf("claim input = %+v", got)
	}
}

func TestKnowledgeWorkerPermanentFailure(t *testing.T) {
	for _, test := range []struct {
		name      string
		lease     JobLease
		data      []byte
		wantCode  string
		retryable bool
	}{
		{name: "unsupported extension", lease: testLease("source.pdf", "text/plain"), data: []byte("%PDF-1.7\n"), wantCode: FailureUnsupportedType},
		{name: "corrupt docx", lease: testLease("source.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"), data: []byte("not a zip"), wantCode: FailureExtractCorrupt},
	} {
		t.Run(test.name, func(t *testing.T) {
			queue := &fakeQueue{}
			worker := testWorker(t, queue, &fakeObjects{data: test.data}, WorkerOptions{})
			worker.processLease(context.Background(), test.lease)
			if len(queue.completeInputs) != 0 {
				t.Fatalf("permanent failure completed extraction")
			}
			if len(queue.failInputs) != 1 {
				t.Fatalf("fail calls = %d", len(queue.failInputs))
			}
			if queue.failInputs[0].FailureCode != test.wantCode || queue.failInputs[0].Retryable != test.retryable {
				t.Fatalf("failure input = %+v", queue.failInputs[0])
			}
		})
	}
}

func TestKnowledgeWorkerTransientFailure(t *testing.T) {
	lease := testLease("source.txt", "text/plain")
	queue := &fakeQueue{}
	worker := testWorker(t, queue, &fakeObjects{openErr: newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", nil)}, WorkerOptions{})

	worker.processLease(context.Background(), lease)
	if len(queue.completeInputs) != 0 || len(queue.failInputs) != 1 {
		t.Fatalf("complete=%d fail=%d", len(queue.completeInputs), len(queue.failInputs))
	}
	failure := queue.failInputs[0]
	if failure.FailureCode != FailureSourceUnavailable || !failure.Retryable {
		t.Fatalf("transient failure = %+v", failure)
	}
	if failure.FencingGeneration != lease.FencingGeneration {
		t.Fatalf("failure lost fencing generation")
	}
}

func TestKnowledgeWorkerAttemptsExhaustedUsesSingleTerminalWrite(t *testing.T) {
	lease := testLease("source.txt", "text/plain")
	lease.Attempts = lease.MaxAttempts
	queue := &fakeQueue{}
	worker := testWorker(t, queue, &fakeObjects{openErr: newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", nil)}, WorkerOptions{})

	worker.processLease(context.Background(), lease)
	if len(queue.failInputs) != 1 || len(queue.completeInputs) != 0 {
		t.Fatalf("fail=%d complete=%d", len(queue.failInputs), len(queue.completeInputs))
	}
	// K3 owns the terminal decision: it fails the version when attempts equal
	// max_attempts. The worker must pass the retryable flag and never retry.
	if !queue.failInputs[0].Retryable {
		t.Fatalf("worker dropped the transient classification")
	}
}

func TestKnowledgeWorkerStaleWriteIsDropped(t *testing.T) {
	lease := testLease("source.txt", "text/plain")
	queue := &fakeQueue{completeFn: func(context.Context, ExtractSuccessInput) (VersionSummary, error) {
		return VersionSummary{}, domainError("REVISION_CONFLICT", "The worker lease is no longer current.", nil, nil)
	}}
	worker := testWorker(t, queue, &fakeObjects{data: []byte("knowledge")}, WorkerOptions{})

	worker.processLease(context.Background(), lease)
	if len(queue.failInputs) != 0 {
		t.Fatalf("stale completion triggered a failure write: %+v", queue.failInputs)
	}
	if len(queue.completeInputs) != 1 {
		t.Fatalf("complete calls = %d", len(queue.completeInputs))
	}
}

func TestKnowledgeWorkerShutdownReleasesLeaseWithoutCompletion(t *testing.T) {
	lease := testLease("source.txt", "text/plain")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		cancel()
		return []JobLease{lease}, nil
	}}
	worker := testWorker(t, queue, &fakeObjects{data: []byte("knowledge")}, WorkerOptions{ShutdownTimeout: time.Second})

	claimed, err := worker.ProcessBatch(ctx)
	if err != nil || claimed != 1 {
		t.Fatalf("process batch = %d, %v", claimed, err)
	}
	if len(queue.completeInputs) != 0 {
		t.Fatalf("shutdown completed a claimed job")
	}
	if len(queue.failInputs) != 0 {
		t.Fatalf("shutdown used failure instead of release: %+v", queue.failInputs)
	}
	if len(queue.releaseInputs) != 1 {
		t.Fatalf("shutdown release calls = %d", len(queue.releaseInputs))
	}
	release := queue.releaseInputs[0]
	if release.JobID != lease.JobID || release.LeaseOwner != lease.LeaseOwner || release.FencingGeneration != lease.FencingGeneration {
		t.Fatalf("shutdown release = %+v", release)
	}
	if queue.releaseCtxErrs[0] != nil {
		t.Fatalf("release used a cancelled context: %v", queue.releaseCtxErrs[0])
	}
}

func TestKnowledgeWorkerShutdownReleaseAtFinalPermittedAttempt(t *testing.T) {
	lease := testLease("source.txt", "text/plain")
	lease.Attempts = lease.MaxAttempts
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		cancel()
		return []JobLease{lease}, nil
	}}
	worker := testWorker(t, queue, &fakeObjects{data: []byte("knowledge")}, WorkerOptions{ShutdownTimeout: time.Second})

	claimed, err := worker.ProcessBatch(ctx)
	if err != nil || claimed != 1 {
		t.Fatalf("process batch = %d, %v", claimed, err)
	}
	if len(queue.releaseInputs) != 1 || len(queue.failInputs) != 0 || len(queue.completeInputs) != 0 {
		t.Fatalf("release=%d fail=%d complete=%d", len(queue.releaseInputs), len(queue.failInputs), len(queue.completeInputs))
	}
	release := queue.releaseInputs[0]
	if release.JobID != lease.JobID || release.LeaseOwner != lease.LeaseOwner || release.FencingGeneration != lease.FencingGeneration {
		t.Fatalf("final-attempt shutdown release = %+v", release)
	}
}

func TestKnowledgeWorkerRunStopsOnCancellation(t *testing.T) {
	queue := &fakeQueue{}
	worker := testWorker(t, queue, &fakeObjects{}, WorkerOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
	if len(queue.claimInputs) != 0 {
		t.Fatalf("worker claimed after cancellation")
	}
}

func TestKnowledgeWorkerClaimFailureIsRetried(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := &fakeQueue{claimFunc: func(context.Context, ClaimJobsInput) ([]JobLease, error) {
		cancel()
		return nil, errors.New("database temporarily unavailable")
	}}
	worker := testWorker(t, queue, &fakeObjects{}, WorkerOptions{})
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("run returned %v", err)
	}
	if len(queue.claimInputs) != 1 {
		t.Fatalf("claim calls = %d", len(queue.claimInputs))
	}
}

func TestKnowledgeWorkerRejectsInvalidOptions(t *testing.T) {
	queue := &fakeQueue{}
	for _, options := range []WorkerOptions{
		{Owner: "", Batch: 1, Lease: time.Second, Interval: time.Second},
		{Owner: " owner", Batch: 1, Lease: time.Second, Interval: time.Second},
		{Owner: "owner", Batch: 0, Lease: time.Second, Interval: time.Second},
		{Owner: "owner", Batch: 101, Lease: time.Second, Interval: time.Second},
		{Owner: "owner", Batch: 1, Lease: 0, Interval: time.Second},
		{Owner: "owner", Batch: 1, Lease: time.Second, Interval: 0},
	} {
		if _, err := NewWorker(queue, &fakeObjects{}, DefaultIntakePolicy(), options, nil); err == nil {
			t.Fatalf("invalid options accepted: %+v", options)
		}
	}
	if _, err := NewWorker(nil, &fakeObjects{}, DefaultIntakePolicy(), WorkerOptions{Owner: "owner", Batch: 1, Lease: time.Second, Interval: time.Second}, nil); err == nil {
		t.Fatal("missing queue accepted")
	}
}

func TestKnowledgeWorkerFailureClassification(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		filename  string
		wantCode  string
		retryable bool
	}{
		{"encoding", newKnowledgeError(CodeInvalidFileEncoding, "bad", nil), "a.txt", FailureExtractCorrupt, false},
		{"empty", newKnowledgeError(CodeExtractionEmpty, "empty", nil), "a.txt", FailureExtractEmpty, false},
		{"too large", newKnowledgeError(CodeExtractionTooLarge, "large", nil), "a.txt", FailureExtractTooLarge, false},
		{"missing source", newKnowledgeError(CodeSourceObjectNotFound, "missing", nil), "a.txt", FailureSourceUnavailable, true},
		{"storage outage", newKnowledgeError(CodeStorageUnavailable, "outage", nil), "a.txt", FailureSourceUnavailable, true},
		{"integrity", newKnowledgeError(CodeStorageIntegrityError, "integrity", nil), "a.txt", FailureExtractCorrupt, false},
		{"unknown", errors.New("unexpected"), "a.txt", FailureInternal, true},
		{"timeout", context.DeadlineExceeded, "a.txt", FailureInternal, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			code, retryable := workerFailure(test.err, test.filename)
			if code != test.wantCode || retryable != test.retryable {
				t.Fatalf("classification = %s/%v, want %s/%v", code, retryable, test.wantCode, test.retryable)
			}
		})
	}
}
