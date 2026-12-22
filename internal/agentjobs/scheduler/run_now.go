package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// ErrRunLimitReached is what a *RunLimitError matches with errors.Is.
var ErrRunLimitReached = errors.New("agent job run limit reached")

// RunLimitError is returned by RunAgentJobNow when the user has used up the per-user execution
// window (schedulerMaxExecutionsPerWindow runs per schedulerExecutionWindow). RetryAt is when the
// window next frees a slot.
type RunLimitError struct {
	Limit   int
	Window  time.Duration
	RetryAt *time.Time
}

func (e *RunLimitError) Error() string {
	if e.RetryAt != nil {
		return fmt.Sprintf("agent job run limit reached (%d per %s); next run allowed at %s", e.Limit, e.Window, e.RetryAt.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("agent job run limit reached (%d per %s)", e.Limit, e.Window)
}

// Is makes errors.Is(err, ErrRunLimitReached) hold for any *RunLimitError.
func (e *RunLimitError) Is(target error) bool { return target == ErrRunLimitReached }

// ErrJobAlreadyRunning is returned by RunAgentJobNow when a run of the same job is already
// executing, on this instance or another one (its datastore claim is held).
var ErrJobAlreadyRunning = errors.New("agent job is already running")

// RunAgentJobNow triggers an agent job execution asynchronously outside normal schedule recurrence.
//
// It works on every instance while the manager is running, leader or follower: a manual run needs
// only the datastore and the agent (never the quartz scheduler, which exists on the leader alone),
// and the per-chat turn gate orders it against any scheduled run of the same job on the leader.
// Before issue #427 it required the local quartz scheduler, so with more than one API instance a
// request that landed on a follower failed with ErrSchedulerNotActive.
//
// It returns ErrSchedulerNotActive only when the manager is not running here (not started, its
// start failed, or it was stopped), and a *RunLimitError when the user is already over the
// execution window, so the caller can say so instead of the run being skipped later. That check only
// reads the window; the run takes its slot when it executes. So clicks at the same moment near the
// limit can all be accepted, and those that then find no slot are skipped with a chat message.
//
// It also claims the job in the datastore (acquireAgentJobRunClaim) before accepting the run, and
// returns ErrJobAlreadyRunning when a run of the same job is already executing on any instance, so
// the user is told instead of the run being skipped silently later. The run keeps that claim.
func (m *Manager) RunAgentJobNow(ctx context.Context, userID, id uuid.UUID) error {
	if m == nil || !m.running.Load() {
		return ErrSchedulerNotActive
	}
	if err := m.checkManualRunLimit(ctx, userID, id, time.Now().UTC()); err != nil {
		return err
	}

	m.mu.RLock()
	runningHere := m.inFlight[id]
	m.mu.RUnlock()
	if runningHere {
		recordRun(ctx, runOutcomeSkippedOverlap)
		return ErrJobAlreadyRunning
	}
	execCtx := context.WithoutCancel(ctx)
	release, err := m.acquireAgentJobRunClaim(execCtx, userID, id)
	if err != nil {
		return err
	}

	go m.executeAgentJobDetached(execCtx, userID, id, executionOptions{
		allowPaused:        true,
		manual:             true,
		deferredRetryCount: 0,
		recurrenceHint:     recurrenceBucketUnknown,
		claimRelease:       release,
	})
	return nil
}

// checkManualRunLimit applies the execution-window limit handleSchedulerCongestion enforces, up
// front, so a manual run already over the limit is refused with a *RunLimitError. It is best
// effort (see RunAgentJobNow); the congestion check still runs when the run executes and has the
// last word. If the count cannot be read, the run is let through and that check decides: this is
// congestion control, not billing, so a read error must not block Run now.
func (m *Manager) checkManualRunLimit(ctx context.Context, userID, agentJobID uuid.UUID, now time.Time) error {
	used, err := m.ds.AgentJobRunsSince(ctx, userID, now.Add(-schedulerExecutionWindow))
	if err != nil {
		m.logger.Warn("failed to count agent job runs before a manual run; accepting it",
			zap.String("user_id", userID.String()),
			zap.Error(err),
		)
		return nil
	}
	if used.Count() < schedulerMaxExecutionsPerWindow {
		return nil
	}
	m.logRunLimit(ctx, runLimitRefused, userID, agentJobID, models.AgentJobRunManual, used)
	return &RunLimitError{
		Limit:   schedulerMaxExecutionsPerWindow,
		Window:  schedulerExecutionWindow,
		RetryAt: retryAtFromExecutionTimes(used.StartedAt, schedulerMaxExecutionsPerWindow, schedulerExecutionWindow),
	}
}

// retryAtFromExecutionTimes is when enough runs leave the window for the count to drop below the
// limit. It takes their start times oldest first. With n of them and a limit of l,
// n-l+1 have to age out before a run is allowed, so the answer is times[n-l] + window.
func retryAtFromExecutionTimes(times []time.Time, limit int, window time.Duration) *time.Time {
	if limit <= 0 || len(times) < limit {
		return nil
	}
	at := times[len(times)-limit].Add(window).UTC()
	return &at
}
