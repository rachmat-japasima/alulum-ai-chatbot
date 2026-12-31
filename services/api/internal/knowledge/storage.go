package knowledge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultMaxFileBytes             int64 = 25_000_000
	DefaultMaxMultipartRequestBytes int64 = 27_000_000
	DefaultMaxExtractionBytes       int64 = 5_242_880
	DefaultMaxExtractionRunes             = 1_200_000
	DefaultMaxExtractionJSONBytes   int64 = 12_582_912
	DefaultMaxUploadAttempts              = 3
	DefaultMaxChunkRunes                  = 1200
	DefaultMaxChunks                      = 1000
	DefaultMaxDOCXEntries                 = 500
	DefaultMaxDOCXEntryBytes        int64 = 20 * 1024 * 1024
	DefaultMaxDOCXTotalBytes        int64 = 50 * 1024 * 1024
	DefaultMaxImagePixels           int64 = 40_000_000
	DefaultMaxImageSidePX                 = 8192
	DefaultMaxPDFPages                    = 50
	DefaultMaxOCRPagesPerVersion          = 50
	DefaultOCRPageTimeout                 = 30 * time.Second
	DefaultOCRJobTimeout                  = 10 * time.Minute
	DefaultMaxOCRResponseBytes      int64 = 8 * 1024 * 1024
	DefaultOCRWorkerConcurrency           = 4
	DefaultOCRMaxWorkerReplicas           = 2
	DefaultBodyReadTimeout                = 120 * time.Second
	DefaultJobAttentionAfter              = 10 * time.Minute
	DefaultIdempotencyInProgressTTL       = 130 * time.Second
)

// ErrorCode values are the stable API and worker-facing contract codes owned by
// the affected layer. Error messages are safe to return without parser or
// filesystem details.
type ErrorCode string

const (
	CodeFileTooLarge             ErrorCode = "FILE_TOO_LARGE"
	CodeRequestTooLarge          ErrorCode = "REQUEST_TOO_LARGE"
	CodeUnsupportedFileType      ErrorCode = "UNSUPPORTED_FILE_TYPE"
	CodeInvalidFileEncoding      ErrorCode = "INVALID_FILE_ENCODING"
	CodeImagePixelLimit          ErrorCode = "IMAGE_PIXEL_LIMIT"
	CodeImageDecodeError         ErrorCode = "IMAGE_DECODE_ERROR"
	CodeExtractionTooLarge       ErrorCode = "EXTRACTION_TOO_LARGE"
	CodeExtractionEmpty          ErrorCode = "EXTRACTION_EMPTY"
	CodeExtractionChunkLimit     ErrorCode = "EXTRACTION_CHUNK_LIMIT"
	CodeSourceObjectNotFound     ErrorCode = "SOURCE_OBJECT_NOT_FOUND"
	CodeStorageUnavailable       ErrorCode = "STORAGE_UNAVAILABLE"
	CodeStorageIntegrityError    ErrorCode = "STORAGE_INTEGRITY_ERROR"
	CodeInvalidStorageKey        ErrorCode = CodeStorageIntegrityError
	CodeInvalidExtractionRequest ErrorCode = "INVALID_REQUEST"
)

// KnowledgeError wraps a stable contract code while keeping low-level causes
// available to errors.Is/errors.As without exposing them through Error().
type KnowledgeError struct {
	Code    ErrorCode
	message string
	details map[string]any
	cause   error
}

func (e *KnowledgeError) Error() string {
	if e == nil {
		return ""
	}
	return string(e.Code) + ": " + e.message
}

func (e *KnowledgeError) Unwrap() error { return e.cause }

func newKnowledgeError(code ErrorCode, message string, cause error) error {
	return &KnowledgeError{Code: code, message: message, cause: cause}
}

func newKnowledgeErrorWithDetails(code ErrorCode, message string, details map[string]any, cause error) error {
	return &KnowledgeError{Code: code, message: message, details: details, cause: cause}
}

// ErrorDetails returns safe contract details attached to a stable error.
func ErrorDetails(err error) map[string]any {
	var contractErr *KnowledgeError
	if !errors.As(err, &contractErr) {
		return nil
	}
	return contractErr.details
}

// ErrorCodeOf returns the stable code carried by an error.
func ErrorCodeOf(err error) (ErrorCode, bool) {
	var contractErr *KnowledgeError
	if !errors.As(err, &contractErr) {
		return "", false
	}
	return contractErr.Code, true
}

// ObjectStat contains retrieval metadata that does not require opening the
// object. PostgreSQL metadata remains authoritative for document MIME type.
type ObjectStat struct {
	Key          string
	Size         int64
	ModifiedTime time.Time
	Mode         fs.FileMode
}

// ObjectStore is the storage contract shared by API and worker code.
type ObjectStore interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Stat(ctx context.Context, key string) (ObjectStat, error)
}

// DeletableObjectStore is available to explicitly authorized cleanup paths.
// Ambiguous upload cleanup must not call Delete without committed-row proof.
type DeletableObjectStore interface {
	ObjectStore
	Delete(ctx context.Context, key string) error
}

// ObjectStoreHealthChecker is a read-only readiness probe for storage.
type ObjectStoreHealthChecker interface {
	Check(ctx context.Context) error
}

// DefaultObjectStoreCheckTimeout bounds each read-only storage health-check
// attempt.
const DefaultObjectStoreCheckTimeout = 3 * time.Second

// DefaultObjectStoreStartupTimeout bounds the total startup probe budget,
// including retries and backoff.
const DefaultObjectStoreStartupTimeout = 10 * time.Second

const (
	objectStoreStartupAttempts       = 3
	objectStoreStartupInitialBackoff = 250 * time.Millisecond
)

// CheckObjectStoreStartup runs a bounded read-only storage probe and fails
// closed when the store cannot prove availability. Transient failures are
// retried up to objectStoreStartupAttempts within timeout, with bounded
// exponential backoff and a per-attempt deadline; a persistent failure still
// returns the stable storage error vocabulary. Raw causes stay wrapped and are
// never exposed in the returned error message.
func CheckObjectStoreStartup(ctx context.Context, store ObjectStore, timeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	checker, ok := store.(ObjectStoreHealthChecker)
	if !ok {
		return storageUnavailable(errors.New("object store health check is unavailable"))
	}
	if timeout <= 0 {
		timeout = DefaultObjectStoreStartupTimeout
	}
	budgetCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var lastErr error
	backoff := objectStoreStartupInitialBackoff
	for attempt := 0; attempt < objectStoreStartupAttempts; attempt++ {
		if attempt > 0 {
			if err := waitObjectStoreRetry(budgetCtx, backoff); err != nil {
				lastErr = err
				break
			}
			backoff *= 2
		}
		checkCtx, cancelCheck := context.WithTimeout(budgetCtx, DefaultObjectStoreCheckTimeout)
		err := checker.Check(checkCtx)
		checkDone := checkCtx.Err()
		cancelCheck()
		if err == nil && checkDone == nil {
			return nil
		}
		if err == nil {
			err = checkDone
		}
		lastErr = err
		if budgetCtx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		if err := budgetCtx.Err(); err != nil {
			lastErr = err
		} else {
			lastErr = errors.New("object store health check failed")
		}
	}
	if _, ok := ErrorCodeOf(lastErr); ok {
		return lastErr
	}
	return storageUnavailable(lastErr)
}

func waitObjectStoreRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// IntakePolicy contains the exact v1 limits shared by validation and later
// configuration and HTTP layers.
type IntakePolicy struct {
	MaxFileBytes             int64
	MaxMultipartRequestBytes int64
	MaxExtractionBytes       int64
	MaxExtractionRunes       int
	MaxExtractionJSONBytes   int64
	MaxUploadAttempts        int
	MaxChunkRunes            int
	MaxChunks                int
	MaxDOCXEntries           int
	MaxDOCXEntryBytes        int64
	MaxDOCXTotalBytes        int64
	OCREnabled               bool
	MaxImagePixels           int64
	MaxImageSidePX           int
	MaxPDFPages              int
	MaxOCRPagesPerVersion    int
	OCRPageTimeout           time.Duration
	OCRJobTimeout            time.Duration
	MaxOCRResponseBytes      int64
	OCRConcurrency           int
	BodyReadTimeout          time.Duration
	JobAttentionAfter        time.Duration
	IdempotencyInProgressTTL time.Duration
}

func DefaultIntakePolicy() IntakePolicy {
	return IntakePolicy{
		MaxFileBytes:             DefaultMaxFileBytes,
		MaxMultipartRequestBytes: DefaultMaxMultipartRequestBytes,
		MaxExtractionBytes:       DefaultMaxExtractionBytes,
		MaxExtractionRunes:       DefaultMaxExtractionRunes,
		MaxExtractionJSONBytes:   DefaultMaxExtractionJSONBytes,
		MaxUploadAttempts:        DefaultMaxUploadAttempts,
		MaxChunkRunes:            DefaultMaxChunkRunes,
		MaxChunks:                DefaultMaxChunks,
		MaxDOCXEntries:           DefaultMaxDOCXEntries,
		MaxDOCXEntryBytes:        DefaultMaxDOCXEntryBytes,
		MaxDOCXTotalBytes:        DefaultMaxDOCXTotalBytes,
		MaxImagePixels:           DefaultMaxImagePixels,
		MaxImageSidePX:           DefaultMaxImageSidePX,
		MaxPDFPages:              DefaultMaxPDFPages,
		MaxOCRPagesPerVersion:    DefaultMaxOCRPagesPerVersion,
		OCRPageTimeout:           DefaultOCRPageTimeout,
		OCRJobTimeout:            DefaultOCRJobTimeout,
		MaxOCRResponseBytes:      DefaultMaxOCRResponseBytes,
		OCRConcurrency:           DefaultOCRWorkerConcurrency,
		BodyReadTimeout:          DefaultBodyReadTimeout,
		JobAttentionAfter:        DefaultJobAttentionAfter,
		IdempotencyInProgressTTL: DefaultIdempotencyInProgressTTL,
	}
}

func (p IntakePolicy) Validate() error {
	values := []struct {
		name  string
		value int64
	}{
		{"max file bytes", p.MaxFileBytes},
		{"max multipart request bytes", p.MaxMultipartRequestBytes},
		{"max extraction bytes", p.MaxExtractionBytes},
		{"max extraction JSON bytes", p.MaxExtractionJSONBytes},
		{"max DOCX entry bytes", p.MaxDOCXEntryBytes},
		{"max DOCX total bytes", p.MaxDOCXTotalBytes},
		{"max image pixels", p.MaxImagePixels},
		{"max OCR response bytes", p.MaxOCRResponseBytes},
	}
	for _, value := range values {
		if value.value <= 0 {
			return fmt.Errorf("knowledge %s must be positive", value.name)
		}
	}
	ints := []struct {
		name  string
		value int
	}{
		{"max extraction runes", p.MaxExtractionRunes},
		{"max upload attempts", p.MaxUploadAttempts},
		{"max chunk runes", p.MaxChunkRunes},
		{"max chunks", p.MaxChunks},
		{"max DOCX entries", p.MaxDOCXEntries},
		{"max image side px", p.MaxImageSidePX},
		{"max PDF pages", p.MaxPDFPages},
		{"max OCR pages per version", p.MaxOCRPagesPerVersion},
		{"OCR concurrency", p.OCRConcurrency},
	}
	for _, value := range ints {
		if value.value <= 0 {
			return fmt.Errorf("knowledge %s must be positive", value.name)
		}
	}
	if p.MaxMultipartRequestBytes <= p.MaxFileBytes {
		return errors.New("knowledge max multipart request bytes must exceed max file bytes")
	}
	if p.BodyReadTimeout <= 0 || p.JobAttentionAfter <= 0 || p.IdempotencyInProgressTTL <= 0 || p.OCRPageTimeout <= 0 || p.OCRJobTimeout <= 0 {
		return errors.New("knowledge timeouts must be positive")
	}
	if p.IdempotencyInProgressTTL < p.BodyReadTimeout+10*time.Second {
		return errors.New("knowledge idempotency TTL must provide at least 10s after the body read timeout")
	}
	return nil
}

func (p IntakePolicy) ValidateUploadFileSize(size int64) error {
	if size < 0 {
		return newKnowledgeError(CodeInvalidExtractionRequest, "The source size is invalid.", nil)
	}
	if size > p.MaxFileBytes {
		return newKnowledgeError(CodeFileTooLarge, "The source file is too large.", nil)
	}
	return nil
}

func (p IntakePolicy) ValidateMultipartSize(size int64) error {
	if size < 0 {
		return newKnowledgeError(CodeInvalidExtractionRequest, "The upload request size is invalid.", nil)
	}
	if size > p.MaxMultipartRequestBytes {
		return newKnowledgeError(CodeRequestTooLarge, "The upload form is too large.", nil)
	}
	return nil
}

func (p IntakePolicy) ValidateExtractionText(text string) error {
	if !utf8.ValidString(text) {
		return newKnowledgeError(CodeInvalidFileEncoding, "The extraction is not valid UTF-8.", nil)
	}
	if int64(len(text)) > p.MaxExtractionBytes {
		return newKnowledgeError(CodeExtractionTooLarge, "The extraction is too large.", nil)
	}
	if utf8.RuneCountInString(text) > p.MaxExtractionRunes {
		return newKnowledgeError(CodeExtractionTooLarge, "The extraction is too large.", nil)
	}
	if strings.TrimSpace(text) == "" {
		return newKnowledgeError(CodeExtractionEmpty, "The extraction is empty.", nil)
	}
	return nil
}

var objectKeyPattern = regexp.MustCompile(`^knowledge/[0-9a-f-]{36}/[0-9a-f-]{36}/v[0-9]{1,6}/[0-9a-f-]{36}\.[a-z0-9]{1,8}$`)

// ValidateObjectKey rejects traversal and non-opaque source identities before
// a filesystem adapter joins the key to its configured root.
func ValidateObjectKey(key string) error {
	if !objectKeyPattern.MatchString(key) || path.Clean(key) != key {
		return newKnowledgeError(CodeInvalidStorageKey, "The source object key is invalid.", nil)
	}
	return nil
}
