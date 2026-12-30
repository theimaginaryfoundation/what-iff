package scheduler

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/reugn/go-quartz/quartz"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/params"
	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/schedule"
	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type agentJobQuartzJob struct {
	manager            *Manager
	agentJobID         uuid.UUID
	userID             uuid.UUID
	deferredRetryCount int
	recurrenceBucket   recurrenceBucket
}

type recurrenceBucket int

const (
	recurrenceBucketUnknown recurrenceBucket = iota
	recurrenceBucketShort
	recurrenceBucketMedium
	recurrenceBucketLong
)

type executionOptions struct {
	allowPaused bool
	// manual marks a RunAgentJobNow run: it is never deferred when over the limit (see
	// handleSchedulerCongestion) and has no planned time for lateness.
	manual             bool
	deferredRetryCount int
	recurrenceHint     recurrenceBucket
	// catchUp marks a run in place of a slot a timezone change skipped (no planned time).
	catchUp bool
	// claimRelease is set when the caller (RunAgentJobNow) already holds the job's run claim: the
	// run uses it instead of claiming again, and calls it when done (or when it does not run).
	claimRelease func()
}

// oneOffEarlySlack is how far ahead of its time a one-off job may still run, so a trigger that fires
// a moment early is not taken for one that is out of date.
const oneOffEarlySlack = time.Minute

func (m *Manager) cleanupScheduledAgentJob(agentJobID uuid.UUID) {
	m.mu.RLock()
	s := m.sched
	m.mu.RUnlock()
	if s != nil {
		_ = s.DeleteJob(quartz.NewJobKey(agentJobID.String()))
	}
	m.mu.Lock()
	delete(m.fingerprints, agentJobID)
	m.mu.Unlock()
}

// recordAgentJobRunAttempt stores how a run ended. A job that is then no longer active (a finished
// one-off job, one paused because its schedule cannot be computed) leaves the scheduler at once;
// reconcile would take it out later.
//
// A write that fails is tried again (runRecordRetryDelays). The run is over by now, and a finished
// one-off job left active would run a second time when the scheduler next starts.
func (m *Manager) recordAgentJobRunAttempt(ctx context.Context, userID uuid.UUID, run models.AgentJobRunRecord) error {
	delays := m.runRecordRetryDelays
	if delays == nil {
		delays = runRecordRetryDelays
	}
	stored, err := m.ds.RecordAgentJobRun(ctx, userID, run)
	for _, delay := range delays {
		if err == nil || errors.Is(err, datastore.ErrAgentJobNotFound) || ctx.Err() != nil {
			break
		}
		m.logger.Warn("failed to record agent job run; trying again",
			zap.String("agent_job_id", run.Job.ID.String()),
			zap.Error(err),
		)
		select {
		case <-ctx.Done():
		case <-time.After(delay):
			stored, err = m.ds.RecordAgentJobRun(ctx, userID, run)
		}
	}
	if err != nil {
		m.logger.Error("failed to record agent job run",
			zap.String("agent_job_id", run.Job.ID.String()),
			zap.Error(err),
		)
		return err
	}
	if stored != nil && stored.Status != models.AgentJobStatusActive {
		m.cleanupScheduledAgentJob(stored.ID)
	}
	return nil
}

func (m *Manager) resolveAgentJobChat(ctx context.Context, userID, agentJobID uuid.UUID, job *models.AgentJob) (*uuid.UUID, *models.AgentJob, error) {
	if job == nil {
		return nil, job, nil
	}
	if job.ChatID != nil {
		return job.ChatID, job, nil
	}

	chatName := "[JOB]: New thread"
	if job.Title != nil && strings.TrimSpace(*job.Title) != "" {
		chatName = "[JOB]: " + strings.TrimSpace(*job.Title)
	}
	newChat, err := m.ds.CreateChat(ctx, userID, models.Chat{
		Name: chatName,
	})
	if err != nil {
		return nil, job, fmt.Errorf("failed to create chat for agent job: %w", err)
	}

	if _, err := m.ds.SetAgentJobChat(ctx, userID, agentJobID, &newChat.ID); err != nil {
		return nil, job, fmt.Errorf("failed to set agent job chat: %w", err)
	}
	// Only the thread changed. The run keeps the job it loaded, with its skills.
	linked := *job
	linked.ChatID = &newChat.ID
	return &newChat.ID, &linked, nil
}

// ScheduleErrorMarker prefixes the last_error of a recurring job the scheduler paused because it
// could not compute the next run. The web app matches it (scheduleFailureReason in
// job-status.helpers.ts) to tell that pause apart from a user pause, which always clears last_error;
// keep the two in sync.
const ScheduleErrorMarker = "failed to compute next_run_at:"

// StoppedRunText is the last error a run stopped from its thread records.
const StoppedRunText = "Stopped from its thread before it finished."

// runStopped reports whether a run ended because it was stopped from its thread (ADR 0x039) rather
// than because it failed. Only the thread's Stop yields agent.ErrTurnStopped; a run cancelled for
// another reason (a worker shutting down) carries plain context.Canceled and counts as a failure.
func runStopped(runErr error) bool {
	return errors.Is(runErr, agent.ErrTurnStopped)
}

func deriveStatusAndErrorText(job *models.AgentJob, runErr error, scheduleErrText string) (*models.AgentJobStatus, string) {
	errText := ""
	switch {
	case runStopped(runErr):
		errText = StoppedRunText
	case runErr != nil:
		errText = runFailureText(runErr)
	}

	// A one-off job is done once it has run. A run the user stopped ends it complete too (there is
	// no cancelled job status): they chose to stop it, and the jobs page must not call it a failure.
	var statusUpdate *models.AgentJobStatus
	if runErr != nil && !runStopped(runErr) && job != nil && job.ScheduleType == models.AgentJobScheduleTypeAt {
		failed := models.AgentJobStatusFailed
		statusUpdate = &failed
	}
	if (runErr == nil || runStopped(runErr)) && job != nil && job.ScheduleType == models.AgentJobScheduleTypeAt {
		complete := models.AgentJobStatusComplete
		statusUpdate = &complete
	}

	// If we couldn't compute the next run for a recurring job, make it visible and stop further runs.
	if scheduleErrText != "" {
		if errText == "" {
			errText = scheduleErrText
		} else {
			errText = errText + "\n\n" + scheduleErrText
		}
		if job != nil && job.ScheduleType != models.AgentJobScheduleTypeAt {
			paused := models.AgentJobStatusPaused
			statusUpdate = &paused
		}
	}

	// A repeat series is done after its last run, whatever that run's outcome (ADR 0x060): failed
	// and stopped runs count, and the error stays in last_error. Run now on a paused job counts
	// too, so its last run completes it.
	if repeatSeriesEnds(job) {
		complete := models.AgentJobStatusComplete
		statusUpdate = &complete
	}

	return statusUpdate, errText
}

// repeatSeriesEnds reports whether the run being recorded is a repeat job's last.
func repeatSeriesEnds(job *models.AgentJob) bool {
	return job != nil && job.ScheduleType == models.AgentJobScheduleTypeRepeat && job.RepeatRunsLeft() <= 1
}

// nextRunAfter is the job's next run after the given time, with the schedule error to record when
// it cannot be computed (the job is then paused).
func (m *Manager) nextRunAfter(job models.AgentJob, after time.Time) (*time.Time, string) {
	next, err := computeNextRunAt(job, after)
	if err == nil {
		return next, ""
	}
	m.logger.Warn("failed to compute next run time",
		zap.String("agent_job_id", job.ID.String()),
		zap.String("schedule_type", string(job.ScheduleType)),
		zap.String("timezone", job.ScheduleTimezone()),
		zap.String("schedule", func() string {
			if job.Schedule == nil {
				return ""
			}
			return strings.TrimSpace(*job.Schedule)
		}()),
		zap.Error(err),
	)
	return nil, fmt.Sprintf("%s %s", ScheduleErrorMarker, err.Error())
}

// recordedNextRun is the next run a finished run records. A repeat job's is worked out when the
// run ends, from its stored next run: a run made by hand leaves it as it was, and a scheduled time
// that came up while the run was going on (and was skipped as an overlap) is passed over. Its last
// run records none. Other jobs keep the one worked out when the run started (a one-off job has
// none).
func (m *Manager) recordedNextRun(job models.AgentJob, startNext *time.Time, startErr string, endedAt time.Time) (*time.Time, string) {
	switch job.ScheduleType {
	case models.AgentJobScheduleTypeAt:
		return nil, startErr
	case models.AgentJobScheduleTypeRepeat:
		if repeatSeriesEnds(&job) {
			return nil, ""
		}
		return m.nextRunAfter(job, endedAt)
	default:
		return startNext, startErr
	}
}

// Execute hands the run off to its own goroutine and returns at once. A run can queue behind a
// busy turn in its chat (the agent's per-chat turn gate) for minutes, and holding one of the
// scheduler's schedulerWorkerLimit workers for that would stall every user's scheduled jobs.
// Overlap is still prevented per agent job (inFlight) and volume per user (the execution-window
// limit), as for RunAgentJobNow, which runs detached the same way.
func (j *agentJobQuartzJob) Execute(ctx context.Context) error {
	if j.manager == nil {
		return nil
	}
	go j.manager.executeAgentJobDetached(context.WithoutCancel(ctx), j.userID, j.agentJobID, executionOptions{
		allowPaused:        false,
		deferredRetryCount: j.deferredRetryCount,
		recurrenceHint:     j.recurrenceBucket,
	})
	return nil
}

func (j *agentJobQuartzJob) Description() string {
	return fmt.Sprintf("AgentJobQuartzJob|%s", j.agentJobID.String())
}

func (m *Manager) executeAgentJob(ctx context.Context, userID, agentJobID uuid.UUID) {
	m.executeAgentJobWithOptions(ctx, userID, agentJobID, executionOptions{
		allowPaused:        false,
		deferredRetryCount: 0,
		recurrenceHint:     recurrenceBucketUnknown,
	})
}

// executeAgentJobDetached is executeAgentJobWithOptions for a run on its own goroutine (Execute,
// RunAgentJobNow). Quartz recovers a panic in a job it runs itself, but nothing would recover one
// here, and it would take the process down with it; a panicking run is logged instead. (inFlight is
// cleared by executeAgentJobWithOptions' own defer, so the agent job can run again.)
func (m *Manager) executeAgentJobDetached(ctx context.Context, userID, agentJobID uuid.UUID, opts executionOptions) {
	defer func() {
		if recovered := recover(); recovered != nil {
			m.logger.Error("panic recovered in scheduled agent job run",
				zap.String("agent_job_id", agentJobID.String()),
				zap.String("user_id", userID.String()),
				zap.Any("panic", recovered),
				zap.ByteString("stack_trace", debug.Stack()))
		}
	}()
	m.executeAgentJobWithOptions(ctx, userID, agentJobID, opts)
}

func (m *Manager) executeAgentJobWithOptions(ctx context.Context, userID, agentJobID uuid.UUID, opts executionOptions) {
	m.mu.Lock()
	if m.inFlight[agentJobID] {
		m.mu.Unlock()
		if opts.claimRelease != nil {
			opts.claimRelease()
		}
		m.logger.Info("skipping overlapping agent job execution", zap.String("agent_job_id", agentJobID.String()))
		recordRun(ctx, runOutcomeSkippedOverlap)
		m.retryOverlappedOneOff(ctx, userID, agentJobID, opts)
		return
	}
	m.inFlight[agentJobID] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, agentJobID)
		m.mu.Unlock()
	}()

	// inFlight only sees this instance's runs. Manual runs execute on whichever instance took the
	// request (ADR 0x053), so the job is also claimed in the datastore, which every instance sees.
	// The job is loaded after the claim, so a thread made by the previous run is seen here and
	// resolveAgentJobChat never makes a second one.
	release := opts.claimRelease
	if release == nil {
		var err error
		if release, err = m.acquireAgentJobRunClaim(ctx, userID, agentJobID); err != nil {
			if errors.Is(err, ErrJobAlreadyRunning) {
				m.retryOverlappedOneOff(ctx, userID, agentJobID, opts)
			}
			return
		}
	}
	defer release()

	job, err := m.ds.GetAgentJob(ctx, userID, agentJobID)
	if err != nil {
		if err == datastore.ErrAgentJobNotFound {
			recordRun(ctx, runOutcomeSkippedInactive)
			return
		}
		m.logger.Error("failed to load agent job for execution",
			zap.String("agent_job_id", agentJobID.String()),
			zap.Error(err),
		)
		recordRun(ctx, runOutcomeLoadFailed)
		return
	}
	if job == nil || !isExecutableAgentJobStatus(job.Status, opts.allowPaused) {
		recordRun(ctx, runOutcomeSkippedInactive)
		return
	}
	// A one-off job moved ahead after this run was set up (by a deferred retry, or a trigger that
	// reconcile has yet to replace) runs at its new time instead.
	if !opts.manual && job.ScheduleType == models.AgentJobScheduleTypeAt && job.RunAt != nil && job.RunAt.After(time.Now().Add(oneOffEarlySlack)) {
		recordRun(ctx, runOutcomeSkippedInactive)
		return
	}
	// An account scheduled for deletion is locked (internal/accountdeletion): its jobs pause,
	// without recording a failed run, and pick up again if the owner restores the account.
	if owner, err := m.ds.GetUserByID(ctx, userID); err == nil && owner != nil && owner.DeletionScheduledFor != nil {
		m.logger.Info("skipping agent job run: account scheduled for deletion",
			zap.String("agent_job_id", agentJobID.String()))
		recordRun(ctx, runOutcomeSkippedInactive)
		return
	}
	if m.skipForAccountAccess(ctx, job, opts, m.ds.CheckAccountAccess(ctx, userID)) {
		return
	}
	// The run sends the prompt with its parameter values filled in (ADR 0x044). Saves keep an
	// active job's values complete, so this only guards a paused job run by hand, which the API
	// already refuses, and a race with an edit.
	prompt, err := params.Render(job.Prompt, job.Parameters, job.ParameterValues)
	if err != nil {
		m.logger.Info("skipping agent job run with missing parameter values",
			zap.String("agent_job_id", agentJobID.String()), zap.Error(err))
		recordRun(ctx, runOutcomeSkippedNeedsValue)
		return
	}

	runAt := time.Now().UTC()
	recordLateness(ctx, job.NextRunAt, runAt, opts)
	var nextRunAt *time.Time
	scheduleErrText := ""
	if job.ScheduleType == models.AgentJobScheduleTypeCron {
		nextRunAt, scheduleErrText = m.nextRunAfter(*job, runAt)
	}

	chatID, updatedJob, chatErr := m.resolveAgentJobChat(ctx, userID, agentJobID, job)
	if updatedJob != nil {
		job = updatedJob
	}

	// If we couldn't resolve the chat, record a failed run so history reflects the attempt.
	if chatErr != nil || chatID == nil {
		m.logger.Error("failed to resolve chat for agent job execution",
			zap.String("agent_job_id", agentJobID.String()),
			zap.Error(chatErr),
		)
		recordRun(ctx, runOutcomeChatResolveFailed)
		nextRunAt, scheduleErrText = m.recordedNextRun(*job, nextRunAt, scheduleErrText, time.Now())
		statusUpdate, errText := deriveStatusAndErrorText(job, chatErr, scheduleErrText)
		_ = m.recordAgentJobRunAttempt(ctx, userID, models.AgentJobRunRecord{
			Job: *job, RunAt: runAt, Timezone: job.ScheduleTimezone(), NextRunAt: nextRunAt, Error: errText, Status: statusUpdate,
		})
		return
	}

	if !opts.manual && m.skipForPlanInterval(ctx, userID, *chatID, job, runAt) {
		return
	}

	runID, blocked := m.handleSchedulerCongestion(ctx, userID, agentJobID, *chatID, job, runAt, opts)
	if blocked {
		return
	}

	execCtx := apicontext.WithUserID(ctx, userID)
	execCtx = context.WithValue(execCtx, middleware.UserIDKey, userID)

	// Use the user's saved timezone for execution context (LLM "now", timestamps, etc.); a job
	// that follows the user uses the timezone it is running in. Fall back to the job's stored
	// timezone, then UTC.
	userTZ := ""
	if job.FollowUserTimezone {
		userTZ = job.ScheduleTimezone()
	} else if u, err := m.ds.GetUserByID(ctx, userID); err == nil && u != nil {
		userTZ = strings.TrimSpace(u.Timezone)
	}
	if userTZ == "" {
		userTZ = strings.TrimSpace(job.Timezone)
	}
	if userTZ == "" {
		userTZ = "UTC"
	}
	execCtx = context.WithValue(execCtx, middleware.ClientTimezoneKey, userTZ)

	ritualIDs := make([]uuid.UUID, 0, len(job.Rituals))
	for _, r := range job.Rituals {
		if r != nil {
			ritualIDs = append(ritualIDs, r.ID)
		}
	}
	// The job's reasoning effort and agent loop override the thread and mode for this run (ADR 0x026).
	execCtx = models.WithJobTurnSettings(execCtx, job.TurnSettingValues)
	// The reply records which job it came from, and the job's prompt (ADR 0x040).
	title := ""
	if job.Title != nil {
		title = strings.TrimSpace(*job.Title)
	}
	execCtx = models.WithJobRun(execCtx, models.JobRun{AgentJobID: agentJobID, Title: title, Prompt: prompt})
	runStart := time.Now()
	_, runErr := m.agent.HandleAgentJobPrompt(execCtx, *chatID, prompt, job.ModelID, job.PersonalityID, ritualIDs, nil)
	// The agent checks the account again before the turn starts.
	if m.skipForAccountAccess(ctx, job, opts, runErr) {
		m.discardRun(ctx, userID, agentJobID, runID)
		return
	}
	if agent.RefusedByPlan(runErr) || errors.Is(runErr, agent.ErrPromptNotChecked) {
		m.discardRun(ctx, userID, agentJobID, runID)
	}
	if m.skipForPlan(ctx, userID, *chatID, job, runAt, runErr) || m.putOffUnchecked(ctx, userID, *chatID, job, runAt, opts, runErr) {
		return
	}
	runOutcome := runOutcomeRan
	switch {
	case runStopped(runErr):
		runOutcome = runOutcomeStopped
	case runErr != nil:
		runOutcome = runOutcomeFailed
	}
	recordRun(ctx, runOutcome)
	recordRunDuration(ctx, runOutcome, time.Since(runStart))
	nextRunAt, scheduleErrText = m.recordedNextRun(*job, nextRunAt, scheduleErrText, time.Now())
	statusUpdate, errText := deriveStatusAndErrorText(job, runErr, scheduleErrText)

	// A run stopped from its thread (ADR 0x039) was the user's choice; the thread already shows
	// what it got to, and "failed: context canceled" would only mislead. A prompt moderation blocks is
	// blocked every time the job comes round, so the thread is told once.
	if runErr != nil && !runStopped(runErr) && (opts.manual || !blockedAgain(job, runErr)) {
		// Ensure at least one assistant message exists in the job chat.
		_, _ = m.ds.CreateChatMessage(execCtx, userID, models.ChatMessage{
			ChatID:  *chatID,
			Origin:  models.MessageOriginAssistant,
			Message: fmt.Sprintf("I tried to run your scheduled job, but it failed:\n\n%s", runFailureText(runErr)),
		})
	}

	if errText == "" && statusUpdate == nil {
		// A job its plan slows down keeps saying so on the jobs page, between runs too.
		if errText = m.planIntervalNote(ctx, userID, job, runAt); errText != "" {
			m.notifyOnce(ctx, userID, *chatID, job, errText)
		}
	}
	_ = m.recordAgentJobRunAttempt(ctx, userID, models.AgentJobRunRecord{
		Job: *job, RunAt: runAt, Timezone: job.ScheduleTimezone(), NextRunAt: nextRunAt, Error: errText, Status: statusUpdate,
	})
}

// handleSchedulerCongestion enforces per-user sliding-window execution limits. A run that may go
// ahead takes its slot here, in one step with the check, and its id in the run log is returned.
// Nothing is logged for a run that is deferred or skipped: only its retry, if it runs, counts.
//
// Behavior when the window limit is hit:
//   - short recurrence (<=10m): skip immediately and post a system skip message.
//   - medium recurrence (>10m && <=20m): allow one deferred retry (+5m), then skip.
//   - long recurrence (>20m), or a one-off job: allow two deferred retries (+5m each), then skip.
//   - manual run (RunAgentJobNow): skip immediately, whatever the recurrence.
//
// A one-off job whose run is skipped has no later run to wait for, so it ends as failed
// (failSkippedOneOff). It is deferred the same way when the limit cannot be read (deferOneOff), and
// left to the next leader when this instance has stopped being one (skipForSchedulerError).
//
// It returns true when the current execution should stop (either deferred or skipped).
func (m *Manager) handleSchedulerCongestion(
	ctx context.Context,
	userID, agentJobID, chatID uuid.UUID,
	job *models.AgentJob,
	runAt time.Time,
	opts executionOptions,
) (runID uuid.UUID, blocked bool) {
	source := opts.runSource()
	runID, used, err := m.ds.ReserveAgentJobRun(ctx, models.AgentJobRunStart{
		UserID:     userID,
		AgentJobID: &agentJobID,
		Source:     source,
		StartedAt:  runAt,
	}, schedulerMaxExecutionsPerWindow, schedulerExecutionWindow)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			recordRun(ctx, runOutcomeSkippedCongestion)
			m.logger.Debug("scheduler congestion check cancelled", zap.String("user_id", userID.String()))
			return uuid.Nil, true
		}
		m.logger.Warn("failed to evaluate scheduler congestion window",
			zap.String("user_id", userID.String()),
			zap.Error(err),
		)
		if err := m.deferOneOff(userID, job, opts); err != nil {
			m.skipForSchedulerError(ctx, userID, chatID, job, runAt, opts, err)
			return uuid.Nil, true
		}
		recordRun(ctx, runOutcomeDeferred)
		return uuid.Nil, true
	}
	if runID != uuid.Nil {
		m.logRunLimit(ctx, runLimitAllowed, userID, agentJobID, source, used)
		return runID, false
	}

	// A manual run is never deferred: RunAgentJobNow already refused it if the user was over the
	// limit, so it only gets here when another run took the last slot in between. Deferring would
	// need the quartz scheduler, which only the leader has, and would replay a run the user asked
	// for now minutes later (as a scheduled run, which skips a paused job).
	if opts.manual {
		m.logRunLimit(ctx, runLimitSkipped, userID, agentJobID, source, used)
		recordRun(ctx, runOutcomeSkippedCongestion)
		m.postSchedulerMessage(ctx, userID, chatID, schedulerManualSkipMessage)
		return uuid.Nil, true
	}

	bucket := opts.recurrenceHint
	if bucket == recurrenceBucketUnknown {
		derived, deriveErr := classifyRecurrenceBucket(job, runAt)
		if deriveErr != nil {
			m.logger.Warn("failed to classify recurrence bucket; defaulting to short bucket",
				zap.String("agent_job_id", agentJobID.String()),
				zap.Error(deriveErr),
			)
			bucket = recurrenceBucketShort
		} else {
			bucket = derived
		}
	}

	retryLimit := retryLimitForRecurrenceBucket(bucket)
	if opts.deferredRetryCount < retryLimit {
		nextRetryCount := opts.deferredRetryCount + 1
		if err := m.scheduleDeferredRetry(agentJobID, userID, nextRetryCount, bucket); err != nil {
			m.logger.Warn("failed to schedule deferred retry; skipping current run",
				zap.String("agent_job_id", agentJobID.String()),
				zap.Int("retry_count", nextRetryCount),
				zap.Error(err),
			)
			m.logRunLimit(ctx, runLimitSkipped, userID, agentJobID, source, used)
			m.skipForSchedulerError(ctx, userID, chatID, job, runAt, opts, err)
			return uuid.Nil, true
		} else {
			m.logger.Info("deferred agent job execution due to scheduler congestion",
				zap.String("agent_job_id", agentJobID.String()),
				zap.Int("retry_count", nextRetryCount),
			)
			m.logRunLimit(ctx, runLimitDeferred, userID, agentJobID, source, used)
			recordRun(ctx, runOutcomeDeferred)
			return uuid.Nil, true
		}
	}

	m.logRunLimit(ctx, runLimitSkipped, userID, agentJobID, source, used)
	recordRun(ctx, runOutcomeSkippedCongestion)
	m.postSchedulerMessage(ctx, userID, chatID, schedulerSkipMessage)
	m.passOverSkippedRepeatRun(ctx, job, runAt)
	m.failSkippedOneOff(ctx, userID, job, runAt, opts, skippedLimitReason)
	return uuid.Nil, true
}

// errNoRetryLeft is deferOneOff's answer for a run that is not to be tried again.
var errNoRetryLeft = errors.New("no retry left for this run")

// deferOneOff puts off a scheduled run of a one-off job, with the same retries as a run over the
// limit. It returns an error when the run has no retry coming.
func (m *Manager) deferOneOff(userID uuid.UUID, job *models.AgentJob, opts executionOptions) error {
	if job == nil || opts.manual || job.ScheduleType != models.AgentJobScheduleTypeAt || opts.deferredRetryCount >= schedulerLongRecurrenceRetryLimit {
		return errNoRetryLeft
	}
	return m.scheduleDeferredRetry(job.ID, userID, opts.deferredRetryCount+1, recurrenceBucketLong)
}

// skipForSchedulerError skips a run that could be neither made nor deferred, says so in its thread
// and ends a one-off job as failed. The exception is a one-off job whose instance has just stopped
// being the leader: it is overdue and still active, so the next leader runs it.
func (m *Manager) skipForSchedulerError(ctx context.Context, userID, chatID uuid.UUID, job *models.AgentJob, runAt time.Time, opts executionOptions, deferErr error) {
	recordRun(ctx, runOutcomeSkippedCongestion)
	if errors.Is(deferErr, ErrSchedulerNotActive) && job != nil && job.ScheduleType == models.AgentJobScheduleTypeAt {
		return
	}
	m.postSchedulerMessage(ctx, userID, chatID, schedulerSkipInfraMessage)
	m.failSkippedOneOff(ctx, userID, job, runAt, opts, skippedInfraReason)
}

// failSkippedOneOff ends a one-off job whose scheduled run was skipped, with the reason. Left
// active, it would never run on this instance (its trigger is used up) and then run at some later
// restart, long after its time. Skipping a run made by hand leaves the job as it is.
func (m *Manager) failSkippedOneOff(ctx context.Context, userID uuid.UUID, job *models.AgentJob, runAt time.Time, opts executionOptions, reason string) {
	if job == nil || opts.manual || job.ScheduleType != models.AgentJobScheduleTypeAt {
		return
	}
	status, errText := deriveStatusAndErrorText(job, errors.New(reason), "")
	if err := m.recordAgentJobRunAttempt(ctx, userID, models.AgentJobRunRecord{
		Job: *job, RunAt: runAt, Timezone: job.ScheduleTimezone(), Error: errText, Status: status,
	}); err != nil {
		// Not stored, so the job is still active: let reconcile schedule it again.
		m.cleanupScheduledAgentJob(job.ID)
	}
}

// passOverSkippedRepeatRun moves a repeat job's stored next run past a scheduled run the run limit
// skipped. The skipped run does not count (ADR 0x060): the series keeps its rhythm and ends one
// interval later. (Its trigger fires on the same rhythm anyway; this keeps the next run the jobs
// page shows, and the one the trigger is rebuilt from, current.)
func (m *Manager) passOverSkippedRepeatRun(ctx context.Context, job *models.AgentJob, skippedAt time.Time) {
	if job == nil || job.ScheduleType != models.AgentJobScheduleTypeRepeat {
		return
	}
	next, err := computeNextRunAt(*job, skippedAt)
	if err != nil || next == nil {
		return
	}
	if _, err := m.ds.SetAgentJobNextRunAt(ctx, job.UserID, job.ID, next); err != nil {
		m.logger.Warn("failed to store next run after a skipped repeat run",
			zap.String("agent_job_id", job.ID.String()),
			zap.Error(err),
		)
	}
}

func (m *Manager) scheduleDeferredRetry(agentJobID, userID uuid.UUID, deferredRetryCount int, bucket recurrenceBucket) error {
	m.mu.RLock()
	s := m.sched
	m.mu.RUnlock()
	if s == nil {
		return ErrSchedulerNotActive
	}

	jobKey := deferredRetryJobKey(agentJobID, deferredRetryCount)
	_ = s.DeleteJob(jobKey)

	qJob := &agentJobQuartzJob{
		manager:            m,
		agentJobID:         agentJobID,
		userID:             userID,
		deferredRetryCount: deferredRetryCount,
		recurrenceBucket:   bucket,
	}
	trigger := quartz.NewRunOnceTrigger(schedulerRetryDelay)
	return s.ScheduleJob(quartz.NewJobDetail(qJob, jobKey), trigger)
}

// retryOverlappedOneOff tries a one-off job's scheduled run again later when another run of the job
// was still going. That run usually finishes the job, and the retry then does nothing; but a run made
// by hand whose prompt could not be checked leaves the job as it was (putOffUnchecked), and this
// trigger was the job's only one. The retry keeps its count: it did not get to try.
func (m *Manager) retryOverlappedOneOff(ctx context.Context, userID, agentJobID uuid.UUID, opts executionOptions) {
	if opts.manual {
		return
	}
	job, err := m.ds.GetAgentJob(ctx, userID, agentJobID)
	if err == nil && (job == nil || job.ScheduleType != models.AgentJobScheduleTypeAt || job.Status != models.AgentJobStatusActive) {
		return
	}
	if err == nil {
		err = m.scheduleDeferredRetry(agentJobID, userID, opts.deferredRetryCount, recurrenceBucketLong)
	}
	if err != nil {
		m.logger.Warn("failed to schedule a retry of an overlapped one-off run",
			zap.String("agent_job_id", agentJobID.String()), zap.Error(err))
	}
}

func deferredRetryJobKey(agentJobID uuid.UUID, deferredRetryCount int) *quartz.JobKey {
	return quartz.NewJobKey(fmt.Sprintf("agent-job-deferred-retry:%s:%d", agentJobID.String(), deferredRetryCount))
}

func retryLimitForRecurrenceBucket(bucket recurrenceBucket) int {
	switch bucket {
	case recurrenceBucketMedium:
		return schedulerMediumRecurrenceRetryLimit
	case recurrenceBucketLong:
		return schedulerLongRecurrenceRetryLimit
	default:
		return 0
	}
}

func classifyRecurrenceBucket(job *models.AgentJob, after time.Time) (recurrenceBucket, error) {
	if job == nil {
		return recurrenceBucketShort, nil
	}
	var interval time.Duration
	switch job.ScheduleType {
	case models.AgentJobScheduleTypeAt:
		// No other run makes up for a skipped one, so it is worth waiting for as long as any.
		return recurrenceBucketLong, nil
	case models.AgentJobScheduleTypeRepeat:
		interval = job.RepeatInterval()
	case models.AgentJobScheduleTypeCron:
		trigger, err := buildTrigger(*job, after)
		if err != nil {
			return recurrenceBucketShort, err
		}
		if interval, err = minimumTriggerInterval(trigger, after, schedulerRecurrenceSampleRuns); err != nil {
			return recurrenceBucketShort, err
		}
	default:
		return recurrenceBucketShort, nil
	}

	switch {
	case interval <= schedulerShortRecurrenceThreshold:
		return recurrenceBucketShort, nil
	case interval <= schedulerMediumRecurrenceThreshold:
		return recurrenceBucketMedium, nil
	default:
		return recurrenceBucketLong, nil
	}
}

func minimumTriggerInterval(trigger quartz.Trigger, after time.Time, samples int) (time.Duration, error) {
	if trigger == nil {
		return 0, fmt.Errorf("nil trigger")
	}
	if samples < 2 {
		samples = 2
	}

	cursor := after.UTC().UnixNano()
	var prevFire int64
	minGap := time.Duration(0)
	for i := 0; i < samples; i++ {
		nextFire, err := trigger.NextFireTime(cursor)
		if err != nil {
			return 0, err
		}
		if prevFire != 0 {
			gap := time.Duration(nextFire - prevFire)
			if minGap == 0 || gap < minGap {
				minGap = gap
			}
		}
		cursor = nextFire
		prevFire = nextFire
	}

	if minGap == 0 {
		return 0, fmt.Errorf("failed to compute trigger interval")
	}
	return minGap, nil
}

func (m *Manager) postSchedulerMessage(ctx context.Context, userID, chatID uuid.UUID, message string) {
	_, err := m.ds.CreateChatMessage(ctx, userID, models.ChatMessage{
		ChatID:                chatID,
		Origin:                models.MessageOriginAssistant,
		Message:               message,
		GenerationPersonality: schedulerSystemGenerationPersonality,
		GenerationModel:       schedulerSystemGenerationModel,
	})
	if err != nil {
		m.logger.Warn("failed to post scheduler message",
			zap.String("chat_id", chatID.String()),
			zap.Error(err),
		)
	}
}

func isExecutableAgentJobStatus(status models.AgentJobStatus, allowPaused bool) bool {
	if status == models.AgentJobStatusActive {
		return true
	}
	return allowPaused && status == models.AgentJobStatusPaused
}

func buildTrigger(j models.AgentJob, now time.Time) (quartz.Trigger, error) {
	switch j.ScheduleType {
	case models.AgentJobScheduleTypeAt:
		if j.RunAt == nil {
			return nil, fmt.Errorf("run_at is required for schedule_type=at")
		}
		delay := j.RunAt.Sub(now)
		if delay < 0 {
			delay = 0
		}
		return quartz.NewRunOnceTrigger(delay), nil

	case models.AgentJobScheduleTypeCron:
		return schedule.CronTrigger(j)

	case models.AgentJobScheduleTypeRepeat:
		return schedule.RepeatTrigger(j, now)

	default:
		return nil, fmt.Errorf("unsupported schedule_type %q", j.ScheduleType)
	}
}

// computeNextRunAt is the job's next run after the given time (schedule.NextRunAt).
func computeNextRunAt(j models.AgentJob, after time.Time) (*time.Time, error) {
	return schedule.NextRunAt(j, after)
}
