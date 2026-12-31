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
	if options.Concurrency <= 0 {
		options.Concurrency = DefaultOCRWorkerConcurrency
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
		policy.OCRPageTimeout = DefaultOCRPageTimeout
	}
	if policy.OCRJobTimeout <= 0 {
		policy.OCRJobTimeout = DefaultOCRJobTimeout
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &OCRWorker{
		queue: queue, objects: objects, provider: provider, tools: tools, policy: policy,
		options: options, logger: logger.With("worker_owner", options.Owner),
	}, nil
}

func (w *OCRWorker) Run(ctx context.Context) error {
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
			continue
		}
		w.processLease(ctx, lease)
	}
	return len(leases), nil
}

func (w *OCRWorker) processLease(parent context.Context, lease JobLease) {
	started := time.Now()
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
			return
		}
		if lost {
			w.logger.Warn("knowledge_ocr_worker_lease_lost",
				"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID)
			return
		}
		if timedOut {
			w.failLease(parent, lease, FailureOCRJobTimeout, false)
			return
		}
		code, retryable := ocrWorkerFailure(err, lease.Filename)
		w.logger.Warn("knowledge_ocr_worker_extraction_failed",
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
			"attempts", lease.Attempts, "max_attempts", lease.MaxAttempts,
			"fencing_generation", lease.FencingGeneration, "provider", OCRProviderDeepSeek,
			"operation", "tools_ocr_text_recognition", "failure_code", code,
			"retryable", retryable, "duration_ms", time.Since(started).Milliseconds())
		w.failLease(parent, lease, code, retryable)
		return
	}
	if lost {
		w.logger.Warn("knowledge_ocr_worker_lease_lost",
			"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID)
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
	pageCount, embedded, ocrPages := 0, 0, 0
	if result.Media != nil {
		pageCount, embedded, ocrPages = result.Media.PageCount, result.Media.EmbeddedTextPages, result.Media.OCRPages
	}
	var inputTokens, outputTokens int64
	if result.OCR != nil {
		inputTokens, outputTokens = result.OCR.InputTokens, result.OCR.OutputTokens
	}
	w.logger.Info("knowledge_ocr_worker_extraction_succeeded",
		"job_id", lease.JobID, "version_id", lease.VersionID, "document_id", lease.DocumentID,
		"attempts", lease.Attempts, "fencing_generation", lease.FencingGeneration,
		"extractor", extractorName(info.Format), "provider", OCRProviderDeepSeek,
		"operation", "tools_ocr_text_recognition", "page_count", pageCount,
		"embedded_pages", embedded, "ocr_pages", ocrPages,
		"duration_ms", time.Since(started).Milliseconds(),
		"input_tokens", inputTokens, "output_tokens", outputTokens,
		"char_count", summary.ExtractionCharCount)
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

// ocrWorkerFailure maps every failure path to one of the 24 stable codes.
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
