package knowledge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

const (
	DefaultWorkerInterval        = 2 * time.Second
	DefaultWorkerBatch           = 5
	DefaultWorkerLease           = 60 * time.Second
	DefaultWorkerShutdownTimeout = 10 * time.Second
	WorkerExtractorVersion       = "1"
)

// JobQueue is the K3 job surface the worker drives. JobCoordinator implements
// it. The worker never writes job or version rows directly.
type JobQueue interface {
	Claim(context.Context, ClaimJobsInput) ([]JobLease, error)
	Complete(context.Context, ExtractSuccessInput) (VersionSummary, error)
	Fail(context.Context, ExtractFailureInput) error
	Release(context.Context, ExtractReleaseInput) error
}

// WorkerOptions carries the bounded polling and lease settings from
// KNOWLEDGE_WORKER_* configuration.
type WorkerOptions struct {
	Owner           string
	Batch           int
	Lease           time.Duration
	Interval        time.Duration
	ShutdownTimeout time.Duration
	Now             func() time.Time
	Metrics         *observability.WorkerTracker
}

// Worker claims extraction jobs, opens their source through the ObjectStore,
// extracts supported formats, and commits success or failure through K3. It
// logs only stable identifiers and codes: never object keys, filesystem paths,
// parser internals, or extracted content.
type Worker struct {
	queue   JobQueue
	objects ObjectStore
	policy  IntakePolicy
	options WorkerOptions
	logger  *slog.Logger
	metrics *observability.WorkerTracker
}

func NewWorker(queue JobQueue, objects ObjectStore, policy IntakePolicy, options WorkerOptions, logger *slog.Logger) (*Worker, error) {
	if queue == nil {
		return nil, errors.New("knowledge worker requires a job queue")
	}
	if options.Owner == "" || strings.TrimSpace(options.Owner) != options.Owner {
		return nil, errors.New("knowledge worker owner must be a non-empty stable identity")
	}
	if options.Batch < 1 || options.Batch > 100 {
		return nil, errors.New("knowledge worker batch must be between 1 and 100")
	}
	if options.Lease <= 0 || options.Interval <= 0 {
		return nil, errors.New("knowledge worker lease and interval must be positive")
	}
	if options.ShutdownTimeout <= 0 {
		options.ShutdownTimeout = DefaultWorkerShutdownTimeout
	}
	if options.Now == nil {
		options.Now = func() time.Time { return time.Now().UTC() }
	}
	if policy.MaxFileBytes <= 0 {
		policy = DefaultIntakePolicy()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{
		queue:   queue,
		objects: objects,
		policy:  policy,
		options: options,
		logger:  logger.With("worker_owner", options.Owner),
		metrics: options.Metrics,
	}, nil
}

// DefaultWorkerOwner derives a stable-per-process identity. Deployments can
// pin KNOWLEDGE_WORKER_OWNER when a reusable identity is required.
func DefaultWorkerOwner() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "knowledge-worker"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}

// Run polls until the context is cancelled. It never claims twice for one
// lease and releases a claimed job back to the queue on shutdown.
func (w *Worker) Run(ctx context.Context) error {
	w.metrics.Start()
	w.logger.Info("knowledge_worker_started", "batch", w.options.Batch, "lease_seconds", int(w.options.Lease.Seconds()), "interval_seconds", int(w.options.Interval.Seconds()))
	for {
		if ctx.Err() != nil {
			w.logger.Info("knowledge_worker_stopped")
			return nil
		}
		claimed, err := w.ProcessBatch(ctx)
		if ctx.Err() != nil {
			w.logger.Info("knowledge_worker_stopped")
			return nil
		}
		w.metrics.Record(claimed, err)
		if err != nil {
			w.logger.Error("knowledge_worker_claim_failed", "code", stableErrorCode(err), "error", err)
		}
		if claimed > 0 && err == nil {
			continue
		}
		if !waitForNextPoll(ctx, w.options.Interval) {
			w.logger.Info("knowledge_worker_stopped")
			return nil
		}
	}
}

// ProcessBatch claims at most one bounded batch and processes each lease. It is
// exported so operators and tests can drive one deterministic pass.
func (w *Worker) ProcessBatch(ctx context.Context) (int, error) {
	leases, err := w.queue.Claim(ctx, ClaimJobsInput{
		LeaseOwner: w.options.Owner,
		Limit:      w.options.Batch,
		LeaseFor:   w.options.Lease,
		Now:        w.options.Now(),
	})
	if err != nil {
		return 0, err
	}
	for _, lease := range leases {
		if ctx.Err() != nil {
			w.releaseOnShutdown(lease)
			continue
		}
		w.processLease(ctx, lease)
	}
	return len(leases), nil
}

func (w *Worker) processLease(ctx context.Context, lease JobLease) {
	result, err := w.extract(ctx, lease)
	if err != nil {
		if ctx.Err() != nil {
			w.releaseOnShutdown(lease)
			return
		}
		failureCode, retryable := workerFailure(err, lease.Filename)
		w.logger.Warn("knowledge_worker_extraction_failed",
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
			"attempts", lease.Attempts, "max_attempts", lease.MaxAttempts,
			"fencing_generation", lease.FencingGeneration, "failure_code", failureCode, "retryable", retryable)
		if failErr := w.queue.Fail(ctx, ExtractFailureInput{
			JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
			FailureCode: failureCode, Retryable: retryable,
		}); failErr != nil {
			w.logWriteRejected("knowledge_worker_failure_write_rejected", lease, failErr)
		}
		return
	}

	summary, err := w.queue.Complete(ctx, ExtractSuccessInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
		Text: result.Text, Extractor: extractorName(result.Format), ExtractorVersion: WorkerExtractorVersion,
	})
	if err != nil {
		w.logWriteRejected("knowledge_worker_completion_rejected", lease, err)
		return
	}
	w.logger.Info("knowledge_worker_extraction_succeeded",
		"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
		"attempts", lease.Attempts, "fencing_generation", lease.FencingGeneration,
		"extractor", extractorName(result.Format), "char_count", summary.ExtractionCharCount)
}

func (w *Worker) logWriteRejected(message string, lease JobLease, err error) {
	// A rejected write is either a fenced lease (archive, reclaim, or shutdown)
	// or a transient database failure. The lease stays with PostgreSQL; no
	// second write is attempted here.
	level := w.logger.Warn
	if code := stableErrorCode(err); code == "REVISION_CONFLICT" {
		level(message,
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
			"fencing_generation", lease.FencingGeneration, "code", code)
		return
	}
	level(message,
		"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
		"fencing_generation", lease.FencingGeneration, "code", stableErrorCode(err), "error", err)
}

func (w *Worker) extract(ctx context.Context, lease JobLease) (ExtractionResult, error) {
	if w.objects == nil {
		return ExtractionResult{}, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", nil)
	}
	reader, size, err := w.objects.Open(ctx, lease.ObjectKey)
	if err != nil {
		return ExtractionResult{}, err
	}
	defer reader.Close()
	if lease.SizeBytes != nil && *lease.SizeBytes != size {
		return ExtractionResult{}, newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", nil)
	}

	limit := w.policy.MaxFileBytes
	if limit <= 0 {
		limit = DefaultMaxFileBytes
	}
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ExtractionResult{}, newKnowledgeError(CodeInvalidExtractionRequest, "The extraction request was cancelled.", ctxErr)
		}
		return ExtractionResult{}, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", err)
	}
	if int64(len(data)) > limit {
		return ExtractionResult{}, newKnowledgeError(CodeFileTooLarge, "The source file is too large.", nil)
	}
	if int64(len(data)) != size {
		return ExtractionResult{}, newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", nil)
	}
	return ExtractSourceWithPolicy(ctx, SourceInput{
		Filename:            lease.Filename,
		DeclaredContentType: lease.MIMEType,
		Size:                int64(len(data)),
		Reader:              bytes.NewReader(data),
	}, w.policy)
}

// releaseOnShutdown returns a claimed lease to the queue without completing it
// or consuming an attempt. The job identity is stable, so no duplicate
// extraction is created.
func (w *Worker) releaseOnShutdown(lease JobLease) {
	ctx, cancel := context.WithTimeout(context.Background(), w.options.ShutdownTimeout)
	defer cancel()
	err := w.queue.Release(ctx, ExtractReleaseInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
	})
	if err != nil {
		w.logger.Warn("knowledge_worker_shutdown_release_failed",
			"job_id", lease.JobID, "version_id", lease.VersionID, "code", stableErrorCode(err))
		return
	}
	w.logger.Info("knowledge_worker_shutdown_released", "job_id", lease.JobID, "version_id", lease.VersionID)
}

func waitForNextPoll(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func extractorName(format SourceFormat) string {
	return string(format) + "-v1"
}

// workerFailure maps a stable extraction or storage error to the worker-facing
// failure vocabulary exactly once. Permanent errors fail the version and finish
// the job; transient errors stay inside the three-attempt budget.
func workerFailure(err error, filename string) (string, bool) {
	code, _ := ErrorCodeOf(err)
	switch code {
	case CodeUnsupportedFileType:
		// K2 classifies a malformed DOCX container as unsupported. For a DOCX
		// source that is corruption, not an unsupported format.
		if strings.EqualFold(path.Ext(filename), ".docx") {
			return FailureExtractCorrupt, false
		}
		return FailureUnsupportedType, false
	case CodeInvalidFileEncoding:
		return FailureExtractCorrupt, false
	case CodeExtractionEmpty:
		return FailureExtractEmpty, false
	case CodeFileTooLarge, CodeExtractionTooLarge:
		return FailureExtractTooLarge, false
	case CodeSourceObjectNotFound, CodeStorageUnavailable:
		return FailureSourceUnavailable, true
	case CodeStorageIntegrityError:
		return FailureExtractCorrupt, false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return FailureInternal, true
	}
	return FailureInternal, true
}

func stableErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if code, ok := DomainErrorCode(err); ok {
		return code
	}
	if code, ok := ErrorCodeOf(err); ok {
		return string(code)
	}
	return "UNKNOWN"
}

var _ JobQueue = (*JobCoordinator)(nil)
