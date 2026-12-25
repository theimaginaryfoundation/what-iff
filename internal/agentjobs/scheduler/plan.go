package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"go.uber.org/zap"
)

// Runs an account's plan or credits do not allow (ADR 0x062). They are skipped, not failed: the job
// stays active and picks up again by itself. A job can come round hourly for weeks, so its owner is
// told once, in the job's thread, and the jobs page keeps the reason (last_error) until a run works.
//
// last_error is also what "once" is judged by: the same reason means the owner knows. The
// out-of-credits reason carries the reset date, so running out again next month is told again.

// planIntervalSlack lets a run through that comes a little under the interval after the last one:
// runs start seconds late, and not always by the same amount.
const planIntervalSlack = 2 * time.Minute

// SkippedRunMarker begins the reason stored for a run the plan or credits skipped. The web app
// matches it (planHoldNote in job-status.helpers.ts) to tell these from a run that failed; keep the
// two in sync. A run skipped because its prompt could not be checked has no marker (uncheckedReason).
const SkippedRunMarker = "Paused: "

// SlowedRunMarker begins the reason stored for a job that runs less often than its schedule says.
const SlowedRunMarker = "Slowed: "

// planSkipReason is why runErr means the run was skipped rather than failed, "" when it failed.
func planSkipReason(runErr error) string {
	var quota *agent.QuotaExceededError
	switch {
	case errors.As(runErr, &quota) && !quota.ResetsAt.IsZero():
		return fmt.Sprintf("%syou're out of credits. Runs start again after your credits reset on %s.", SkippedRunMarker, quota.ResetsAt.UTC().Format("January 2, 2006"))
	case errors.Is(runErr, agent.ErrQuotaExceeded):
		return SkippedRunMarker + "you're out of credits. Runs start again when you have more."
	case errors.Is(runErr, planlimits.ErrModelNotInPlan):
		return SkippedRunMarker + "this job's model isn't on your plan. Choose another model for it, or upgrade."
	}
	return ""
}

// skipForPlan handles a run the account's plan or credits refused, and reports whether it did. A
// one-off job has no later run to wait for, so it fails like any other error.
func (m *Manager) skipForPlan(ctx context.Context, userID, chatID uuid.UUID, job *models.AgentJob, runAt time.Time, runErr error) bool {
	reason := planSkipReason(runErr)
	if reason == "" || job.ScheduleType == models.AgentJobScheduleTypeAt {
		return false
	}
	m.recordSkip(ctx, runOutcomeSkippedPlan, userID, chatID, job, runAt, reason)
	return true
}

// skipForPlanInterval skips a scheduled run that comes sooner after the last one than the plan
// allows, and reports whether it did. Saving a schedule is checked too (schedule.Parse); this covers
// a job made on a plan that allowed more. A plan that cannot be looked up skips nothing.
//
// Only a schedule that is itself too frequent is slowed. The last run may have been made by hand, and
// that must not cost a daily job its run for the day.
func (m *Manager) skipForPlanInterval(ctx context.Context, userID, chatID uuid.UUID, job *models.AgentJob, runAt time.Time) bool {
	limits, err := planlimits.For(ctx, userID)
	if err != nil {
		m.logger.Warn("scheduler: could not look up plan limits; running the job", zap.String("user_id", userID.String()), zap.Error(err))
		return false
	}
	if limits.MinJobInterval <= 0 || job.LastRunAt == nil || runAt.Sub(*job.LastRunAt) >= limits.MinJobInterval-planIntervalSlack {
		return false
	}
	if !scheduleTooOften(limits, job, runAt) {
		return false
	}
	reason := slowedReason(limits.MinJobInterval)
	if carriesBlock(job) {
		// Kept, so that the runs in between do not make the next blocked one news again.
		reason = job.LastError
	}
	m.recordSkip(ctx, runOutcomeSkippedPlan, userID, chatID, job, runAt, reason)
	return true
}

func slowedReason(interval time.Duration) string {
	return fmt.Sprintf("%syour plan runs each job at most once every %s, so some scheduled runs are skipped.", SlowedRunMarker, planlimits.IntervalText(interval))
}

// planIntervalNote is the note a job keeps after a run that worked, when its schedule asks for more
// runs than the plan allows; "" otherwise.
func (m *Manager) planIntervalNote(ctx context.Context, userID uuid.UUID, job *models.AgentJob, after time.Time) string {
	limits, err := planlimits.For(ctx, userID)
	if err != nil || !scheduleTooOften(limits, job, after) {
		return ""
	}
	return slowedReason(limits.MinJobInterval)
}

// scheduleTooOften reports whether the job's own schedule asks for more runs than the plan allows.
// A schedule whose times cannot be worked out does not.
func scheduleTooOften(limits planlimits.Limits, job *models.AgentJob, after time.Time) bool {
	if limits.MinJobInterval <= 0 {
		return false
	}
	var gap time.Duration
	switch job.ScheduleType {
	case models.AgentJobScheduleTypeRepeat:
		gap = job.RepeatInterval()
	case models.AgentJobScheduleTypeCron:
		trigger, err := buildTrigger(*job, after)
		if err != nil {
			return false
		}
		if gap, err = minimumTriggerInterval(trigger, after, schedulerRecurrenceSampleRuns); err != nil {
			return false
		}
	default:
		return false
	}
	return limits.CheckJobInterval(gap) != nil
}

// recordSkip stores the reason and the job's next run, and tells the owner when it is new.
func (m *Manager) recordSkip(ctx context.Context, outcome string, userID, chatID uuid.UUID, job *models.AgentJob, runAt time.Time, reason string) {
	next, scheduleErr := computeNextRunAt(*job, runAt)
	if scheduleErr != nil {
		next = nil
	}
	m.recordSkipUntil(ctx, outcome, userID, chatID, job, next, reason)
}

// recordSkipUntil is recordSkip with the job's next run given; nil keeps the stored one.
func (m *Manager) recordSkipUntil(ctx context.Context, outcome string, userID, chatID uuid.UUID, job *models.AgentJob, next *time.Time, reason string) {
	recordRun(ctx, outcome)
	if err := m.ds.RecordAgentJobSkip(ctx, userID, job.ID, next, reason); err != nil {
		m.logger.Warn("scheduler: could not store why a run was skipped",
			zap.String("agent_job_id", job.ID.String()), zap.Error(err))
	}
	m.notifyOnce(ctx, userID, chatID, job, reason)
}

// noticeText words a stored reason as a message in the job's thread.
func noticeText(job *models.AgentJob, reason string) string {
	name := "This scheduled job"
	if job.Title != nil && *job.Title != "" {
		name = fmt.Sprintf("The scheduled job %q", *job.Title)
	}
	for marker, verb := range map[string]string{SkippedRunMarker: " is paused: ", SlowedRunMarker: " has been slowed down: "} {
		if len(reason) > len(marker) && reason[:len(marker)] == marker {
			return name + verb + reason[len(marker):]
		}
	}
	return name + ": " + reason
}

// notifyOnce tells the owner a reason the job does not already carry.
func (m *Manager) notifyOnce(ctx context.Context, userID, chatID uuid.UUID, job *models.AgentJob, reason string) {
	if job.LastError == reason {
		return
	}
	m.postSchedulerMessage(ctx, userID, chatID, noticeText(job, reason))
}
