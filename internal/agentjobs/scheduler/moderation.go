package scheduler

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"go.uber.org/zap"
)

// Runs the deployment's content moderation refuses (ADR 0x055). Nothing in this repository refuses
// any.

// uncheckedReason is stored for a run skipped because its prompt could not be checked.
const uncheckedReason = "Content moderation was unavailable, so a run was skipped. The job keeps its schedule."

// Why a blocked run failed.
const (
	heldBackReason      = "Content moderation is holding this account back until it has been reviewed, so the job can't run."
	blockedReplyReason  = "The reply was blocked by content moderation."
	blockedPromptReason = "The job's prompt was blocked by content moderation. Change the prompt to run the job again."
)

// runFailureText is what a failed run records and tells the job's owner.
func runFailureText(runErr error) string {
	var blocked *models.ContentBlockedError
	switch {
	case errors.As(runErr, &blocked) && blocked.Suspended:
		return heldBackReason
	case errors.As(runErr, &blocked) && blocked.Stage == models.ModerationStageOutput:
		return blockedReplyReason
	case blocked != nil:
		return blockedPromptReason
	case errors.Is(runErr, agent.ErrModerationUnavailable):
		return "Content moderation was unavailable, so the job couldn't finish."
	}
	return providerkeys.FailureText(runErr)
}

// blockedAgain reports whether moderation blocked the run for a reason the job already carries.
func blockedAgain(job *models.AgentJob, runErr error) bool {
	return errors.Is(runErr, agent.ErrContentBlocked) && job.LastError == runFailureText(runErr)
}

// carriesBlock reports whether the job's stored reason is that moderation blocked its last run.
func carriesBlock(job *models.AgentJob) bool {
	return job.LastError == heldBackReason || job.LastError == blockedReplyReason || job.LastError == blockedPromptReason
}

// putOffUnchecked handles a run refused only because its prompt could not be checked, and reports
// whether it did. The run did nothing, so it is not counted and the job stays as it is. A one-off job
// has no later run to wait for, so its scheduled run is tried again, twice at most, like a run over
// the run limit; after that it fails.
func (m *Manager) putOffUnchecked(ctx context.Context, userID, chatID uuid.UUID, job *models.AgentJob, runAt time.Time, opts executionOptions, runErr error) bool {
	if !errors.Is(runErr, agent.ErrPromptNotChecked) || runStopped(runErr) {
		return false
	}
	if opts.manual {
		// The stored next run may be one that is due and has not run yet, which a repeat job makes up
		// (schedule.RepeatTrigger). A run made by hand that did nothing must not move the job past it.
		m.recordSkipUntil(ctx, runOutcomeSkippedModeration, userID, chatID, job, nil, uncheckedReason)
		return true
	}
	if job.ScheduleType != models.AgentJobScheduleTypeAt {
		m.recordSkip(ctx, runOutcomeSkippedModeration, userID, chatID, job, runAt, uncheckedReason)
		return true
	}
	if opts.deferredRetryCount >= schedulerLongRecurrenceRetryLimit {
		return false
	}
	recordRun(ctx, runOutcomeDeferred)
	if err := m.scheduleDeferredRetry(job.ID, userID, opts.deferredRetryCount+1, recurrenceBucketLong); err != nil {
		// This instance has stopped being the leader. The job is still active, so the next one runs it.
		m.logger.Warn("failed to schedule a retry of a run moderation could not check",
			zap.String("agent_job_id", job.ID.String()), zap.Error(err))
	}
	return true
}
