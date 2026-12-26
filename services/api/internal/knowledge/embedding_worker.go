package knowledge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

const (
	DefaultEmbeddingWorkerBatch    = EmbeddingDefaultBatch
	DefaultEmbeddingWorkerLease    = EmbeddingDefaultLease
	DefaultEmbeddingWorkerInterval = EmbeddingDefaultInterval
	DefaultEmbeddingWorkerShutdown = EmbeddingDefaultShutdown
)

type EmbeddingWorkerOptions struct {
	Owner           string
	Batch           int
	Lease           time.Duration
	Interval        time.Duration
	ShutdownTimeout time.Duration
	Enabled         bool
	Now             func() time.Time
	Metrics         *observability.WorkerTracker
}

type EmbeddingWorker struct {
	queue     EmbeddingJobQueue
	providers embedding.ProviderFactory
	options   EmbeddingWorkerOptions
	logger    *slog.Logger
	metrics   *observability.WorkerTracker
}

func DefaultEmbeddingWorkerOwner() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "knowledge-embedding-worker"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}

func NewEmbeddingWorker(queue EmbeddingJobQueue, providers embedding.ProviderFactory, options EmbeddingWorkerOptions, logger *slog.Logger) (*EmbeddingWorker, error) {
	if queue == nil {
		return nil, errors.New("knowledge embedding worker requires a job queue")
	}
	if providers == nil {
		return nil, errors.New("knowledge embedding worker requires provider adapters")
	}
	if options.Owner == "" || strings.TrimSpace(options.Owner) != options.Owner || len(options.Owner) > 128 {
		return nil, errors.New("knowledge embedding worker owner must be a non-empty stable identity")
	}
	if options.Batch < 1 || options.Batch > 100 {
		return nil, errors.New("knowledge embedding worker batch must be between 1 and 100")
	}
	if options.Lease <= 0 || options.Interval <= 0 {
		return nil, errors.New("knowledge embedding worker lease and interval must be positive")
	}
	if options.ShutdownTimeout <= 0 {
		options.ShutdownTimeout = DefaultEmbeddingWorkerShutdown
	}
	if options.Now == nil {
		options.Now = func() time.Time { return time.Now().UTC() }
	}
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	return &EmbeddingWorker{
		queue: queue, providers: providers, options: options,
		logger: logger.With("worker_owner", options.Owner), metrics: options.Metrics,
	}, nil
}

func (w *EmbeddingWorker) Run(ctx context.Context) error {
	w.logger.Info("knowledge_embedding_worker_started", "batch", w.options.Batch, "lease_seconds", int(w.options.Lease.Seconds()), "interval_seconds", int(w.options.Interval.Seconds()), "enabled", w.options.Enabled)
	w.metrics.SetEnabled(w.options.Enabled)
	if !w.options.Enabled {
		w.logger.Info("knowledge_embedding_worker_disabled")
		<-ctx.Done()
		w.logger.Info("knowledge_embedding_worker_stopped")
		return nil
	}
	w.metrics.Start()
	for {
		if ctx.Err() != nil {
			w.logger.Info("knowledge_embedding_worker_stopped")
			return nil
		}
		claimed, err := w.ProcessBatch(ctx)
		if ctx.Err() != nil {
			w.logger.Info("knowledge_embedding_worker_stopped")
			return nil
		}
		w.metrics.Record(claimed, err)
		if err != nil {
			w.logger.Error("knowledge_embedding_worker_claim_failed", "code", embedding.ErrorCode(err), "error", err)
		}
		if claimed > 0 && err == nil {
			continue
		}
		if !waitForNextPoll(ctx, w.options.Interval) {
			w.logger.Info("knowledge_embedding_worker_stopped")
			return nil
		}
	}
}

func (w *EmbeddingWorker) ProcessBatch(ctx context.Context) (int, error) {
	if !w.options.Enabled {
		return 0, nil
	}
	leases, err := w.queue.ClaimEmbeddingJobs(ctx, ClaimEmbeddingJobsInput{
		LeaseOwner: w.options.Owner, Limit: w.options.Batch, LeaseFor: w.options.Lease, Now: w.options.Now(),
	})
	if err != nil {
		return 0, err
	}
	if len(leases) == 0 {
		return 0, nil
	}
	works := make([]EmbeddingJobWork, 0, len(leases))
	for _, lease := range leases {
		if ctx.Err() != nil {
			w.releaseLease(lease)
			continue
		}
		work, err := w.queue.PrepareEmbeddingJob(ctx, lease)
		if err != nil {
			if errors.Is(err, ErrEmbeddingJobStale) {
				w.logger.Info("knowledge_embedding_job_canceled_stale", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID)
			} else {
				w.logger.Warn("knowledge_embedding_job_prepare_rejected", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID, "code", embedding.ErrorCode(err))
				w.releaseLease(lease)
			}
			continue
		}
		works = append(works, work)
	}
	if len(works) == 0 {
		return len(leases), nil
	}
	if ctx.Err() != nil {
		w.releaseWorks(works)
		return len(leases), nil
	}

	profile := works[0].Lease.Profile
	embedder, err := w.providers.ForProfile(profile)
	if err != nil {
		w.failWorks(ctx, works, embedding.ErrorCode(err), false)
		return len(leases), nil
	}

	texts := make([]string, len(works))
	for index, work := range works {
		texts[index] = work.Content
	}
	vectors, err := embedder.EmbedDocuments(ctx, texts)
	if err != nil {
		if ctx.Err() != nil {
			w.releaseWorks(works)
			return len(leases), nil
		}
		w.logger.Warn("knowledge_embedding_provider_failed", "profile_id", profile.ID, "provider", profile.Provider, "model", profile.Model, "job_count", len(works), "code", embedding.ErrorCode(err), "retryable", embedding.IsRetryable(err))
		w.failWorks(ctx, works, embedding.ErrorCode(err), embedding.IsRetryable(err))
		return len(leases), nil
	}
	validated, err := embedding.ValidateVectors(vectors, len(works))
	if err != nil {
		code := embedding.ErrorCode(err)
		w.logger.Warn("knowledge_embedding_provider_invalid_vectors", "profile_id", profile.ID, "provider", profile.Provider, "model", profile.Model, "job_count", len(works), "code", code)
		w.failWorks(ctx, works, code, false)
		return len(leases), nil
	}

	for index, work := range works {
		lease := work.Lease
		if ctx.Err() != nil {
			w.releaseWorks(works[index:])
			break
		}
		err := w.queue.CompleteEmbeddingJob(ctx, EmbeddingSuccessInput{
			JobID: lease.JobID, LeaseOwner: lease.LeaseOwner,
			FencingGeneration: lease.FencingGeneration, Vector: validated[index],
		})
		if err != nil {
			if errors.Is(err, ErrEmbeddingJobStale) {
				w.logger.Info("knowledge_embedding_job_canceled_stale", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID)
			} else {
				w.logger.Warn("knowledge_embedding_job_completion_rejected", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID, "code", embedding.ErrorCode(err))
				w.releaseLease(lease)
			}
			continue
		}
		w.logger.Info("knowledge_embedding_job_succeeded", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID, "attempts", lease.Attempts, "fencing_generation", lease.FencingGeneration)
	}
	return len(leases), nil
}

func (w *EmbeddingWorker) failWorks(ctx context.Context, works []EmbeddingJobWork, code string, retryable bool) {
	if code == "" || code == "EMBEDDING_INTERNAL" {
		code = "EMBEDDING_INTERNAL"
	}
	for index, work := range works {
		lease := work.Lease
		if ctx.Err() != nil {
			w.releaseWorks(works[index:])
			return
		}
		err := w.queue.FailEmbeddingJob(ctx, EmbeddingFailureInput{
			JobID: lease.JobID, LeaseOwner: lease.LeaseOwner,
			FencingGeneration: lease.FencingGeneration, FailureCode: code,
			Retryable: retryable, Now: w.options.Now(),
		})
		if err != nil {
			w.logger.Warn("knowledge_embedding_job_failure_rejected", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID, "code", code)
			w.releaseLease(lease)
		}
	}
}

func (w *EmbeddingWorker) releaseWorks(works []EmbeddingJobWork) {
	for _, work := range works {
		w.releaseLease(work.Lease)
	}
}

func (w *EmbeddingWorker) releaseLease(lease EmbeddingJobLease) {
	ctx, cancel := context.WithTimeout(context.Background(), w.options.ShutdownTimeout)
	defer cancel()
	err := w.queue.ReleaseEmbeddingJob(ctx, EmbeddingReleaseInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
	})
	if err != nil {
		w.logger.Warn("knowledge_embedding_job_release_failed", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID, "code", embedding.ErrorCode(err))
		return
	}
	w.logger.Info("knowledge_embedding_job_released", "job_id", lease.JobID, "chunk_id", lease.ChunkID, "profile_id", lease.Profile.ID)
}
