package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func repeatIntP(v int) *int { return &v }

func repeatScheduleUpdate(intervalMinutes, maxRuns int, next time.Time) models.AgentJobScheduleUpdate {
	return models.AgentJobScheduleUpdate{
		ScheduleInput:         "every few minutes, a few times",
		ScheduleType:          models.AgentJobScheduleTypeRepeat,
		Timezone:              "UTC",
		NextRunAt:             &next,
		RepeatIntervalMinutes: repeatIntP(intervalMinutes),
		RepeatMaxRuns:         repeatIntP(maxRuns),
	}
}

func createRepeatAgentJob(t *testing.T, ds *Datastore, intervalMinutes, maxRuns int) *models.AgentJob {
	t.Helper()
	userID := createAgentJobTestUser(t, ds)
	next := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	job := baseAgentJobModel()
	job.ScheduleType = models.AgentJobScheduleTypeRepeat
	job.ScheduleInput = "every 30 minutes, 5 times"
	job.NextRunAt = &next
	job.RepeatIntervalMinutes = repeatIntP(intervalMinutes)
	job.RepeatMaxRuns = repeatIntP(maxRuns)
	created, err := ds.CreateAgentJob(context.Background(), userID, job)
	require.NoError(t, err)
	return created
}

func TestCreateAgentJob_Repeat(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	created := createRepeatAgentJob(t, ds, 30, 5)

	assert.Equal(t, models.AgentJobScheduleTypeRepeat, created.ScheduleType)
	require.NotNil(t, created.RepeatIntervalMinutes)
	require.NotNil(t, created.RepeatMaxRuns)
	assert.Equal(t, 30, *created.RepeatIntervalMinutes)
	assert.Equal(t, 5, *created.RepeatMaxRuns)
	assert.Equal(t, 0, created.RepeatRunCount)
}

// A run of a repeat job counts towards its series as well as the job's lifetime runs; a run of
// any other job leaves the series counter alone.
func TestRecordAgentJobRun_CountsRepeatRuns(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	job := createRepeatAgentJob(t, ds, 30, 5)
	next := time.Now().UTC().Add(30 * time.Minute)
	got, err := ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", &next, "", nil)
	require.NoError(t, err)
	got, err = ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", &next, "provider down", nil)
	require.NoError(t, err)
	assert.Equal(t, 2, got.RepeatRunCount, "failed runs count")
	assert.Equal(t, 2, got.RunCount)

	cronUser := createAgentJobTestUser(t, ds)
	cron, err := ds.CreateAgentJob(ctx, cronUser, baseAgentJobModel())
	require.NoError(t, err)
	got, err = ds.RecordAgentJobRun(ctx, cronUser, cron.ID, time.Now().UTC(), "UTC", nil, "", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, got.RunCount)
	assert.Equal(t, 0, got.RepeatRunCount)
}

func TestUpdateAgentJobSchedule_RepeatSeries(t *testing.T) {
	ctx := context.Background()
	next := time.Now().UTC().Add(time.Hour).Truncate(time.Second)

	t.Run("editing a series under way keeps its runs", func(t *testing.T) {
		ds, cleanup := newAgentJobTestDatastore(t)
		defer cleanup()
		job := createRepeatAgentJob(t, ds, 30, 5)
		for i := 0; i < 3; i++ {
			_, err := ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", &next, "", nil)
			require.NoError(t, err)
		}

		got, err := ds.UpdateAgentJobSchedule(ctx, job.UserID, job.ID, repeatScheduleUpdate(60, 8, next))
		require.NoError(t, err)
		assert.Equal(t, 3, got.RepeatRunCount)
		assert.Equal(t, 60, *got.RepeatIntervalMinutes)
		assert.Equal(t, 8, *got.RepeatMaxRuns)
	})

	t.Run("asking for no more runs than are done is refused", func(t *testing.T) {
		ds, cleanup := newAgentJobTestDatastore(t)
		defer cleanup()
		job := createRepeatAgentJob(t, ds, 30, 5)
		for i := 0; i < 3; i++ {
			_, err := ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", &next, "", nil)
			require.NoError(t, err)
		}

		_, err := ds.UpdateAgentJobSchedule(ctx, job.UserID, job.ID, repeatScheduleUpdate(30, 3, next))
		require.ErrorIs(t, err, ErrAgentJobRepeatRunsDone)
		var done *RepeatRunsDoneError
		require.ErrorAs(t, err, &done)
		assert.Equal(t, 3, done.Done)

		unchanged, err := ds.GetAgentJob(ctx, job.UserID, job.ID)
		require.NoError(t, err)
		assert.Equal(t, 5, *unchanged.RepeatMaxRuns, "nothing was saved")
	})

	t.Run("a finished series starts over and the job runs again", func(t *testing.T) {
		ds, cleanup := newAgentJobTestDatastore(t)
		defer cleanup()
		job := createRepeatAgentJob(t, ds, 30, 2)
		complete := models.AgentJobStatusComplete
		_, err := ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", &next, "", nil)
		require.NoError(t, err)
		_, err = ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", nil, "", &complete)
		require.NoError(t, err)

		got, err := ds.UpdateAgentJobSchedule(ctx, job.UserID, job.ID, repeatScheduleUpdate(30, 2, next))
		require.NoError(t, err)
		assert.Equal(t, 0, got.RepeatRunCount)
		assert.Equal(t, models.AgentJobStatusActive, got.Status)
		assert.Equal(t, 2, got.RunCount, "lifetime runs are kept")
	})

	t.Run("a recurring job switched to repeat starts a new series", func(t *testing.T) {
		ds, cleanup := newAgentJobTestDatastore(t)
		defer cleanup()
		userID := createAgentJobTestUser(t, ds)
		cron, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
		require.NoError(t, err)
		for i := 0; i < 4; i++ {
			_, err := ds.RecordAgentJobRun(ctx, userID, cron.ID, time.Now().UTC(), "UTC", &next, "", nil)
			require.NoError(t, err)
		}

		got, err := ds.UpdateAgentJobSchedule(ctx, userID, cron.ID, repeatScheduleUpdate(30, 3, next))
		require.NoError(t, err)
		assert.Equal(t, models.AgentJobScheduleTypeRepeat, got.ScheduleType)
		assert.Equal(t, 0, got.RepeatRunCount)
	})

	t.Run("switching away from repeat clears the series", func(t *testing.T) {
		ds, cleanup := newAgentJobTestDatastore(t)
		defer cleanup()
		job := createRepeatAgentJob(t, ds, 30, 5)
		_, err := ds.RecordAgentJobRun(ctx, job.UserID, job.ID, time.Now().UTC(), "UTC", &next, "", nil)
		require.NoError(t, err)

		cronExpr := "0 0 9 ? * *"
		got, err := ds.UpdateAgentJobSchedule(ctx, job.UserID, job.ID, models.AgentJobScheduleUpdate{
			ScheduleInput: "every day at 9", ScheduleType: models.AgentJobScheduleTypeCron, Schedule: &cronExpr, Timezone: "UTC", NextRunAt: &next,
		})
		require.NoError(t, err)
		assert.Nil(t, got.RepeatIntervalMinutes)
		assert.Nil(t, got.RepeatMaxRuns)
		assert.Equal(t, 0, got.RepeatRunCount)
	})

	t.Run("a repeat schedule without its fields is refused", func(t *testing.T) {
		ds, cleanup := newAgentJobTestDatastore(t)
		defer cleanup()
		job := createRepeatAgentJob(t, ds, 30, 5)
		bad := repeatScheduleUpdate(30, 5, next)
		bad.RepeatMaxRuns = nil
		_, err := ds.UpdateAgentJobSchedule(ctx, job.UserID, job.ID, bad)
		require.ErrorIs(t, err, ErrInvalidAgentSchedule)
	})
}
