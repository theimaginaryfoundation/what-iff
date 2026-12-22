package scheduler

import (
	"context"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Two separate limits apply to agent jobs (ADR 0x064). Neither stands in for the other.
//
//   - Rate: a user starts at most schedulerMaxExecutionsPerWindow runs in any
//     schedulerExecutionWindow, counted from the run log (datastore.ReserveAgentJobRun). A run
//     takes its slot when it starts and keeps it for the whole window, however it ends.
//   - Concurrency: one run per job at a time, across instances (run_claim.go). There is no limit on
//     how many different jobs a user has running at once.

// Decisions logRunLimit reports.
const (
	runLimitAllowed  = "allowed"
	runLimitDeferred = "deferred"
	runLimitSkipped  = "skipped"
	runLimitRefused  = "refused" // Run now, before the run was accepted
)

// runSource is how the run log names what started a run.
func (o executionOptions) runSource() models.AgentJobRunSource {
	if o.manual {
		return models.AgentJobRunManual
	}
	return models.AgentJobRunScheduled
}

// discardRun gives back the slot of a run that turned out not to be one: the plan or credits
// refused it. Best effort; otherwise the slot frees itself when the window has passed.
func (m *Manager) discardRun(ctx context.Context, userID, agentJobID, runID uuid.UUID) {
	if err := m.ds.DiscardAgentJobRun(context.WithoutCancel(ctx), userID, runID); err != nil {
		m.logger.Warn("failed to take a refused run out of the agent job run log",
			zap.String("agent_job_id", agentJobID.String()),
			zap.Error(err),
		)
	}
}

// logRunLimit writes what a run limit decision was based on, so "the limit was reached with fewer
// than 10 runs" can be answered from the logs: the limit, the runs already in the window and what
// started them, the window's bounds, whose limit it is, and, separately, how many of the user's jobs
// are running now. It logs ids and counts only, never a prompt or title. An allowed run is logged at
// debug.
func (m *Manager) logRunLimit(ctx context.Context, decision string, userID, agentJobID uuid.UUID, source models.AgentJobRunSource, used models.AgentJobRunWindow) {
	level := zapcore.InfoLevel
	if decision == runLimitAllowed {
		level = zapcore.DebugLevel
	}
	entry := m.logger.Check(level, "agent job run limit")
	if entry == nil {
		return
	}
	fields := []zap.Field{
		zap.String("decision", decision),
		zap.String("scope", "user"),
		zap.String("user_id", userID.String()),
		zap.String("agent_job_id", agentJobID.String()),
		zap.String("source", string(source)),
		zap.Int("limit", schedulerMaxExecutionsPerWindow),
		zap.Int("runs_in_window", used.Count()),
		zap.Int("runs_scheduled", used.BySource[models.AgentJobRunScheduled]),
		zap.Int("runs_manual", used.BySource[models.AgentJobRunManual]),
		zap.Int("runs_webhook", used.BySource[models.AgentJobRunWebhook]),
		zap.Time("window_start", used.Since),
		zap.Time("window_end", used.Since.Add(schedulerExecutionWindow)),
	}
	if retryAt := retryAtFromExecutionTimes(used.StartedAt, schedulerMaxExecutionsPerWindow, schedulerExecutionWindow); retryAt != nil {
		fields = append(fields, zap.Time("next_slot_at", *retryAt))
	}
	if active, err := m.ds.CountActiveAgentJobs(ctx, userID, time.Now().UTC()); err != nil {
		fields = append(fields, zap.NamedError("active_jobs_error", err))
	} else {
		fields = append(fields, zap.Int("active_jobs", active))
	}
	entry.Write(fields...)
}
