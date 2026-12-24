package scheduler

import (
	"context"
	"errors"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// skipForAccountAccess skips a run whose account the build refuses or could not check
// (datastore.CheckAccountAccess), and reports whether it did. No run is recorded and nothing is
// posted: the job stays active, and its runs pick up again once the account is allowed.
func (m *Manager) skipForAccountAccess(ctx context.Context, job *models.AgentJob, opts executionOptions, err error) bool {
	var refused *datastore.AccountRefusedError
	switch {
	case errors.As(err, &refused):
		m.logger.Info("skipping agent job run: account refused",
			zap.String("agent_job_id", job.ID.String()), zap.String("code", refused.Code))
	case errors.Is(err, datastore.ErrAccountCheckFailed):
		m.logger.Warn("skipping agent job run: could not check the account",
			zap.String("agent_job_id", job.ID.String()), zap.Error(err))
		// A one-off job has used up its trigger; reconcile gives it another, so it still runs.
		if job.ScheduleType == models.AgentJobScheduleTypeAt && !opts.manual {
			m.cleanupScheduledAgentJob(job.ID)
		}
	default:
		return false
	}
	recordRun(ctx, runOutcomeSkippedInactive)
	return true
}
