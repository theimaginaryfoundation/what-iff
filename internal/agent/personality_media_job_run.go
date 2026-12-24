package agent

import (
	"context"
	"errors"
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

// enqueuePersonalityMediaJob starts work in the background as job, unless another personality
// background job of the user is running (ErrPersonalityMediaJobActive). work gets the job's id and
// returns the job's result id.
func (a *Agent) enqueuePersonalityMediaJob(
	ctx context.Context,
	userID uuid.UUID,
	job models.Job,
	work func(ctx context.Context, jobID uuid.UUID) (resultID uuid.UUID, err error),
) (*models.Job, error) {
	// Before the job exists: one created without a worker would hold the user's slot for nothing.
	detachedCtx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, errors.New("user ID not found in context")
	}
	job.Status = models.JobStatusPending
	created, active, err := a.ds.CreatePersonalityMediaJob(ctx, userID, job)
	if err != nil {
		return nil, fmt.Errorf("create %s job: %w", job.JobType, err)
	}
	if active != nil {
		return nil, &ErrPersonalityMediaJobActive{Job: active}
	}
	a.logger.Info("personality media job enqueued",
		zap.String("job_id", created.ID.String()),
		zap.String("job_type", created.JobType),
		zap.String("user_id", userID.String()),
		zap.String("reference", created.Reference))

	go a.runPersonalityMediaJob(detachedCtx, created, func(runCtx context.Context) (uuid.UUID, error) {
		return work(runCtx, created.ID)
	})
	return created, nil
}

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
