package datastore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// minAgentJobRunGap is how long after a job's run a job it started may first run: the same minimum as
// between the runs of a recurring job, so a job that keeps scheduling its next run can't go faster.
const minAgentJobRunGap = models.MinRepeatIntervalMinutes * time.Minute

// AgentJobTurn is the Datastore as one agent turn writes jobs through it. Creating a job, or making
// one active again by any of the update methods, is held to these limits:
//
//   - The account has fewer than maxActive active jobs (ErrAgentJobActiveLimit).
//   - A job's run starts at most one other job (ErrAgentJobRunStartedJob).
//   - That job first runs at least minAgentJobRunGap later (ErrAgentJobTooSoon).
//
// Starting a finished or paused job again counts like creating one. A one-off job may
// schedule its own successor for as long as it likes: that chain stays a single line. Recurring jobs
// that each start others do add up, until maxActive.
//
// People are not held to them: the API writes through the Datastore itself, which passes its shared
// helpers a nil turn. The three methods those call (admit, resumesAt, startsWithValuesAt) take a nil
// receiver as no limits, so the helpers call them without a check. Safe for concurrent use.
type AgentJobTurn struct {
	*Datastore
	maxActive int
	runJobID  uuid.UUID
	nextRun   NextRunFunc
	// startedAt is the turn's first use of its jobs, to the second: run times are worked out in whole
	// seconds, so "in 5 minutes" may land a fraction of one early.
	startedAt time.Time

	// mu is held for a whole write, so two writes of one turn cannot both be its run's first.
	mu          sync.Mutex
	dialectName string
	// admitted is set by admit: the write under way starts a job.
	admitted bool
	// startedJobID is the job this turn's run has started, uuid.Nil while there is none.
	startedJobID uuid.UUID
}

// NextRunFunc is an active recurring job's next run after the given time: schedule.NextRunAt, which
// this package cannot import.
type NextRunFunc func(job models.AgentJob, after time.Time) (*time.Time, error)

// AgentJobsForTurn returns the job writer for one agent turn; use the same one for the whole turn.
// maxActive 0 means no cap on active jobs. runJobID is the job the turn is a run of, uuid.Nil for a
// turn that is not one.
func (d *Datastore) AgentJobsForTurn(maxActive int, runJobID uuid.UUID, nextRun NextRunFunc) *AgentJobTurn {
	return &AgentJobTurn{Datastore: d, maxActive: maxActive, runJobID: runJobID, nextRun: nextRun, startedAt: time.Now().Truncate(time.Second)}
}

// CreateAgentJob is Datastore.CreateAgentJob within the turn's limits.
func (t *AgentJobTurn) CreateAgentJob(ctx context.Context, userID uuid.UUID, job models.AgentJob) (*models.AgentJob, error) {
	return t.write(ctx, func() (*models.AgentJob, error) {
		return t.createAgentJob(ctx, userID, job, t)
	})
}

// UpdateAgentJobSchedule is Datastore.UpdateAgentJobSchedule within the turn's limits.
func (t *AgentJobTurn) UpdateAgentJobSchedule(ctx context.Context, userID, id uuid.UUID, sched models.AgentJobScheduleUpdate) (*models.AgentJob, error) {
	return t.write(ctx, func() (*models.AgentJob, error) {
		// admit sees only a job that becomes active; this keeps a run from moving up the one it started.
		if id == t.startedJobID && t.tooSoon(sched.NextRunAt) {
			return nil, ErrAgentJobTooSoon
		}
		return t.updateAgentJobSchedule(ctx, userID, id, sched, t)
	})
}

// UpdateAgentJobStatus is Datastore.UpdateAgentJobStatus within the turn's limits.
func (t *AgentJobTurn) UpdateAgentJobStatus(ctx context.Context, userID, id uuid.UUID, status models.AgentJobStatus, lastError string) (*models.AgentJob, error) {
	return t.write(ctx, func() (*models.AgentJob, error) {
		return t.updateAgentJobStatus(ctx, userID, id, status, lastError, t)
	})
}

// UpdateAgentJobParameters is Datastore.UpdateAgentJobParameters within the turn's limits.
func (t *AgentJobTurn) UpdateAgentJobParameters(ctx context.Context, userID, id uuid.UUID, patch models.AgentJobParametersPatch) (*models.AgentJob, error) {
	return t.write(ctx, func() (*models.AgentJob, error) {
		return t.updateAgentJobParameters(ctx, userID, id, patch, t)
	})
}

// write runs one guarded write and, once it is saved, remembers the job a run started.
func (t *AgentJobTurn) write(ctx context.Context, save func() (*models.AgentJob, error)) (*models.AgentJob, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Read before save opens its transaction: it may need a query of its own.
	dialectName, err := t.sqlDialect(ctx)
	if err != nil {
		return nil, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	t.dialectName, t.admitted = dialectName, false
	job, err := save()
	if err == nil && t.admitted && t.runJobID != uuid.Nil && job.ID != t.runJobID {
		t.startedJobID = job.ID
	}
	return job, err
}

// admit checks the turn's limits inside the transaction that is about to create a job (jobID
// uuid.Nil) or make one active. active is false for a new job that waits for parameter values: it is
// still its run's one job, but does not count towards the cap until it has them. firstRun is when the
// job would first run, nil when that is not known. A nil turn, a person's own change, has no limits.
// Errors are ready to return from the datastore.
func (t *AgentJobTurn) admit(ctx context.Context, tx *ent.Tx, userID, jobID uuid.UUID, active bool, firstRun *time.Time) error {
	if t == nil {
		return nil
	}
	err := t.checkLimits(ctx, tx, userID, jobID, active, firstRun)
	switch {
	case err == nil:
		t.admitted = true
		return nil
	case errors.Is(err, ErrAgentJobActiveLimit), errors.Is(err, ErrAgentJobRunStartedJob), errors.Is(err, ErrAgentJobTooSoon):
		t.logger.Info("refused to let an agent start a job", zap.String("user_id", userID.String()),
			zap.String("run_job_id", t.runJobID.String()), zap.Error(err))
		return err
	default:
		t.logger.Error("failed to check the limits on agents starting jobs", zap.String("user_id", userID.String()), zap.Error(err))
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
}

func (t *AgentJobTurn) checkLimits(ctx context.Context, tx *ent.Tx, userID, jobID uuid.UUID, active bool, firstRun *time.Time) error {
	// A run resuming its own job adds no job, so only the cap applies to it.
	if t.runJobID != uuid.Nil && jobID != t.runJobID {
		if t.startedJobID != uuid.Nil && t.startedJobID != jobID {
			return ErrAgentJobRunStartedJob
		}
		if t.tooSoon(firstRun) {
			return ErrAgentJobTooSoon
		}
	}
	if !active || t.maxActive <= 0 {
		return nil
	}
	if err := lockUserRows(ctx, tx, t.dialectName, "active_agent_jobs", userID); err != nil {
		return err
	}
	count, err := tx.AgentJob.Query().
		Where(
			agentjob.HasOwnerWith(user.ID(userID)),
			agentjob.StatusEQ(agentjob.StatusActive),
			agentjob.IDNEQ(jobID),
		).
		Count(ctx)
	if err != nil {
		return fmt.Errorf("count active agent jobs: %w", err)
	}
	if count >= t.maxActive {
		return ErrAgentJobActiveLimit
	}
	return nil
}

// tooSoon reports whether a job this turn's run starts would first run before minAgentJobRunGap.
func (t *AgentJobTurn) tooSoon(firstRun *time.Time) bool {
	return firstRun != nil && firstRun.Before(t.startedAt.Add(minAgentJobRunGap))
}

// resumesAt is when a job first runs if it is made active now: a one-off's stored time (at once if
// that has passed), or a recurring job's next time on its schedule. e needs its owner loaded, whose
// timezone the schedule may follow. nil when the schedule cannot be read; the scheduler pauses such a
// job and says why.
func (t *AgentJobTurn) resumesAt(e *ent.AgentJob) *time.Time {
	if t == nil {
		return nil
	}
	if e.ScheduleType == agentjob.ScheduleTypeAt {
		return e.RunAt
	}
	job := toAgentJobModel(e)
	job.Status = models.AgentJobStatusActive
	next, err := t.nextRun(*job, time.Now())
	if err != nil {
		return nil
	}
	return next
}

// startsWithValuesAt is resumesAt for a job that was waiting for parameter values. Nothing moves its
// stored next run when they arrive, and the scheduler runs an overdue repeat job at once. A nil turn
// may ask too; admit then ignores the answer.
func (t *AgentJobTurn) startsWithValuesAt(e *ent.AgentJob) *time.Time {
	if e.ScheduleType == agentjob.ScheduleTypeRepeat && e.NextRunAt != nil {
		return e.NextRunAt
	}
	return t.resumesAt(e)
}
