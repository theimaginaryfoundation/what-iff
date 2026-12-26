package datastore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	mt "github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

func newAgentJobTurnDatastore(t *testing.T) (*Datastore, uuid.UUID) {
	t.Helper()
	ds, cleanup := newAgentJobTestDatastore(t)
	t.Cleanup(cleanup)
	ds.dialectName.Store(dialect.SQLite) // read from a table this schema does not have
	return ds, createAgentJobTestUser(t, ds)
}

// personJob is a job made the way the Jobs page makes one, in the given status.
func personJob(t *testing.T, ds *Datastore, userID uuid.UUID, status models.AgentJobStatus) *models.AgentJob {
	t.Helper()
	job := baseAgentJobModel()
	job.Status = status
	created, err := ds.CreateAgentJob(context.Background(), userID, job)
	require.NoError(t, err)
	return created
}

func jobStatus(t *testing.T, ds *Datastore, job *models.AgentJob) models.AgentJobStatus {
	t.Helper()
	got, err := ds.GetAgentJob(context.Background(), job.UserID, job.ID)
	require.NoError(t, err)
	return got.Status
}

// inAnHour is a NextRunFunc: every recurring job here next runs an hour from now.
func inAnHour(_ models.AgentJob, after time.Time) (*time.Time, error) {
	next := after.Add(time.Hour)
	return &next, nil
}

func futureSchedule() models.AgentJobScheduleUpdate { return oneOffIn(time.Hour) }

func oneOffIn(d time.Duration) models.AgentJobScheduleUpdate {
	next := time.Now().UTC().Add(d)
	return models.AgentJobScheduleUpdate{ScheduleInput: "in an hour", ScheduleType: models.AgentJobScheduleTypeAt, Timezone: "UTC", RunAt: &next, NextRunAt: &next}
}

func TestAgentJobTurn_ActiveLimitCoversEveryWayToStartAJob(t *testing.T) {
	ds, userID := newAgentJobTurnDatastore(t)
	ctx := context.Background()
	const limit = 2
	paused := personJob(t, ds, userID, models.AgentJobStatusPaused)
	finished := personJob(t, ds, userID, models.AgentJobStatusComplete)
	waiting, err := ds.CreateAgentJob(ctx, userID, newsJobModel())
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusNeedsValues, waiting.Status)
	active := personJob(t, ds, userID, models.AgentJobStatusActive)
	values := models.AgentJobParametersPatch{ParameterValues: &mt.JobParameterValues{"topics": mt.ListValue("AI"), "region": mt.TextValue("EU")}}

	turn := ds.AgentJobsForTurn(limit, uuid.Nil, inAnHour)
	_, err = turn.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err, "jobs that are not active do not count")

	_, err = turn.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.ErrorIs(t, err, ErrAgentJobActiveLimit)
	_, err = turn.UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusActive, "")
	require.ErrorIs(t, err, ErrAgentJobActiveLimit)
	_, err = turn.UpdateAgentJobSchedule(ctx, userID, finished.ID, futureSchedule())
	require.ErrorIs(t, err, ErrAgentJobActiveLimit)
	_, err = turn.UpdateAgentJobParameters(ctx, userID, waiting.ID, values)
	require.ErrorIs(t, err, ErrAgentJobActiveLimit)
	require.Equal(t, models.AgentJobStatusPaused, jobStatus(t, ds, paused))
	require.Equal(t, models.AgentJobStatusComplete, jobStatus(t, ds, finished))
	require.Equal(t, models.AgentJobStatusNeedsValues, jobStatus(t, ds, waiting))

	unfilled, err := turn.CreateAgentJob(ctx, userID, newsJobModel())
	require.NoError(t, err, "a job that waits for parameter values is not active")
	require.Equal(t, models.AgentJobStatusNeedsValues, unfilled.Status)

	// Changing or pausing jobs still works at the limit, and pausing one makes room.
	_, err = turn.UpdateAgentJobSchedule(ctx, userID, active.ID, futureSchedule())
	require.NoError(t, err)
	_, err = turn.UpdateAgentJobStatus(ctx, userID, active.ID, models.AgentJobStatusActive, "")
	require.NoError(t, err)
	_, err = turn.UpdateAgentJobStatus(ctx, userID, active.ID, models.AgentJobStatusPaused, "")
	require.NoError(t, err)
	_, err = turn.UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusActive, "")
	require.NoError(t, err)

	// People are not held to it, and other accounts have their own count.
	personJob(t, ds, userID, models.AgentJobStatusActive)
	_, err = ds.UpdateAgentJobSchedule(ctx, userID, finished.ID, futureSchedule())
	require.NoError(t, err)
	_, err = turn.CreateAgentJob(ctx, createAgentJobTestUser(t, ds), baseAgentJobModel())
	require.NoError(t, err)
	_, err = ds.AgentJobsForTurn(0, uuid.Nil, inAnHour).CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err, "0 is no cap")
}

func TestAgentJobTurn_ARunStartsOneJob(t *testing.T) {
	ds, userID := newAgentJobTurnDatastore(t)
	ctx := context.Background()
	running := personJob(t, ds, userID, models.AgentJobStatusActive)
	paused := personJob(t, ds, userID, models.AgentJobStatusPaused)

	run := ds.AgentJobsForTurn(0, running.ID, inAnHour)
	bad := baseAgentJobModel()
	bad.ChatID = &paused.ID // no such chat
	_, err := run.CreateAgentJob(ctx, userID, bad)
	require.ErrorIs(t, err, ErrChatNotFound)

	first, err := run.CreateAgentJob(ctx, userID, newsJobModel())
	require.NoError(t, err, "a create that failed did not use up the run's one job")
	_, err = run.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.ErrorIs(t, err, ErrAgentJobRunStartedJob)
	_, err = run.UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusActive, "")
	require.ErrorIs(t, err, ErrAgentJobRunStartedJob, "resuming a job counts like creating one")

	// The job it started can still be finished off, and it can pause and resume its own.
	got, err := run.UpdateAgentJobParameters(ctx, userID, first.ID, models.AgentJobParametersPatch{
		ParameterValues: &mt.JobParameterValues{"topics": mt.ListValue("AI"), "region": mt.TextValue("EU")},
	})
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
	for _, status := range []models.AgentJobStatus{models.AgentJobStatusPaused, models.AgentJobStatusActive} {
		_, err = run.UpdateAgentJobStatus(ctx, userID, running.ID, status, "")
		require.NoError(t, err)
	}

	_, err = ds.AgentJobsForTurn(0, running.ID, inAnHour).CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err, "the job's next run may start one too")
}

func TestAgentJobTurn_ConcurrentCreatesInOneRunStartOneJob(t *testing.T) {
	ds, userID := newAgentJobTurnDatastore(t)
	run := ds.AgentJobsForTurn(50, personJob(t, ds, userID, models.AgentJobStatusActive).ID, inAnHour)

	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = run.CreateAgentJob(context.Background(), userID, baseAgentJobModel())
		}()
	}
	wg.Wait()
	started := 0
	for _, err := range errs {
		if err == nil {
			started++
			continue
		}
		require.ErrorIs(t, err, ErrAgentJobRunStartedJob)
	}
	require.Equal(t, 1, started)
}

// A personality that picks the time of its own next check-in is a chain of one-off jobs. It may go on
// for good: each run starts one job, so there is never more than one waiting.
func TestAgentJobTurn_AJobMayKeepSchedulingItsSuccessor(t *testing.T) {
	ds, userID := newAgentJobTurnDatastore(t)
	ctx := context.Background()
	job := personJob(t, ds, userID, models.AgentJobStatusActive)
	for range 20 {
		next, err := ds.AgentJobsForTurn(2, job.ID, inAnHour).CreateAgentJob(ctx, userID, baseAgentJobModel())
		require.NoError(t, err)
		_, err = ds.UpdateAgentJobStatus(ctx, userID, job.ID, models.AgentJobStatusComplete, "")
		require.NoError(t, err)
		job = next
	}
}

// Without a minimum gap that chain could run almost without a break.
func TestAgentJobTurn_AJobARunStartsWaitsForTheMinimumGap(t *testing.T) {
	ds, userID := newAgentJobTurnDatastore(t)
	ctx := context.Background()
	running := personJob(t, ds, userID, models.AgentJobStatusActive)
	oneOff := func(in time.Duration) models.AgentJob {
		at := time.Now().UTC().Add(in)
		job := baseAgentJobModel()
		job.ScheduleType, job.RunAt, job.NextRunAt = models.AgentJobScheduleTypeAt, &at, &at
		return job
	}

	_, err := ds.AgentJobsForTurn(0, uuid.Nil, inAnHour).CreateAgentJob(ctx, userID, oneOff(time.Minute))
	require.NoError(t, err, "a chat turn may schedule something for a minute from now")

	run := ds.AgentJobsForTurn(0, running.ID, inAnHour)
	_, err = run.CreateAgentJob(ctx, userID, oneOff(3*time.Minute))
	require.ErrorIs(t, err, ErrAgentJobTooSoon)
	_, err = run.CreateAgentJob(ctx, userID, oneOff(minAgentJobRunGap-2*time.Second))
	require.ErrorIs(t, err, ErrAgentJobTooSoon, "the gap is not rounded down to the minute")
	soonCron := baseAgentJobModel()
	soonCron.NextRunAt = oneOff(time.Minute).NextRunAt
	_, err = run.CreateAgentJob(ctx, userID, soonCron)
	require.ErrorIs(t, err, ErrAgentJobTooSoon, "a recurring job's first run too")
	inFive := oneOff(minAgentJobRunGap)
	*inFive.RunAt = inFive.RunAt.Truncate(time.Second) // as the schedule parser gives it
	started, err := run.CreateAgentJob(ctx, userID, inFive)
	require.NoError(t, err, "refused creates did not use up the run's one job")
	_, err = run.UpdateAgentJobSchedule(ctx, userID, started.ID, oneOffIn(time.Minute))
	require.ErrorIs(t, err, ErrAgentJobTooSoon, "nor can the run move it up afterwards")
	_, err = run.UpdateAgentJobSchedule(ctx, userID, started.ID, oneOffIn(time.Hour))
	require.NoError(t, err)

	// Starting a finished one-off again is held to it, by a new time or by its old one, long past.
	past := oneOff(-time.Hour)
	past.Status = models.AgentJobStatusComplete
	finished, err := ds.CreateAgentJob(ctx, userID, past)
	require.NoError(t, err)
	run = ds.AgentJobsForTurn(0, running.ID, inAnHour)
	_, err = run.UpdateAgentJobSchedule(ctx, userID, finished.ID, oneOffIn(time.Minute))
	require.ErrorIs(t, err, ErrAgentJobTooSoon)
	_, err = run.UpdateAgentJobStatus(ctx, userID, finished.ID, models.AgentJobStatusActive, "")
	require.ErrorIs(t, err, ErrAgentJobTooSoon)
	_, err = run.UpdateAgentJobSchedule(ctx, userID, finished.ID, oneOffIn(time.Hour))
	require.NoError(t, err)
	_, err = run.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.ErrorIs(t, err, ErrAgentJobRunStartedJob, "starting it again was the run's one job")
}

func TestAgentJobTurn_ARecurringJobARunResumesWaitsForTheMinimumGap(t *testing.T) {
	ds, userID := newAgentJobTurnDatastore(t)
	ctx := context.Background()
	running := personJob(t, ds, userID, models.AgentJobStatusActive)
	paused := personJob(t, ds, userID, models.AgentJobStatusPaused)
	waiting, err := ds.CreateAgentJob(ctx, userID, newsJobModel())
	require.NoError(t, err)
	values := models.AgentJobParametersPatch{ParameterValues: &mt.JobParameterValues{"topics": mt.ListValue("AI"), "region": mt.TextValue("EU")}}

	inAMinute := func(job models.AgentJob, after time.Time) (*time.Time, error) {
		require.Equal(t, models.AgentJobStatusActive, job.Status, "only an active job has a next run")
		next := after.Add(time.Minute)
		return &next, nil
	}
	_, err = ds.AgentJobsForTurn(0, uuid.Nil, inAMinute).UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusActive, "")
	require.NoError(t, err, "a chat turn may")
	_, err = ds.UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusPaused, "")
	require.NoError(t, err)

	soon := ds.AgentJobsForTurn(0, running.ID, inAMinute)
	_, err = soon.UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusActive, "")
	require.ErrorIs(t, err, ErrAgentJobTooSoon)
	_, err = soon.UpdateAgentJobParameters(ctx, userID, waiting.ID, values)
	require.ErrorIs(t, err, ErrAgentJobTooSoon, "its last missing value starts a job too")
	require.Equal(t, models.AgentJobStatusPaused, jobStatus(t, ds, paused))
	require.Equal(t, models.AgentJobStatusNeedsValues, jobStatus(t, ds, waiting))

	_, err = ds.AgentJobsForTurn(0, running.ID, inAnHour).UpdateAgentJobStatus(ctx, userID, paused.ID, models.AgentJobStatusActive, "")
	require.NoError(t, err)
	_, err = ds.AgentJobsForTurn(0, running.ID, inAnHour).UpdateAgentJobParameters(ctx, userID, waiting.ID, values)
	require.NoError(t, err)

	// A repeat job whose stored next run passed while it waited runs as soon as it has its values.
	overdue := newsJobModel()
	interval, runs, past := 60, 3, time.Now().UTC().Add(-time.Minute)
	overdue.ScheduleType, overdue.RepeatIntervalMinutes, overdue.RepeatMaxRuns, overdue.NextRunAt = models.AgentJobScheduleTypeRepeat, &interval, &runs, &past
	late, err := ds.CreateAgentJob(ctx, userID, overdue)
	require.NoError(t, err)
	_, err = ds.AgentJobsForTurn(0, running.ID, inAnHour).UpdateAgentJobParameters(ctx, userID, late.ID, values)
	require.ErrorIs(t, err, ErrAgentJobTooSoon)
}

// Turns on different instances share the account's cap, so on Postgres the count runs under a
// per-user lock.
func TestAgentJobTurn_LocksTheUserBeforeCountingOnPostgres(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	ds.dialectName.Store(dialect.Postgres)
	userID := uuid.New()

	begin := func() *sqlmock.ExpectedExec {
		mock.ExpectBegin()
		mock.ExpectQuery(`FROM "users"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(userID))
		return mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs("active_agent_jobs:" + userID.String())
	}
	begin().WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT COUNT\(.*FROM "agent_jobs"`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(50))
	mock.ExpectRollback()
	_, err = ds.AgentJobsForTurn(50, uuid.Nil, inAnHour).CreateAgentJob(context.Background(), userID, baseAgentJobModel())
	require.ErrorIs(t, err, ErrAgentJobActiveLimit)

	begin().WillReturnError(errors.New("db down"))
	mock.ExpectRollback()
	_, err = ds.AgentJobsForTurn(50, uuid.Nil, inAnHour).CreateAgentJob(context.Background(), userID, baseAgentJobModel())
	require.ErrorIs(t, err, ErrInternalDatastore, "no lock, no job")
	require.NoError(t, mock.ExpectationsWereMet())
}

// A person's own change passes a nil turn: none of the methods the shared helpers call may touch it.
func TestAgentJobTurn_NilHasNoLimits(t *testing.T) {
	t.Parallel()
	var turn *AgentJobTurn
	soon := time.Now()
	require.NoError(t, turn.admit(context.Background(), nil, uuid.New(), uuid.Nil, true, &soon))
	for _, e := range []*ent.AgentJob{
		{ScheduleType: agentjob.ScheduleTypeAt, RunAt: &soon},
		{ScheduleType: agentjob.ScheduleTypeCron},
		{ScheduleType: agentjob.ScheduleTypeRepeat, NextRunAt: &soon},
	} {
		require.NotPanics(t, func() {
			turn.resumesAt(e)
			turn.startsWithValuesAt(e)
		})
	}
}
