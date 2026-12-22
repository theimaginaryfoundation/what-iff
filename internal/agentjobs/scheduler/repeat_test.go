package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func repeatIntPtr(v int) *int { return &v }

func repeatTestJob(intervalMinutes, maxRuns, done int, next *time.Time) *models.AgentJob {
	return &models.AgentJob{
		ID:                    uuid.New(),
		UserID:                uuid.New(),
		ScheduleType:          models.AgentJobScheduleTypeRepeat,
		Status:                models.AgentJobStatusActive,
		Timezone:              "UTC",
		RepeatIntervalMinutes: repeatIntPtr(intervalMinutes),
		RepeatMaxRuns:         repeatIntPtr(maxRuns),
		RepeatRunCount:        done,
		NextRunAt:             next,
	}
}

func TestDeriveStatusAndErrorText_Repeat(t *testing.T) {
	tests := []struct {
		name       string
		done, max  int
		runErr     error
		schedErr   string
		wantStatus *models.AgentJobStatus
		wantErr    string
	}{
		{name: "a run with runs left keeps the job active", done: 2, max: 5},
		{name: "the last run completes the series", done: 4, max: 5, wantStatus: statusPtr(models.AgentJobStatusComplete)},
		{
			name: "a failed last run still completes it and keeps the error", done: 4, max: 5,
			runErr: errors.New("provider down"), wantStatus: statusPtr(models.AgentJobStatusComplete), wantErr: "provider down",
		},
		{
			name: "a stopped last run completes it", done: 0, max: 1,
			runErr: agent.ErrTurnStopped, wantStatus: statusPtr(models.AgentJobStatusComplete), wantErr: StoppedRunText,
		},
		{name: "a failed run with runs left is not terminal", done: 1, max: 5, runErr: errors.New("boom"), wantErr: "boom"},
		{
			name: "a schedule error pauses it like a recurring job", done: 1, max: 5,
			schedErr: ScheduleErrorMarker + " bad", wantStatus: statusPtr(models.AgentJobStatusPaused), wantErr: ScheduleErrorMarker + " bad",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, errText := deriveStatusAndErrorText(repeatTestJob(30, tc.max, tc.done, nil), tc.runErr, tc.schedErr)
			if tc.wantStatus == nil {
				assert.Nil(t, status)
			} else {
				require.NotNil(t, status)
				assert.Equal(t, *tc.wantStatus, *status)
			}
			assert.Contains(t, errText, tc.wantErr)
		})
	}
}

func statusPtr(s models.AgentJobStatus) *models.AgentJobStatus { return &s }

func TestRecordedNextRun_Repeat(t *testing.T) {
	m := &Manager{logger: zap.NewNop()}
	slot := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

	// A scheduled run at its slot records the next slot, one interval on.
	next, errText := m.recordedNextRun(*repeatTestJob(30, 5, 1, &slot), nil, "", slot.Add(3*time.Minute))
	require.Empty(t, errText)
	require.NotNil(t, next)
	assert.Equal(t, slot.Add(30*time.Minute), *next)

	// Run now before the slot leaves the slot as it is.
	next, _ = m.recordedNextRun(*repeatTestJob(30, 5, 1, &slot), nil, "", slot.Add(-10*time.Minute))
	require.NotNil(t, next)
	assert.Equal(t, slot, *next)

	// A Run now that was still going when the slot came up (the slot was skipped as an overlap)
	// passes over it.
	next, _ = m.recordedNextRun(*repeatTestJob(30, 5, 1, &slot), nil, "", slot.Add(5*time.Minute))
	require.NotNil(t, next)
	assert.Equal(t, slot.Add(30*time.Minute), *next)

	// The last run records no next run.
	next, errText = m.recordedNextRun(*repeatTestJob(30, 5, 4, &slot), nil, "", slot)
	assert.Nil(t, next)
	assert.Empty(t, errText)
}

// repeatRunStore serves one repeat job and records what its run writes. The job has no thread and
// CreateChat fails, so a run takes the chat-resolve-failed path: a failed run, which counts.
type repeatRunStore struct {
	fakeDatastoreProvider
	job      *models.AgentJob
	recorded []recordedRun
}

type recordedRun struct {
	next   *time.Time
	errMsg string
	status *models.AgentJobStatus
}

func (s *repeatRunStore) GetAgentJob(_ context.Context, _, _ uuid.UUID) (*models.AgentJob, error) {
	j := *s.job
	return &j, nil
}

func (s *repeatRunStore) RecordAgentJobSkip(context.Context, uuid.UUID, uuid.UUID, *time.Time, string) error {
	return nil
}

func (s *repeatRunStore) RecordAgentJobRun(_ context.Context, _, _ uuid.UUID, _ time.Time, _ string, next *time.Time, errMsg string, status *models.AgentJobStatus) (*models.AgentJob, error) {
	s.recorded = append(s.recorded, recordedRun{next: next, errMsg: errMsg, status: status})
	// Mirror the datastore: a recorded run counts towards the series.
	s.job.RepeatRunCount++
	s.job.NextRunAt = next
	if status != nil {
		s.job.Status = *status
	}
	return s.job, nil
}

func TestExecuteRepeatJobCountsRunsAndCompletesAfterTheLast(t *testing.T) {
	slot := time.Now().UTC().Add(-time.Second)
	store := &repeatRunStore{job: repeatTestJob(30, 3, 0, &slot)}
	sched := &congestionSchedulerStub{}
	m := &Manager{ds: store, logger: zap.NewNop(), sched: sched, inFlight: map[uuid.UUID]bool{}, fingerprints: map[uuid.UUID]string{}}

	for i := 0; i < 3; i++ {
		m.executeAgentJob(context.Background(), store.job.UserID, store.job.ID)
	}
	require.Len(t, store.recorded, 3)

	// Runs 1 and 2 keep the job active and move the next run along the rhythm.
	for i, r := range store.recorded[:2] {
		assert.Nil(t, r.status, "run %d", i+1)
		require.NotNil(t, r.next, "run %d", i+1)
		assert.Equal(t, slot.Add(30*time.Minute), *r.next, "run %d", i+1)
		assert.NotEmpty(t, r.errMsg, "the failed run's error is recorded")
	}
	// Run 3 is the last: the job completes with no next run, though the run failed.
	last := store.recorded[2]
	require.NotNil(t, last.status)
	assert.Equal(t, models.AgentJobStatusComplete, *last.status)
	assert.Nil(t, last.next)
	assert.Equal(t, 3, store.job.RepeatRunCount)

	// A completed series does not run again.
	m.executeAgentJob(context.Background(), store.job.UserID, store.job.ID)
	assert.Len(t, store.recorded, 3)
}

// Run now counts towards the series, also on a paused job, and its last run completes it.
func TestRunNowOnAPausedRepeatJobCountsAndCanComplete(t *testing.T) {
	job := repeatTestJob(60, 2, 1, nil)
	job.Status = models.AgentJobStatusPaused
	store := &repeatRunStore{job: job}
	m := &Manager{ds: store, logger: zap.NewNop(), inFlight: map[uuid.UUID]bool{}, fingerprints: map[uuid.UUID]string{}}

	m.executeAgentJobWithOptions(context.Background(), job.UserID, job.ID, executionOptions{allowPaused: true, manual: true})

	require.Len(t, store.recorded, 1)
	require.NotNil(t, store.recorded[0].status)
	assert.Equal(t, models.AgentJobStatusComplete, *store.recorded[0].status)
	assert.Equal(t, 2, store.job.RepeatRunCount)
}

// A repeat job is rescheduled when its stored next run or interval changes, and not when the
// timezone it would follow changes: it doesn't depend on one.
func TestFingerprint_Repeat(t *testing.T) {
	next := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	base := *repeatTestJob(30, 5, 1, &next)

	moved := base
	later := next.Add(30 * time.Minute)
	moved.NextRunAt = &later
	assert.NotEqual(t, fingerprint(base), fingerprint(moved))

	slower := base
	slower.RepeatIntervalMinutes = repeatIntPtr(60)
	assert.NotEqual(t, fingerprint(base), fingerprint(slower))

	travelled := base
	travelled.EffectiveTimezone = "Asia/Tokyo"
	assert.Equal(t, fingerprint(base), fingerprint(travelled))

	counted := base
	counted.RepeatRunCount = 3
	assert.Equal(t, fingerprint(base), fingerprint(counted), "counting a run alone does not reschedule")
}

func TestBuildTrigger_Repeat(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	next := now.Add(20 * time.Minute)
	trigger, err := buildTrigger(*repeatTestJob(30, 5, 0, &next), now)
	require.NoError(t, err)
	fire, err := trigger.NextFireTime(now.UnixNano())
	require.NoError(t, err)
	assert.Equal(t, next, time.Unix(0, fire).UTC())
}

func TestClassifyRecurrenceBucket_Repeat(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		want    recurrenceBucket
	}{{5, recurrenceBucketShort}, {10, recurrenceBucketShort}, {15, recurrenceBucketMedium}, {60, recurrenceBucketLong}} {
		got, err := classifyRecurrenceBucket(repeatTestJob(tc.minutes, 5, 0, nil), time.Now())
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, "%d minutes", tc.minutes)
	}
}

// nextRunRecordingCongestionStore is a congestion stub that records next-run writes.
type nextRunRecordingCongestionStore struct {
	congestionStoreStub
	nextWrites []time.Time
}

func (s *nextRunRecordingCongestionStore) SetAgentJobNextRunAt(_ context.Context, _, _ uuid.UUID, next *time.Time) (*models.AgentJob, error) {
	if next != nil {
		s.nextWrites = append(s.nextWrites, *next)
	}
	return nil, nil
}

// A scheduled run the run limit skips doesn't count: the series' next run moves to the next time
// on its rhythm, so the series ends one interval later.
func TestSkippedRepeatRunMovesTheNextRunOn(t *testing.T) {
	ds := &nextRunRecordingCongestionStore{congestionStoreStub: congestionStoreStub{countToReturn: schedulerMaxExecutionsPerWindow}}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: &congestionSchedulerStub{}}
	slot := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	job := repeatTestJob(10, 5, 2, &slot)

	_, blocked := m.handleSchedulerCongestion(context.Background(), job.UserID, job.ID, uuid.New(), job, slot.Add(time.Second),
		executionOptions{recurrenceHint: recurrenceBucketShort})

	require.True(t, blocked)
	require.Len(t, ds.nextWrites, 1)
	assert.Equal(t, slot.Add(10*time.Minute), ds.nextWrites[0])
}
