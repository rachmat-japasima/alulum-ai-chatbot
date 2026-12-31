package knowledge

import (
	"errors"
	"time"
)

// MediaFailure carries an exact persisted failure code from the PDF/OCR
// pipeline. Retryable is always false for provider/page/PDF failures at the job
// level so earlier pages are never OCR'd twice.
type MediaFailure struct {
	Code       string
	Retryable  bool
	RetryAfter time.Duration
	Cause      error
}

func (e *MediaFailure) Error() string {
	if e == nil {
		return ""
	}
	return e.Code
}

func (e *MediaFailure) Unwrap() error { return e.Cause }

func mediaFailure(code string, cause error) error {
	return &MediaFailure{Code: code, Cause: cause}
}

func retryableMediaFailure(code string, retryAfter time.Duration, cause error) *MediaFailure {
	return &MediaFailure{Code: code, Retryable: true, RetryAfter: retryAfter, Cause: cause}
}

// FailureCodeOf returns the stable failure code carried by media/OCR errors.
func FailureCodeOf(err error) (string, bool) {
	var failure *MediaFailure
	if errors.As(err, &failure) {
		return failure.Code, true
	}
	return "", false
}
