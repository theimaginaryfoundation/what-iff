package datastore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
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
	got, err := ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *job, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next})
	require.NoError(t, err)
	got, err = ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *got, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next, Error: "provider down"})
	require.NoError(t, err)
	assert.Equal(t, 2, got.RepeatRunCount, "failed runs count")
	assert.Equal(t, 2, got.RunCount)

	cronUser := createAgentJobTestUser(t, ds)
	cron, err := ds.CreateAgentJob(ctx, cronUser, baseAgentJobModel())
	require.NoError(t, err)
	got, err = ds.RecordAgentJobRun(ctx, cronUser, models.AgentJobRunRecord{Job: *cron, RunAt: time.Now().UTC(), Timezone: "UTC"})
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
			var err error
			job, err = ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *job, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next})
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
			var err error
			job, err = ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *job, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next})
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
		job, err := ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *job, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next})
		require.NoError(t, err)
		_, err = ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *job, RunAt: time.Now().UTC(), Timezone: "UTC", Status: &complete})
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
			cron, err = ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *cron, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next})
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
		_, err := ds.RecordAgentJobRun(ctx, job.UserID, models.AgentJobRunRecord{Job: *job, RunAt: time.Now().UTC(), Timezone: "UTC", NextRunAt: &next})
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

// A run skipped for the plan or credits may have waited while its schedule was changed. It stores its
// reason, and its next run only when the schedule is still its own.
func TestRecordAgentJobSkip_KeepsAScheduleSavedDuringTheRun(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	skippedTo, saved := now.Add(30*time.Minute), now.Add(24*time.Hour)
	for _, edited := range []bool{false, true} {
		t.Run(fmt.Sprintf("edited=%v", edited), func(t *testing.T) {
			ds, cleanup := newAgentJobTestDatastore(t)
			defer cleanup()
			userID := createAgentJobTestUser(t, ds)
			job, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
			require.NoError(t, err)
			job, err = ds.UpdateAgentJobSchedule(ctx, userID, job.ID, repeatScheduleUpdate(30, 5, now))
			require.NoError(t, err)
			want := skippedTo
			if edited {
				_, err = ds.UpdateAgentJobSchedule(ctx, userID, job.ID, repeatScheduleUpdate(180, 5, saved))
				require.NoError(t, err)
				want = saved
			}

			require.NoError(t, ds.RecordAgentJobSkip(ctx, userID, *job, &skippedTo, "Paused: out of credits"))
			got, err := ds.GetAgentJob(ctx, userID, job.ID)
			require.NoError(t, err)
			require.NotNil(t, got.NextRunAt)
			assert.True(t, want.Equal(*got.NextRunAt), "next run %s, want %s", got.NextRunAt, want)
			assert.Equal(t, "Paused: out of credits", got.LastError)
			assert.Zero(t, got.RunCount)
			require.ErrorIs(t, ds.RecordAgentJobSkip(ctx, uuid.New(), *job, &skippedTo, "x"), ErrAgentJobNotFound)
		})
	}
}

// A run stores the next run and status its own schedule leads to. A schedule saved while the job was
// running has its own, which the run must leave alone.
func TestRecordAgentJobRun_KeepsAScheduleSavedDuringTheRun(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	saved := now.Add(24 * time.Hour)
	complete := models.AgentJobStatusComplete
	oneOff := func(at time.Time) models.AgentJobScheduleUpdate {
		return models.AgentJobScheduleUpdate{ScheduleInput: "then", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &at, Timezone: "UTC", NextRunAt: &at}
	}
	cron := func(expr string, next time.Time) models.AgentJobScheduleUpdate {
		return models.AgentJobScheduleUpdate{ScheduleInput: expr, ScheduleType: models.AgentJobScheduleTypeCron, Schedule: &expr, Timezone: "UTC", NextRunAt: &next}
	}

	tests := []struct {
		name       string
		ran        models.AgentJobScheduleUpdate
		runsBefore int // repeat runs done when the run started
		edit       models.AgentJobScheduleUpdate
		next       *time.Time             // the run's own next run
		status     *models.AgentJobStatus // the run's own status
		wantNext   *time.Time
		wantStatus models.AgentJobStatus
		wantCount  int
	}{
		{name: "a one-off job moved to tomorrow still runs tomorrow",
			ran: oneOff(now), edit: oneOff(saved), status: &complete,
			wantNext: &saved, wantStatus: models.AgentJobStatusActive},
		{name: "a recurring job keeps its new next run",
			ran: cron("0 0 9 ? * *", now), edit: cron("0 0 18 ? * *", saved), next: &now,
			wantNext: &saved, wantStatus: models.AgentJobStatusActive},
		{name: "a one-off job made a series starts it after the run",
			ran: oneOff(now), edit: repeatScheduleUpdate(30, 5, saved), status: &complete,
			wantNext: &saved, wantStatus: models.AgentJobStatusActive},
		{name: "a series given more runs during its last run goes on",
			ran: repeatScheduleUpdate(30, 2, now), runsBefore: 1, edit: repeatScheduleUpdate(30, 5, saved), status: &complete,
			wantNext: &saved, wantStatus: models.AgentJobStatusActive, wantCount: 2},
		{name: "a series cut to the run under way ends with it",
			ran: repeatScheduleUpdate(30, 5, now), runsBefore: 1, edit: repeatScheduleUpdate(30, 2, saved), next: &now,
			wantStatus: models.AgentJobStatusComplete, wantCount: 2},
		{name: "the same schedule saved again changes nothing",
			ran: oneOff(now), edit: oneOff(now), status: &complete,
			wantStatus: models.AgentJobStatusComplete},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds, cleanup := newAgentJobTestDatastore(t)
			defer cleanup()
			userID := createAgentJobTestUser(t, ds)
			job, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
			require.NoError(t, err)
			job, err = ds.UpdateAgentJobSchedule(ctx, userID, job.ID, tc.ran)
			require.NoError(t, err)
			for range tc.runsBefore {
				job, err = ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *job, RunAt: now, NextRunAt: job.NextRunAt})
				require.NoError(t, err)
			}

			_, err = ds.UpdateAgentJobSchedule(ctx, userID, job.ID, tc.edit)
			require.NoError(t, err)
			got, err := ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *job, RunAt: now, NextRunAt: tc.next, Error: "note", Status: tc.status})
			require.NoError(t, err)

			assert.Equal(t, tc.wantStatus, got.Status)
			if tc.wantNext == nil {
				assert.Nil(t, got.NextRunAt)
			} else {
				require.NotNil(t, got.NextRunAt)
				assert.True(t, tc.wantNext.Equal(*got.NextRunAt), "next run %s", got.NextRunAt)
			}
			assert.Equal(t, tc.wantCount, got.RepeatRunCount)
			assert.Equal(t, tc.runsBefore+1, got.RunCount, "the run itself is always recorded")
			assert.Equal(t, "note", got.LastError)
		})
	}
}
