package agent

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// personalityMediaJobTimeout bounds one personality background job. It leaves room for a likeness
// call and an image call that each run to the default provider call timeout (10 minutes).
const personalityMediaJobTimeout = 20 * time.Minute

// personalityMediaJobHeartbeat is how often a running job refreshes its row. The slot lookup skips
// jobs without a write for datastore.PersonalityMediaJobStaleAfter. A var so tests can shorten it.
var personalityMediaJobHeartbeat = chatTurnHeartbeatInterval

// runPersonalityMediaJob executes work in the background with standard status transitions. work's
// context ends after personalityMediaJobTimeout; the status writes around it are not bound by it, so
// a run that times out is still recorded as failed.
func (a *Agent) runPersonalityMediaJob(
	parentCtx context.Context,
	job *models.Job,
	work func(context.Context) (resultID uuid.UUID, err error),
) {
	userID := job.UserID
	jobID := job.ID

	// Registered first so it runs last, after the panic guard below; a panic leaves the
	// outcome at its initial value.
	finish := a.startJobRun(parentCtx, job)
	outcome := telemetry.JobOutcomePanic
	defer func() { finish(outcome) }()

	runCtx, ok := middleware.CopyUserToIDContext(parentCtx, context.Background())
	if !ok {
		const msg = "user ID not found in context"
		if _, err := a.ds.UpdateJobStatus(context.Background(), userID, jobID, models.JobStatusFailed, msg); err != nil {
			a.logger.Error("personality media job: failed to mark failed after missing user context",
				zap.String("job_id", jobID.String()),
				zap.Error(err))
		}
		a.logger.Error("personality media job: missing user in context",
			zap.String("job_id", jobID.String()))
		outcome = telemetry.JobOutcomeFailed
		return
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			panicMessage := fmt.Sprintf("panic: %v", recovered)
			if _, err := a.ds.UpdateJobStatus(runCtx, userID, jobID, models.JobStatusFailed, panicMessage); err != nil {
				a.logger.Error("personality media job: failed to mark failed after panic",
					zap.String("job_id", jobID.String()),
					zap.Error(err))
			}
			a.logger.Error("panic recovered in personality media job",
				zap.String("job_id", jobID.String()),
				zap.String("job_type", job.JobType),
				zap.Any("panic", recovered),
				zap.ByteString("stack_trace", debug.Stack()),
			)
		}
	}()

	if _, err := a.ds.UpdateJobStatus(runCtx, userID, jobID, models.JobStatusProcessing, ""); err != nil {
		msg := fmt.Sprintf("mark processing: %v", err)
		if _, failErr := a.ds.UpdateJobStatus(runCtx, userID, jobID, models.JobStatusFailed, msg); failErr != nil {
			a.logger.Error("personality media job: failed to mark failed after processing transition error",
				zap.String("job_id", jobID.String()),
				zap.Error(failErr))
		}
		a.logger.Error("personality media job: failed to mark processing",
			zap.String("job_id", jobID.String()),
			zap.Error(err))
		outcome = telemetry.JobOutcomeFailed
		return
	}

	workCtx, endWork := context.WithTimeout(runCtx, personalityMediaJobTimeout)
	defer endWork()
	go heartbeatJob(workCtx, a.ds, a.logger, personalityMediaJobHeartbeat, job)
	resultID, err := work(workCtx)
	endWork()
	if err != nil {
		if _, failErr := a.ds.UpdateJobStatus(runCtx, userID, jobID, models.JobStatusFailed, providerkeys.FailureText(err)); failErr != nil {
			a.logger.Error("personality media job: failed to mark failed",
				zap.String("job_id", jobID.String()),
				zap.Error(failErr))
		} else {
			a.recordJobFailureCode(runCtx, userID, jobID, err)
		}
		a.logger.Error("personality media job failed",
			zap.String("job_id", jobID.String()),
			zap.String("job_type", job.JobType),
			zap.Error(err))
		outcome = chatJobOutcome(err)
		return
	}

	if _, err := a.ds.SetJobResult(runCtx, userID, jobID, resultID); err != nil {
		msg := fmt.Sprintf("set job result: %v", err)
		if _, failErr := a.ds.UpdateJobStatus(runCtx, userID, jobID, models.JobStatusFailed, msg); failErr != nil {
			a.logger.Error("personality media job: failed to mark failed after set result error",
				zap.String("job_id", jobID.String()),
				zap.Error(failErr))
		}
		a.logger.Error("personality media job: failed to set result",
			zap.String("job_id", jobID.String()),
			zap.Error(err))
		outcome = telemetry.JobOutcomeFailed
		return
	}
	outcome = telemetry.JobOutcomeSuccess
}
