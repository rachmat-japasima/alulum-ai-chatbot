package knowledge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/observability"
)

const (
	DefaultOCRWorkerInterval        = 2 * time.Second
	DefaultOCRWorkerLease           = 60 * time.Second
	DefaultOCRWorkerHeartbeat       = 20 * time.Second
	DefaultOCRWorkerShutdownTimeout = 40 * time.Second
)

type OCRWorkerOptions struct {
	Owner             string
	Lease             time.Duration
	HeartbeatInterval time.Duration
	Interval          time.Duration
	ShutdownTimeout   time.Duration
	Concurrency       int
	Now               func() time.Time
	Metrics           *observability.WorkerTracker
	OCRMetrics        *observability.OCRMetrics
}

// OCRQueueState is the bounded aggregate of queued OCR jobs sampled each poll
// cycle. It carries no job or document identifiers.
type OCRQueueState struct {
	Depth  int
	MaxAge time.Duration
}

// OCRQueueSampler is optional on JobQueue so lightweight fakes can omit queue
// sampling; the real coordinator implements it.
type OCRQueueSampler interface {
	SampleOCRQueue(context.Context, time.Time) (OCRQueueState, error)
}

// OCRWorker claims one OCR job per process, runs bounded page OCR, renews the
// lease, and commits only complete, reviewed-before-publish extraction.
type OCRWorker struct {
	queue    JobQueue
	objects  ObjectStore
	provider OCRProvider
	tools    PDFTools
	policy   IntakePolicy
	options  OCRWorkerOptions
	logger   *slog.Logger
}

func NewOCRWorker(queue JobQueue, objects ObjectStore, provider OCRProvider, tools PDFTools, policy IntakePolicy, options OCRWorkerOptions, logger *slog.Logger) (*OCRWorker, error) {
	if queue == nil {
		return nil, errors.New("ocr worker requires a job queue")
	}
	if options.Owner == "" || strings.TrimSpace(options.Owner) != options.Owner {
		return nil, errors.New("ocr worker owner must be a non-empty stable identity")
	}
	if options.Lease <= 0 || options.Interval <= 0 {
		return nil, errors.New("ocr worker lease and interval must be positive")
	}
	if options.HeartbeatInterval <= 0 {
		options.HeartbeatInterval = DefaultOCRWorkerHeartbeat
	}
	if options.ShutdownTimeout <= 0 {
		options.ShutdownTimeout = DefaultOCRWorkerShutdownTimeout
	}
	identity := providerIdentity(provider)
	defaultConcurrency := DefaultOCRWorkerConcurrency
	if identity != nil && identity.ProviderName() == OCRProviderNameNeuralwatt {
		defaultConcurrency = DefaultOCRNeuralwattConcurrency
	}
	if options.Concurrency <= 0 {
		options.Concurrency = defaultConcurrency
	}
	if options.Concurrency > DefaultOCRWorkerConcurrency {
		return nil, errors.New("ocr worker concurrency must not exceed 4")
	}
	if options.Now == nil {
		options.Now = func() time.Time { return time.Now().UTC() }
	}
	if policy.MaxFileBytes <= 0 {
		policy = DefaultIntakePolicy()
	}
	if policy.OCRPageTimeout <= 0 {
		if identity != nil && identity.ProviderName() == OCRProviderNameNeuralwatt && identity.PageTimeoutValue() > 0 {
			policy.OCRPageTimeout = identity.PageTimeoutValue()
		} else {
			policy.OCRPageTimeout = DefaultOCRPageTimeout
		}
	}
	if policy.OCRJobTimeout <= 0 {
		if identity != nil && identity.ProviderName() == OCRProviderNameNeuralwatt {
			policy.OCRJobTimeout = DefaultOCRNeuralwattJob
		} else {
			policy.OCRJobTimeout = DefaultOCRJobTimeout
		}
	}
	if logger == nil {
		logger = slog.Default()
	}
	if provider != nil && options.OCRMetrics != nil {
		provider = &metricsOCRProvider{next: provider, metrics: options.OCRMetrics}
	}
	return &OCRWorker{
		queue: queue, objects: objects, provider: provider, tools: tools, policy: policy,
		options: options, logger: logger.With("worker_owner", options.Owner),
	}, nil
}

func (w *OCRWorker) Run(ctx context.Context) error {
	w.options.Metrics.Start()
	w.logger.Info("knowledge_ocr_worker_started", "lease_seconds", int(w.options.Lease.Seconds()), "interval_seconds", int(w.options.Interval.Seconds()), "concurrency", w.options.Concurrency)
	for {
		if ctx.Err() != nil {
			w.logger.Info("knowledge_ocr_worker_stopped")
			return nil
		}
		claimed, err := w.ProcessBatch(ctx)
		if ctx.Err() != nil {
			w.logger.Info("knowledge_ocr_worker_stopped")
			return nil
		}
		w.options.Metrics.Record(claimed, err)
		if err != nil {
			w.logger.Error("knowledge_ocr_worker_claim_failed", "code", stableErrorCode(err))
		}
		if claimed > 0 && err == nil {
			continue
		}
		if !waitForNextPoll(ctx, w.options.Interval) {
			w.logger.Info("knowledge_ocr_worker_stopped")
			return nil
		}
	}
}

func (w *OCRWorker) ProcessBatch(ctx context.Context) (int, error) {
	w.sampleQueue(ctx)
	leases, err := w.queue.Claim(ctx, ClaimJobsInput{
		LeaseOwner: w.options.Owner, Kind: JobKindOCR, Limit: 1,
		LeaseFor: w.options.Lease, Now: w.options.Now(),
	})
	if err != nil {
		return 0, err
	}
	for _, lease := range leases {
		if ctx.Err() != nil {
			w.releaseOnShutdown(lease)
			w.recordJob("cancelled", time.Time{})
			continue
		}
		w.processLease(ctx, lease)
	}
	return len(leases), nil
}

func (w *OCRWorker) processLease(parent context.Context, lease JobLease) {
	started := time.Now()
	outcome := "failed"
	defer func() { w.recordJob(outcome, started) }()
	if !w.policy.OCREnabled {
		w.failLease(parent, lease, FailureOCRDisabled, false)
		return
	}
	jobTimeout := w.policy.OCRJobTimeout
	if jobTimeout <= 0 {
		jobTimeout = DefaultOCRJobTimeout
	}
	jobCtx, cancel := context.WithTimeout(parent, jobTimeout)
	defer cancel()
	jobCtx = withOCRJobScope(jobCtx, lease.JobID, lease.VersionID)
	var leaseLostAtomic atomic.Bool
	heartbeatDone := make(chan struct{})
	if renewer, ok := w.queue.(LeaseRenewer); ok && w.options.HeartbeatInterval > 0 {
		go func() {
			ticker := time.NewTicker(w.options.HeartbeatInterval)
			defer ticker.Stop()
			for {
				select {
				case <-heartbeatDone:
					return
				case <-jobCtx.Done():
					return
				case <-ticker.C:
					if _, err := renewer.RenewLease(jobCtx, RenewLeaseInput{
						JobID: lease.JobID, LeaseOwner: lease.LeaseOwner,
						FencingGeneration: lease.FencingGeneration, LeaseFor: w.options.Lease,
					}); err != nil {
						leaseLostAtomic.Store(true)
						cancel()
						return
					}
				}
			}
		}()
	}
	result, info, err := w.extract(jobCtx, lease)
	lost := leaseLostAtomic.Load()
	timedOut := errors.Is(jobCtx.Err(), context.DeadlineExceeded)
	cancel()
	close(heartbeatDone)
	if err != nil {
		if parent.Err() != nil {
			w.releaseOnShutdown(lease)
			outcome = "cancelled"
			return
		}
		if lost {
			w.logger.Warn("knowledge_ocr_worker_lease_lost",
				"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID)
			outcome = "cancelled"
			return
		}
		if timedOut {
			w.failLease(parent, lease, FailureOCRJobTimeout, false)
			return
		}
		code, retryable := ocrWorkerFailure(err, lease.Filename)
		logArgs := []any{
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
			"attempts", lease.Attempts, "max_attempts", lease.MaxAttempts,
			"fencing_generation", lease.FencingGeneration,
		}
		logArgs = append(logArgs, w.providerLogFields()...)
		logArgs = append(logArgs, "failure_code", code,
			"retryable", retryable, "duration_ms", time.Since(started).Milliseconds())
		w.logger.Warn("knowledge_ocr_worker_extraction_failed", logArgs...)
		w.failLease(parent, lease, code, retryable)
		return
	}
	if lost {
		w.logger.Warn("knowledge_ocr_worker_lease_lost",
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID)
		outcome = "cancelled"
		return
	}
	metadata := ExtractionMetadata{Media: result.Media, OCR: result.OCR}
	summary, err := w.queue.Complete(parent, ExtractSuccessInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
		Text: result.Text, Metadata: metadata, Extractor: extractorName(info.Format),
		ExtractorVersion: WorkerExtractorVersion, Warnings: result.Warnings,
	})
	if err != nil {
		w.logger.Warn("knowledge_ocr_worker_completion_rejected",
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
			"fencing_generation", lease.FencingGeneration, "code", stableErrorCode(err))
		return
	}
	outcome = "succeeded"
	pageCount, embedded, ocrPages := 0, 0, 0
	if result.Media != nil {
		pageCount, embedded, ocrPages = result.Media.PageCount, result.Media.EmbeddedTextPages, result.Media.OCRPages
		w.options.OCRMetrics.RecordPages("embedded", embedded)
	}
	var inputTokens, outputTokens int64
	if result.OCR != nil {
		inputTokens, outputTokens = result.OCR.InputTokens, result.OCR.OutputTokens
	}
	logArgs := []any{
		"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
		"attempts", lease.Attempts, "fencing_generation", lease.FencingGeneration,
		"extractor", extractorName(info.Format),
	}
	logArgs = append(logArgs, w.providerLogFields()...)
	logArgs = append(logArgs, "page_count", pageCount,
		"embedded_pages", embedded, "ocr_pages", ocrPages,
		"duration_ms", time.Since(started).Milliseconds(),
		"input_tokens", inputTokens, "output_tokens", outputTokens,
		"char_count", summary.ExtractionCharCount)
	if result.OCR != nil && result.OCR.Provider == OCRProviderNameNeuralwatt {
		logArgs = append(logArgs,
			"cached_input_tokens", derefInt64(result.OCR.CachedInputTokens),
			"estimated_cost_usd", derefFloat64(result.OCR.EstimatedCostUSD))
		if result.OCR.EnergyJoules != nil {
			logArgs = append(logArgs, "energy_joules", *result.OCR.EnergyJoules)
		}
	}
	w.logger.Info("knowledge_ocr_worker_extraction_succeeded", logArgs...)
}

func (w *OCRWorker) failLease(ctx context.Context, lease JobLease, code string, retryable bool) {
	if err := w.queue.Fail(ctx, ExtractFailureInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
		FailureCode: code, Retryable: retryable,
	}); err != nil {
		w.logger.Warn("knowledge_ocr_worker_failure_write_rejected",
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
			"fencing_generation", lease.FencingGeneration, "code", stableErrorCode(err))
	}
}

func (w *OCRWorker) extract(ctx context.Context, lease JobLease) (PDFExtractionResult, SourceInfo, error) {
	if w.objects == nil {
		return PDFExtractionResult{}, SourceInfo{}, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", nil)
	}
	reader, size, err := w.objects.Open(ctx, lease.ObjectKey)
	if err != nil {
		return PDFExtractionResult{}, SourceInfo{}, err
	}
	defer func() { _ = reader.Close() }()
	if lease.SizeBytes != nil && *lease.SizeBytes != size {
		return PDFExtractionResult{}, SourceInfo{}, newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", nil)
	}
	limit := w.policy.MaxFileBytes
	if limit <= 0 {
		limit = DefaultMaxFileBytes
	}
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return PDFExtractionResult{}, SourceInfo{}, ctx.Err()
		}
		return PDFExtractionResult{}, SourceInfo{}, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", err)
	}
	if int64(len(data)) > limit {
		return PDFExtractionResult{}, SourceInfo{}, newKnowledgeError(CodeFileTooLarge, "The source file is too large.", nil)
	}
	if int64(len(data)) != size {
		return PDFExtractionResult{}, SourceInfo{}, newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", nil)
	}
	info, err := inspectSourceType(lease.Filename, lease.MIMEType, w.policy)
	if err != nil {
		return PDFExtractionResult{}, SourceInfo{}, err
	}
	if err := ctx.Err(); err != nil {
		return PDFExtractionResult{}, SourceInfo{}, err
	}
	switch info.Format {
	case FormatPNG, FormatJPG, FormatWEBP:
		result, err := ExtractImage(ctx, data, info, w.provider, w.policy)
		return result, info, err
	case FormatPDF:
		result, err := ExtractPDF(ctx, data, w.tools, w.provider, w.policy, w.options.Concurrency)
		return result, info, err
	default:
		return PDFExtractionResult{}, info, unsupportedFileType(nil)
	}
}

func (w *OCRWorker) releaseOnShutdown(lease JobLease) {
	ctx, cancel := context.WithTimeout(context.Background(), w.options.ShutdownTimeout)
	defer cancel()
	err := w.queue.Release(ctx, ExtractReleaseInput{
		JobID: lease.JobID, LeaseOwner: lease.LeaseOwner, FencingGeneration: lease.FencingGeneration,
	})
	if err != nil {
		w.logger.Warn("knowledge_ocr_worker_shutdown_release_failed",
			"job_id", lease.JobID, "version_id", lease.VersionID, "code", stableErrorCode(err))
		return
	}
	w.logger.Info("knowledge_ocr_worker_shutdown_released", "job_id", lease.JobID, "version_id", lease.VersionID)
}

// ocrWorkerFailure maps every failure path to one of the 26 stable codes.
// PDF and provider failures are terminal at the job level; only storage/before
// provider work errors retry within the existing three-attempt budget.
func ocrWorkerFailure(err error, filename string) (string, bool) {
	if code, ok := FailureCodeOf(err); ok {
		return code, false
	}
	code, ok := ErrorCodeOf(err)
	if !ok {
		if errors.Is(err, context.DeadlineExceeded) {
			return FailureOCRJobTimeout, false
		}
		return FailureInternal, true
	}
	switch code {
	case CodeUnsupportedFileType:
		if strings.EqualFold(path.Ext(filename), ".pdf") {
			return FailurePDFCorrupt, false
		}
		return FailureImageDecodeError, false
	case CodeImagePixelLimit, CodeImageDecodeError:
		return FailureImageDecodeError, false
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
	default:
		return FailureInternal, true
	}
}

func (w *OCRWorker) recordJob(result string, started time.Time) {
	if started.IsZero() {
		w.options.OCRMetrics.RecordJob(result, 0)
		return
	}
	w.options.OCRMetrics.RecordJob(result, time.Since(started))
}

func (w *OCRWorker) sampleQueue(ctx context.Context) {
	if w.options.OCRMetrics == nil {
		return
	}
	sampler, ok := w.queue.(OCRQueueSampler)
	if !ok {
		return
	}
	state, err := sampler.SampleOCRQueue(ctx, w.options.Now())
	if err != nil {
		return
	}
	w.options.OCRMetrics.SetQueue(state.Depth, state.MaxAge)
}

type metricsOCRProvider struct {
	next    OCRProvider
	metrics *observability.OCRMetrics
}

func (p *metricsOCRProvider) RecognizePage(ctx context.Context, in OCRPageInput) (result OCRPageResult, err error) {
	started := time.Now()
	p.metrics.BeginRequest()
	defer func() {
		p.metrics.EndRequest()
		p.metrics.RecordRequest(ocrRequestResult(err), time.Since(started))
		if err != nil {
			p.metrics.RecordPages("ocr_failed", 1)
			return
		}
		if strings.TrimSpace(result.Text) == "" {
			p.metrics.RecordPages("ocr_empty", 1)
		} else {
			p.metrics.RecordPages("ocr_succeeded", 1)
		}
		p.metrics.AddBilledPages(result.PageCount)
	}()
	return p.next.RecognizePage(ctx, in)
}

func ocrRequestResult(err error) string {
	if err == nil {
		return "success"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	code, ok := FailureCodeOf(err)
	if !ok {
		return "invalid"
	}
	switch code {
	case FailureOCRTimeout, FailureOCRJobTimeout:
		return "timeout"
	case FailureOCRRateLimited:
		return "rate_limited"
	case FailureOCRUpstream:
		return "upstream"
	case FailureOCRContentBlocked:
		return "blocked"
	case FailureOCRAuthFailed:
		return "auth"
	case FailureOCRTierMismatch:
		return "tier_mismatch"
	case FailureOCRCostLimit:
		return "cost_limit"
	default:
		return "invalid"
	}
}

func (w *OCRWorker) providerLogFields() []any {
	providerName := OCRProviderDeepSeek
	operation := OCRProviderOperationDeepSeek
	identity := providerIdentity(w.provider)
	if identity != nil {
		providerName = identity.ProviderName()
		operation = identity.OperationName()
	}
	fields := []any{"provider", providerName, "operation", operation}
	if providerName == OCRProviderNameNeuralwatt && identity != nil {
		fields = append(fields, "model", identity.ModelName(), "service_tier", identity.ServiceTierName())
	}
	return fields
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func derefFloat64(value *float64) float64 {
	if value == nil {
		return 0
	}
	return *value
}
