package knowledge

import (
	"context"
	"time"
)

// JobCoordinator is the K4-facing surface. The worker loop, polling schedule,
// source opening, and extractor invocation remain outside this package slice.
type JobCoordinator struct {
	intake *IntakeService
}

func NewJobCoordinator(intake *IntakeService) *JobCoordinator {
	return &JobCoordinator{intake: intake}
}

func (c *JobCoordinator) Claim(ctx context.Context, input ClaimJobsInput) ([]JobLease, error) {
	return c.intake.ClaimJobs(ctx, input)
}

func (c *JobCoordinator) Complete(ctx context.Context, input ExtractSuccessInput) (VersionSummary, error) {
	return c.intake.CompleteExtraction(ctx, input)
}

func (c *JobCoordinator) Fail(ctx context.Context, input ExtractFailureInput) error {
	return c.intake.FailExtraction(ctx, input)
}

func (c *JobCoordinator) Release(ctx context.Context, input ExtractReleaseInput) error {
	return c.intake.ReleaseExtraction(ctx, input)
}

func (c *JobCoordinator) RenewLease(ctx context.Context, input RenewLeaseInput) (time.Time, error) {
	return c.intake.RenewLease(ctx, input)
}

func (c *JobCoordinator) SampleOCRQueue(ctx context.Context, now time.Time) (OCRQueueState, error) {
	return c.intake.SampleOCRQueue(ctx, now)
}

// LeaseRenewer is optional on JobQueue so lightweight fakes can omit leases.
type LeaseRenewer interface {
	RenewLease(context.Context, RenewLeaseInput) (time.Time, error)
}

func jobNeedsAttention(summary *IngestionJobSummary, createdAt, now time.Time, queuedAfter time.Duration) bool {
	if summary == nil {
		return false
	}
	switch summary.State {
	case JobFailed:
		return true
	case JobQueued:
		return now.Sub(createdAt) > queuedAfter
	case JobLeased:
		return summary.LeaseExpiresAt != nil && summary.LeaseExpiresAt.Before(now)
	default:
		return false
	}
}
