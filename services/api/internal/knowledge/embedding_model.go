package knowledge

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
)

const (
	EmbeddingCandidatePool       = 20
	EmbeddingRRFK                = 60
	EmbeddingMaxAttemptsLimit    = 5
	EmbeddingDefaultBatch        = 16
	EmbeddingDefaultLease        = 60 * time.Second
	EmbeddingDefaultInterval     = 2 * time.Second
	EmbeddingDefaultShutdown     = 10 * time.Second
	EmbeddingRetryBaseDelay      = 5 * time.Second
	EmbeddingRetryMaximumDelay   = 5 * time.Minute
	EmbeddingDefaultVectorBudget = 2 * time.Second
	hnswEFSearch                 = 40
)

type EmbeddingJobLease struct {
	JobID             uuid.UUID
	ChunkID           uuid.UUID
	Profile           embedding.Profile
	ContentSHA256     string
	Attempts          int
	MaxAttempts       int
	LeaseOwner        string
	LeaseExpiresAt    time.Time
	FencingGeneration int64
}

type EmbeddingJobWork struct {
	Lease   EmbeddingJobLease
	Content string
}

type ClaimEmbeddingJobsInput struct {
	LeaseOwner string
	Limit      int
	LeaseFor   time.Duration
	Now        time.Time
	ProfileID  *uuid.UUID
}

type EmbeddingSuccessInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	Vector            []float32
}

type EmbeddingFailureInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
	FailureCode       string
	Retryable         bool
	Now               time.Time
}

type EmbeddingReleaseInput struct {
	JobID             uuid.UUID
	LeaseOwner        string
	FencingGeneration int64
}

type EmbeddingBackfillInput struct {
	ProfileID   uuid.UUID
	DryRun      bool
	MaxAttempts int
}

type EmbeddingBackfillResult struct {
	ProfileID       uuid.UUID `json:"profile_id"`
	Provider        string    `json:"provider"`
	Model           string    `json:"model"`
	DryRun          bool      `json:"dry_run"`
	EligibleChunks  int       `json:"eligible_chunks"`
	ExistingVectors int       `json:"existing_vectors"`
	ActiveJobs      int       `json:"active_jobs"`
	PendingChunks   int       `json:"pending_chunks"`
	Enqueued        int       `json:"enqueued"`
	EstimatedTokens int64     `json:"estimated_tokens"`
}

type EmbeddingProfileStatus struct {
	ProfileID        uuid.UUID  `json:"profile_id"`
	Provider         string     `json:"provider"`
	Model            string     `json:"model"`
	Role             string     `json:"role"`
	Status           string     `json:"status"`
	EligibleChunks   int        `json:"eligible_chunks"`
	VectorizedChunks int        `json:"vectorized_chunks"`
	Coverage         float64    `json:"coverage"`
	QueuedJobs       int        `json:"queued_jobs"`
	LeasedJobs       int        `json:"leased_jobs"`
	SucceededJobs    int        `json:"succeeded_jobs"`
	FailedJobs       int        `json:"failed_jobs"`
	CancelledJobs    int        `json:"cancelled_jobs"`
	OldestQueuedAt   *time.Time `json:"oldest_queued_at,omitempty"`
	LastErrorCode    *string    `json:"last_error_code,omitempty"`
}

type EmbeddingStatusResult struct {
	GeneratedAt time.Time                `json:"generated_at"`
	Profiles    []EmbeddingProfileStatus `json:"profiles"`
}

type RequeueEmbeddingInput struct {
	ProfileID uuid.UUID
}

type RequeueEmbeddingResult struct {
	ProfileID uuid.UUID `json:"profile_id"`
	Requeued  int64     `json:"requeued"`
}

func embeddingRetryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	delay := EmbeddingRetryBaseDelay << (attempts - 1)
	if delay <= 0 || delay > EmbeddingRetryMaximumDelay {
		return EmbeddingRetryMaximumDelay
	}
	return delay
}

func decodeEmbeddingProfileRow(row embeddingProfileRow) (embedding.Profile, error) {
	profile := embedding.Profile{
		ID: row.ID.String(), Provider: row.Provider, Model: row.Model,
		Dimension: row.Dimension, Role: row.Role, AdapterVersion: row.AdapterVersion,
		Settings: json.RawMessage(append([]byte(nil), row.Settings...)),
	}
	if err := profile.ParseSettings(); err != nil {
		return embedding.Profile{}, err
	}
	return profile, nil
}

type embeddingProfileRow struct {
	ID             uuid.UUID
	Provider       string
	Model          string
	Dimension      int
	Role           string
	Status         string
	AdapterVersion string
	Settings       []byte
}

func validEmbeddingProfileID(id uuid.UUID) bool {
	return id != uuid.Nil
}

type EmbeddingJobQueue interface {
	ClaimEmbeddingJobs(ctx context.Context, input ClaimEmbeddingJobsInput) ([]EmbeddingJobLease, error)
	PrepareEmbeddingJob(ctx context.Context, lease EmbeddingJobLease) (EmbeddingJobWork, error)
	CompleteEmbeddingJob(ctx context.Context, input EmbeddingSuccessInput) error
	FailEmbeddingJob(ctx context.Context, input EmbeddingFailureInput) error
	ReleaseEmbeddingJob(ctx context.Context, input EmbeddingReleaseInput) error
}
