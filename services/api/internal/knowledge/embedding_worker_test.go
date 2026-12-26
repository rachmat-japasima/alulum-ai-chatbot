package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

type fakeEmbeddingQueue struct {
	claimFn    func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error)
	prepareFn  func(context.Context, EmbeddingJobLease) (EmbeddingJobWork, error)
	completeFn func(context.Context, EmbeddingSuccessInput) error
	failFn     func(context.Context, EmbeddingFailureInput) error
	releaseFn  func(context.Context, EmbeddingReleaseInput) error

	claimInputs    []ClaimEmbeddingJobsInput
	prepareInputs  []EmbeddingJobLease
	completeInputs []EmbeddingSuccessInput
	failInputs     []EmbeddingFailureInput
	releaseInputs  []EmbeddingReleaseInput
	releaseCtxErrs []error
}

func (q *fakeEmbeddingQueue) ClaimEmbeddingJobs(ctx context.Context, input ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
	q.claimInputs = append(q.claimInputs, input)
	if q.claimFn != nil {
		return q.claimFn(ctx, input)
	}
	return nil, nil
}

func (q *fakeEmbeddingQueue) PrepareEmbeddingJob(ctx context.Context, lease EmbeddingJobLease) (EmbeddingJobWork, error) {
	q.prepareInputs = append(q.prepareInputs, lease)
	if q.prepareFn != nil {
		return q.prepareFn(ctx, lease)
	}
	return EmbeddingJobWork{Lease: lease, Content: "chunk content " + lease.JobID.String()}, nil
}

func (q *fakeEmbeddingQueue) CompleteEmbeddingJob(ctx context.Context, input EmbeddingSuccessInput) error {
	q.completeInputs = append(q.completeInputs, input)
	if q.completeFn != nil {
		return q.completeFn(ctx, input)
	}
	return nil
}

func (q *fakeEmbeddingQueue) FailEmbeddingJob(ctx context.Context, input EmbeddingFailureInput) error {
	q.failInputs = append(q.failInputs, input)
	if q.failFn != nil {
		return q.failFn(ctx, input)
	}
	return nil
}

func (q *fakeEmbeddingQueue) ReleaseEmbeddingJob(ctx context.Context, input EmbeddingReleaseInput) error {
	q.releaseInputs = append(q.releaseInputs, input)
	q.releaseCtxErrs = append(q.releaseCtxErrs, ctx.Err())
	if q.releaseFn != nil {
		return q.releaseFn(ctx, input)
	}
	return nil
}

func testEmbeddingWorkerProfile() embedding.Profile {
	return embedding.Profile{
		ID: embPrimaryID, Provider: "voyage", Model: embedding.VoyageLiteModel,
		Dimension: embedding.Dimensions, Role: embedding.RolePrimary,
		AdapterVersion: embedding.AdapterVersion,
	}
}

func testEmbeddingLease(profile embedding.Profile, attempts int) EmbeddingJobLease {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	return EmbeddingJobLease{
		JobID: uuid.New(), ChunkID: uuid.New(), Profile: profile,
		ContentSHA256: strings.Repeat("a", 64), Attempts: attempts, MaxAttempts: 5,
		LeaseOwner: "embedding-worker-test", LeaseExpiresAt: now.Add(time.Minute),
		FencingGeneration: int64(attempts) + 2,
	}
}

func workerTestVector(index int) []float32 {
	vector := make([]float32, embedding.Dimensions)
	vector[index%embedding.Dimensions] = 1
	return vector
}

func newTestEmbeddingWorker(t *testing.T, queue EmbeddingJobQueue, providers embedding.ProviderFactory, logger *slog.Logger) *EmbeddingWorker {
	t.Helper()
	worker, err := NewEmbeddingWorker(queue, providers, EmbeddingWorkerOptions{
		Owner: "embedding-worker-test", Batch: 16, Lease: time.Minute,
		Interval: time.Millisecond, ShutdownTimeout: time.Second, Enabled: true,
		Now: func() time.Time { return time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC) },
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestEmbeddingWorkerProcessesBatchAndCompletesVectors(t *testing.T) {
	profile := testEmbeddingWorkerProfile()
	leaseA, leaseB := testEmbeddingLease(profile, 1), testEmbeddingLease(profile, 2)
	queue := &fakeEmbeddingQueue{claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
		return []EmbeddingJobLease{leaseA, leaseB}, nil
	}}
	var batched []string
	documentCalls := 0
	embedder := &embedding.FakeEmbedder{
		ProfileValue: profile,
		Documents: func(_ context.Context, texts []string) ([][]float32, error) {
			documentCalls++
			batched = append(batched, texts...)
			return [][]float32{workerTestVector(0), workerTestVector(1)}, nil
		},
	}
	worker := newTestEmbeddingWorker(t, queue, embedding.NewFakeProviders(map[string]embedding.Embedder{profile.ID: embedder}), nil)

	claimed, err := worker.ProcessBatch(context.Background())
	if err != nil || claimed != 2 {
		t.Fatalf("ProcessBatch = %d, %v", claimed, err)
	}
	if documentCalls != 1 || len(batched) != 2 {
		t.Fatalf("document provider calls=%d texts=%d", documentCalls, len(batched))
	}
	if batched[0] != "chunk content "+leaseA.JobID.String() || batched[1] != "chunk content "+leaseB.JobID.String() {
		t.Fatalf("batched texts = %+v", batched)
	}
	if len(queue.claimInputs) != 1 {
		t.Fatalf("claim calls = %d", len(queue.claimInputs))
	}
	claim := queue.claimInputs[0]
	if claim.LeaseOwner != "embedding-worker-test" || claim.Limit != 16 || claim.LeaseFor != time.Minute || claim.Now.IsZero() {
		t.Fatalf("claim input = %+v", claim)
	}
	if len(queue.prepareInputs) != 2 || len(queue.completeInputs) != 2 || len(queue.failInputs) != 0 || len(queue.releaseInputs) != 0 {
		t.Fatalf("prepare=%d complete=%d fail=%d release=%d", len(queue.prepareInputs), len(queue.completeInputs), len(queue.failInputs), len(queue.releaseInputs))
	}
	for index, wantLease := range []EmbeddingJobLease{leaseA, leaseB} {
		completion := queue.completeInputs[index]
		if completion.JobID != wantLease.JobID || completion.LeaseOwner != wantLease.LeaseOwner ||
			completion.FencingGeneration != wantLease.FencingGeneration {
			t.Fatalf("completion %d lost fencing identity: %+v", index, completion)
		}
		if len(completion.Vector) != embedding.Dimensions || completion.Vector[index] != 1 {
			t.Fatalf("completion %d vector = %+v", index, completion.Vector)
		}
	}
}

func TestEmbeddingWorkerPrepareStaleAndErrors(t *testing.T) {
	profile := testEmbeddingWorkerProfile()
	t.Run("stale source is already cancelled by queue", func(t *testing.T) {
		lease := testEmbeddingLease(profile, 1)
		queue := &fakeEmbeddingQueue{
			claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
				return []EmbeddingJobLease{lease}, nil
			},
			prepareFn: func(context.Context, EmbeddingJobLease) (EmbeddingJobWork, error) {
				return EmbeddingJobWork{}, ErrEmbeddingJobStale
			},
		}
		providerCalls := 0
		embedder := &embedding.FakeEmbedder{ProfileValue: profile, Documents: func(context.Context, []string) ([][]float32, error) {
			providerCalls++
			return nil, nil
		}}
		worker := newTestEmbeddingWorker(t, queue, embedding.NewFakeProviders(map[string]embedding.Embedder{profile.ID: embedder}), nil)
		claimed, err := worker.ProcessBatch(context.Background())
		if err != nil || claimed != 1 {
			t.Fatalf("ProcessBatch = %d, %v", claimed, err)
		}
		if providerCalls != 0 || len(queue.completeInputs) != 0 || len(queue.failInputs) != 0 || len(queue.releaseInputs) != 0 {
			t.Fatalf("stale prepare provider=%d complete=%d fail=%d release=%d", providerCalls, len(queue.completeInputs), len(queue.failInputs), len(queue.releaseInputs))
		}
	})

	t.Run("transient prepare error releases lease", func(t *testing.T) {
		lease := testEmbeddingLease(profile, 1)
		queue := &fakeEmbeddingQueue{
			claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
				return []EmbeddingJobLease{lease}, nil
			},
			prepareFn: func(context.Context, EmbeddingJobLease) (EmbeddingJobWork, error) {
				return EmbeddingJobWork{}, errors.New("database read failed")
			},
		}
		worker := newTestEmbeddingWorker(t, queue, embedding.NewFakeProviders(nil), nil)
		claimed, err := worker.ProcessBatch(context.Background())
		if err != nil || claimed != 1 {
			t.Fatalf("ProcessBatch = %d, %v", claimed, err)
		}
		if len(queue.releaseInputs) != 1 || queue.releaseInputs[0].JobID != lease.JobID ||
			queue.releaseInputs[0].LeaseOwner != lease.LeaseOwner || queue.releaseInputs[0].FencingGeneration != lease.FencingGeneration {
			t.Fatalf("release inputs = %+v", queue.releaseInputs)
		}
		if len(queue.completeInputs) != 0 || len(queue.failInputs) != 0 {
			t.Fatalf("prepare error completed/failed job")
		}
	})
}

func TestEmbeddingWorkerFailureClassificationAndRedaction(t *testing.T) {
	profile := testEmbeddingWorkerProfile()
	cases := []struct {
		name          string
		documents     func(context.Context, []string) ([][]float32, error)
		wantCode      string
		wantRetryable bool
	}{
		{
			name: "transient rate limit",
			documents: func(context.Context, []string) ([][]float32, error) {
				return nil, &embedding.ProviderError{Code: embedding.CodeProviderRateLimited, Retryable: true}
			},
			wantCode: embedding.CodeProviderRateLimited, wantRetryable: true,
		},
		{
			name: "permanent unauthorized",
			documents: func(context.Context, []string) ([][]float32, error) {
				return nil, &embedding.ProviderError{Code: embedding.CodeProviderUnauthorized}
			},
			wantCode: embedding.CodeProviderUnauthorized, wantRetryable: false,
		},
		{
			name: "invalid provider vector",
			documents: func(context.Context, []string) ([][]float32, error) {
				return [][]float32{make([]float32, embedding.Dimensions-1)}, nil
			},
			wantCode: embedding.CodeInvalidVector, wantRetryable: false,
		},
		{
			name: "unknown internal error",
			documents: func(context.Context, []string) ([][]float32, error) {
				return nil, errors.New("secret upstream detail rahasia-chunk")
			},
			wantCode: "EMBEDDING_INTERNAL", wantRetryable: false,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			lease := testEmbeddingLease(profile, 2)
			queue := &fakeEmbeddingQueue{
				claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
					return []EmbeddingJobLease{lease}, nil
				},
				prepareFn: func(context.Context, EmbeddingJobLease) (EmbeddingJobWork, error) {
					return EmbeddingJobWork{Lease: lease, Content: "rahasia-chunk content"}, nil
				},
			}
			embedder := &embedding.FakeEmbedder{ProfileValue: profile, Documents: test.documents}
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			worker := newTestEmbeddingWorker(t, queue, embedding.NewFakeProviders(map[string]embedding.Embedder{profile.ID: embedder}), logger)
			claimed, err := worker.ProcessBatch(context.Background())
			if err != nil || claimed != 1 {
				t.Fatalf("ProcessBatch = %d, %v", claimed, err)
			}
			if len(queue.failInputs) != 1 || len(queue.completeInputs) != 0 {
				t.Fatalf("fail=%d complete=%d", len(queue.failInputs), len(queue.completeInputs))
			}
			failure := queue.failInputs[0]
			if failure.JobID != lease.JobID || failure.LeaseOwner != lease.LeaseOwner ||
				failure.FencingGeneration != lease.FencingGeneration || failure.FailureCode != test.wantCode ||
				failure.Retryable != test.wantRetryable || failure.Now.IsZero() {
				t.Fatalf("failure input = %+v", failure)
			}
			if strings.Contains(logs.String(), "rahasia-chunk") || strings.Contains(logs.String(), "secret upstream detail") {
				t.Fatalf("worker logs leaked content or upstream error: %s", logs.String())
			}
		})
	}

	t.Run("missing provider configuration fails without embedding", func(t *testing.T) {
		lease := testEmbeddingLease(profile, 1)
		queue := &fakeEmbeddingQueue{claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
			return []EmbeddingJobLease{lease}, nil
		}}
		worker := newTestEmbeddingWorker(t, queue, embedding.NewFakeProviders(nil), nil)
		claimed, err := worker.ProcessBatch(context.Background())
		if err != nil || claimed != 1 {
			t.Fatalf("ProcessBatch = %d, %v", claimed, err)
		}
		if len(queue.failInputs) != 1 || queue.failInputs[0].FailureCode != embedding.CodeProviderNotConfigured || queue.failInputs[0].Retryable {
			t.Fatalf("provider config failure = %+v", queue.failInputs)
		}
	})
}

func TestEmbeddingWorkerCompletionRejectionAndShutdown(t *testing.T) {
	profile := testEmbeddingWorkerProfile()
	embedder := &embedding.FakeEmbedder{ProfileValue: profile, Documents: func(_ context.Context, texts []string) ([][]float32, error) {
		vectors := make([][]float32, len(texts))
		for index := range vectors {
			vectors[index] = workerTestVector(index)
		}
		return vectors, nil
	}}
	providers := embedding.NewFakeProviders(map[string]embedding.Embedder{profile.ID: embedder})

	t.Run("stale completion is canceled by queue", func(t *testing.T) {
		lease := testEmbeddingLease(profile, 1)
		queue := &fakeEmbeddingQueue{
			claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
				return []EmbeddingJobLease{lease}, nil
			},
			completeFn: func(context.Context, EmbeddingSuccessInput) error { return ErrEmbeddingJobStale },
		}
		worker := newTestEmbeddingWorker(t, queue, providers, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(queue.completeInputs) != 1 || len(queue.failInputs) != 0 || len(queue.releaseInputs) != 0 {
			t.Fatalf("stale completion complete=%d fail=%d release=%d", len(queue.completeInputs), len(queue.failInputs), len(queue.releaseInputs))
		}
	})

	t.Run("completion write error releases lease", func(t *testing.T) {
		lease := testEmbeddingLease(profile, 1)
		queue := &fakeEmbeddingQueue{
			claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
				return []EmbeddingJobLease{lease}, nil
			},
			completeFn: func(context.Context, EmbeddingSuccessInput) error { return errors.New("database unavailable") },
		}
		worker := newTestEmbeddingWorker(t, queue, providers, nil)
		if _, err := worker.ProcessBatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(queue.releaseInputs) != 1 || queue.releaseInputs[0].JobID != lease.JobID || queue.releaseCtxErrs[0] != nil {
			t.Fatalf("release after completion error = %+v ctx=%+v", queue.releaseInputs, queue.releaseCtxErrs)
		}
	})

	t.Run("cancellation before embedding releases without provider call", func(t *testing.T) {
		lease := testEmbeddingLease(profile, 1)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		providerCalls := 0
		cancelingEmbedder := &embedding.FakeEmbedder{ProfileValue: profile, Documents: func(context.Context, []string) ([][]float32, error) {
			providerCalls++
			return nil, nil
		}}
		queue := &fakeEmbeddingQueue{claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
			cancel()
			return []EmbeddingJobLease{lease}, nil
		}}
		worker := newTestEmbeddingWorker(t, queue, embedding.NewFakeProviders(map[string]embedding.Embedder{profile.ID: cancelingEmbedder}), nil)
		claimed, err := worker.ProcessBatch(ctx)
		if err != nil || claimed != 1 {
			t.Fatalf("ProcessBatch = %d, %v", claimed, err)
		}
		if providerCalls != 0 || len(queue.completeInputs) != 0 || len(queue.failInputs) != 0 {
			t.Fatalf("canceled worker provider=%d complete=%d fail=%d", providerCalls, len(queue.completeInputs), len(queue.failInputs))
		}
		if len(queue.releaseInputs) != 1 || queue.releaseInputs[0].JobID != lease.JobID || queue.releaseCtxErrs[0] != nil {
			t.Fatalf("cancel release = %+v ctx=%+v", queue.releaseInputs, queue.releaseCtxErrs)
		}
	})

	t.Run("cancellation between completions releases remaining leases", func(t *testing.T) {
		leaseA, leaseB := testEmbeddingLease(profile, 1), testEmbeddingLease(profile, 1)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		queue := &fakeEmbeddingQueue{
			claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
				return []EmbeddingJobLease{leaseA, leaseB}, nil
			},
			completeFn: func(_ context.Context, input EmbeddingSuccessInput) error {
				if input.JobID == leaseA.JobID {
					cancel()
				}
				return nil
			},
		}
		worker := newTestEmbeddingWorker(t, queue, providers, nil)
		claimed, err := worker.ProcessBatch(ctx)
		if err != nil || claimed != 2 {
			t.Fatalf("ProcessBatch = %d, %v", claimed, err)
		}
		if len(queue.completeInputs) != 1 || queue.completeInputs[0].JobID != leaseA.JobID {
			t.Fatalf("completions = %+v", queue.completeInputs)
		}
		if len(queue.releaseInputs) != 1 || queue.releaseInputs[0].JobID != leaseB.JobID || queue.releaseCtxErrs[0] != nil {
			t.Fatalf("remaining release = %+v ctx=%+v", queue.releaseInputs, queue.releaseCtxErrs)
		}
	})
}

func TestEmbeddingWorkerDisabledDoesNotClaimOrCallProvider(t *testing.T) {
	profile := testEmbeddingWorkerProfile()
	lease := testEmbeddingLease(profile, 1)
	claimCalls := 0
	queue := &fakeEmbeddingQueue{claimFn: func(context.Context, ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
		claimCalls++
		return []EmbeddingJobLease{lease}, nil
	}}
	providerCalls := 0
	embedder := &embedding.FakeEmbedder{ProfileValue: profile, Documents: func(context.Context, []string) ([][]float32, error) {
		providerCalls++
		return [][]float32{workerTestVector(0)}, nil
	}}
	metrics := observability.NewWorkerMetrics()
	tracker := metrics.Tracker("knowledge-embedding-worker", true)
	worker, err := NewEmbeddingWorker(queue, embedding.NewFakeProviders(map[string]embedding.Embedder{profile.ID: embedder}), EmbeddingWorkerOptions{
		Owner: "embedding-worker-disabled", Batch: 4, Lease: time.Minute,
		Interval: time.Millisecond, ShutdownTimeout: time.Second, Enabled: false, Metrics: tracker,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := worker.ProcessBatch(context.Background()); err != nil || claimed != 0 {
		t.Fatalf("disabled ProcessBatch = %d, %v", claimed, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("disabled Run = %v", err)
	}
	if claimCalls != 0 || providerCalls != 0 {
		t.Fatalf("disabled worker claims=%d provider_calls=%d", claimCalls, providerCalls)
	}
	if len(queue.prepareInputs) != 0 || len(queue.completeInputs) != 0 || len(queue.failInputs) != 0 || len(queue.releaseInputs) != 0 {
		t.Fatalf("disabled worker touched leases: prepare=%d complete=%d fail=%d release=%d",
			len(queue.prepareInputs), len(queue.completeInputs), len(queue.failInputs), len(queue.releaseInputs))
	}
	state := tracker.State()
	if state.Enabled || state.Cycles != 0 || state.Errors != 0 || !state.LastSuccess.IsZero() {
		t.Fatalf("disabled worker metrics state = %+v", state)
	}
	var out bytes.Buffer
	if err := observability.WriteExposition(&out, metrics.Samples()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `alulum_worker_enabled{worker="knowledge-embedding-worker"} 0`) {
		t.Fatalf("disabled embedding worker not reported disabled:\n%s", out.String())
	}
}

func TestEmbeddingWorkerRunAndOptionsValidation(t *testing.T) {
	profile := testEmbeddingWorkerProfile()
	queue := &fakeEmbeddingQueue{
		claimFn: func(ctx context.Context, _ ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error) {
			return nil, errors.New("database temporarily unavailable")
		},
	}
	worker, err := NewEmbeddingWorker(queue, embedding.NewFakeProviders(nil), EmbeddingWorkerOptions{
		Owner: "embedding-worker-test", Batch: 4, Lease: time.Minute,
		Interval: time.Hour, ShutdownTimeout: time.Second, Enabled: true,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run on canceled context = %v", err)
	}
	if len(queue.claimInputs) != 0 {
		t.Fatalf("canceled worker claimed jobs: %d", len(queue.claimInputs))
	}

	for _, options := range []EmbeddingWorkerOptions{
		{Owner: "", Batch: 1, Lease: time.Second, Interval: time.Second},
		{Owner: " owner", Batch: 1, Lease: time.Second, Interval: time.Second},
		{Owner: strings.Repeat("x", 129), Batch: 1, Lease: time.Second, Interval: time.Second},
		{Owner: "owner", Batch: 0, Lease: time.Second, Interval: time.Second},
		{Owner: "owner", Batch: 101, Lease: time.Second, Interval: time.Second},
		{Owner: "owner", Batch: 1, Lease: 0, Interval: time.Second},
		{Owner: "owner", Batch: 1, Lease: time.Second, Interval: 0},
	} {
		if _, err := NewEmbeddingWorker(&fakeEmbeddingQueue{}, embedding.NewFakeProviders(nil), options, nil); err == nil {
			t.Fatalf("invalid options accepted: %+v", options)
		}
	}
	if _, err := NewEmbeddingWorker(nil, embedding.NewFakeProviders(nil), EmbeddingWorkerOptions{Owner: "o", Batch: 1, Lease: time.Second, Interval: time.Second}, nil); err == nil {
		t.Fatal("missing queue accepted")
	}
	if _, err := NewEmbeddingWorker(&fakeEmbeddingQueue{}, nil, EmbeddingWorkerOptions{Owner: "o", Batch: 1, Lease: time.Second, Interval: time.Second}, nil); err == nil {
		t.Fatal("missing providers accepted")
	}
	defaulted, err := NewEmbeddingWorker(&fakeEmbeddingQueue{}, embedding.NewFakeProviders(nil), EmbeddingWorkerOptions{Owner: "o", Batch: 1, Lease: time.Second, Interval: time.Second}, nil)
	if err != nil || defaulted.options.ShutdownTimeout != DefaultEmbeddingWorkerShutdown {
		t.Fatalf("default shutdown timeout = %v err=%v", defaulted, err)
	}
	_ = profile
}
