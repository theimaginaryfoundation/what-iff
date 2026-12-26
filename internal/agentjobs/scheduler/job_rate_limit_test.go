package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/reugn/go-quartz/quartz"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type congestionStoreStub struct {
	countToReturn int // runs already in the window, unless times is set
	countErr      error
	times         []time.Time
	messages      []models.ChatMessage
	skips         []string // reasons given to RecordAgentJobSkip
	runs          []models.AgentJobRunRecord
	recordErr     error
}

func (s *congestionStoreStub) TryAcquireSchedulerLeaderLock(ctx context.Context, lockKey int64) (datastore.SchedulerLeaderLock, bool, error) {
	return nil, false, nil
}

func (s *congestionStoreStub) ListAgentJobsForScheduler(ctx context.Context) ([]*models.AgentJob, error) {
	return nil, nil
}

func (s *congestionStoreStub) SetAgentJobNextRunAt(ctx context.Context, userID, id uuid.UUID, nextRunAt *time.Time) (*models.AgentJob, error) {
	return nil, nil
}

func (s *congestionStoreStub) GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error) {
	return nil, nil
}

func (s *congestionStoreStub) AgentJobRunsSince(_ context.Context, _ uuid.UUID, since time.Time) (models.AgentJobRunWindow, error) {
	times := s.times
	if times == nil {
		for range s.countToReturn {
			times = append(times, since.Add(time.Minute))
		}
	}
	return models.AgentJobRunWindow{Since: since, StartedAt: times}, s.countErr
}

func (s *congestionStoreStub) ReserveAgentJobRun(ctx context.Context, run models.AgentJobRunStart, limit int, window time.Duration) (uuid.UUID, models.AgentJobRunWindow, error) {
	used, err := s.AgentJobRunsSince(ctx, run.UserID, run.StartedAt.Add(-window))
	if err != nil || used.Count() >= limit {
		return uuid.Nil, used, err
	}
	return uuid.New(), used, nil
}

func (s *congestionStoreStub) DiscardAgentJobRun(context.Context, uuid.UUID, uuid.UUID) error {
	return nil
}

func (s *congestionStoreStub) CountActiveAgentJobs(context.Context, uuid.UUID, time.Time) (int, error) {
	return 1, nil
}

func (s *congestionStoreStub) RecordAgentJobRun(ctx context.Context, userID uuid.UUID, run models.AgentJobRunRecord) (*models.AgentJob, error) {
	s.runs = append(s.runs, run)
	return nil, s.recordErr
}

func (s *congestionStoreStub) RecordAgentJobSkip(_ context.Context, _ uuid.UUID, _ models.AgentJob, _ *time.Time, reason string) error {
	s.skips = append(s.skips, reason)
	return nil
}

func (s *congestionStoreStub) SetAgentJobChat(ctx context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error) {
	return nil, nil
}

// ClaimAgentJobRun always grants the claim: these tests run one job at a time.
func (s *congestionStoreStub) ClaimAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID, now, until time.Time) (bool, error) {
	return true, nil
}

func (s *congestionStoreStub) ReleaseAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID) error {
	return nil
}

func (s *congestionStoreStub) CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	return nil, nil
}

func (s *congestionStoreStub) GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error) {
	return nil, nil
}

func (s *congestionStoreStub) CheckAccountAccess(context.Context, uuid.UUID) error { return nil }

func (s *congestionStoreStub) CreateChatMessage(ctx context.Context, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error) {
	s.messages = append(s.messages, chatMessage)
	msg := chatMessage
	return &msg, nil
}

type congestionSchedulerStub struct {
	scheduleCalls int
	scheduleErr   error
}

func (s *congestionSchedulerStub) Start(context.Context) {}
func (s *congestionSchedulerStub) IsStarted() bool       { return true }
func (s *congestionSchedulerStub) GetJobKeys(...quartz.Matcher[quartz.ScheduledJob]) ([]*quartz.JobKey, error) {
	return nil, nil
}
func (s *congestionSchedulerStub) GetScheduledJob(*quartz.JobKey) (quartz.ScheduledJob, error) {
	return nil, nil
}
func (s *congestionSchedulerStub) DeleteJob(*quartz.JobKey) error { return nil }
func (s *congestionSchedulerStub) PauseJob(*quartz.JobKey) error  { return nil }
func (s *congestionSchedulerStub) ResumeJob(*quartz.JobKey) error { return nil }
func (s *congestionSchedulerStub) Clear() error                   { return nil }
func (s *congestionSchedulerStub) Wait(context.Context)           {}
func (s *congestionSchedulerStub) Stop()                          {}
func (s *congestionSchedulerStub) ScheduleJob(*quartz.JobDetail, quartz.Trigger) error {
	s.scheduleCalls++
	return s.scheduleErr
}

func TestHandleSchedulerCongestion_ShortRecurrenceSkipsWithSystemMessage(t *testing.T) {
	ds := &congestionStoreStub{countToReturn: schedulerMaxExecutionsPerWindow}
	sched := &congestionSchedulerStub{}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: sched}

	_, blocked := m.handleSchedulerCongestion(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(),
		executionOptions{deferredRetryCount: 0, recurrenceHint: recurrenceBucketShort},
	)
	if !blocked {
		t.Fatalf("expected blocked=true")
	}
	if sched.scheduleCalls != 0 {
		t.Fatalf("expected no deferred retry scheduling")
	}
	if len(ds.messages) != 1 {
		t.Fatalf("expected one skip message, got %d", len(ds.messages))
	}
	if ds.messages[0].GenerationPersonality != schedulerSystemGenerationPersonality {
		t.Fatalf("expected generation personality %q, got %q", schedulerSystemGenerationPersonality, ds.messages[0].GenerationPersonality)
	}
	if ds.messages[0].GenerationModel != schedulerSystemGenerationModel {
		t.Fatalf("expected generation model %q, got %q", schedulerSystemGenerationModel, ds.messages[0].GenerationModel)
	}
}

func TestHandleSchedulerCongestion_MediumRecurrenceDefersOnceThenAborts(t *testing.T) {
	ds := &congestionStoreStub{countToReturn: schedulerMaxExecutionsPerWindow}
	sched := &congestionSchedulerStub{}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: sched}

	_, blockedFirst := m.handleSchedulerCongestion(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(),
		executionOptions{deferredRetryCount: 0, recurrenceHint: recurrenceBucketMedium},
	)
	if !blockedFirst || sched.scheduleCalls != 1 {
		t.Fatalf("expected first call to defer once")
	}
	if len(ds.messages) != 0 {
		t.Fatalf("expected no message on first defer")
	}

	_, blockedSecond := m.handleSchedulerCongestion(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(),
		executionOptions{deferredRetryCount: 1, recurrenceHint: recurrenceBucketMedium},
	)
	if !blockedSecond {
		t.Fatalf("expected second call to remain blocked")
	}
	if sched.scheduleCalls != 1 {
		t.Fatalf("expected no second defer for medium recurrence")
	}
	if len(ds.messages) != 1 {
		t.Fatalf("expected one skip message after medium retry exhausted")
	}
}

func TestHandleSchedulerCongestion_LongRecurrenceAllowsTwoDeferredRetries(t *testing.T) {
	ds := &congestionStoreStub{countToReturn: schedulerMaxExecutionsPerWindow}
	sched := &congestionSchedulerStub{}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: sched}

	m.handleSchedulerCongestion(
		context.Background(), uuid.New(), uuid.New(), uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(), executionOptions{deferredRetryCount: 0, recurrenceHint: recurrenceBucketLong},
	)
	m.handleSchedulerCongestion(
		context.Background(), uuid.New(), uuid.New(), uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(), executionOptions{deferredRetryCount: 1, recurrenceHint: recurrenceBucketLong},
	)
	m.handleSchedulerCongestion(
		context.Background(), uuid.New(), uuid.New(), uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(), executionOptions{deferredRetryCount: 2, recurrenceHint: recurrenceBucketLong},
	)

	if sched.scheduleCalls != 2 {
		t.Fatalf("expected two deferred retries for long recurrence, got %d", sched.scheduleCalls)
	}
	if len(ds.messages) != 1 {
		t.Fatalf("expected one final skip message after retries exhausted, got %d", len(ds.messages))
	}
}

func TestHandleSchedulerCongestion_DeferSchedulingFailureSkipsExecution(t *testing.T) {
	ds := &congestionStoreStub{countToReturn: schedulerMaxExecutionsPerWindow}
	sched := &congestionSchedulerStub{scheduleErr: errors.New("transient scheduler failure")}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: sched}

	_, blocked := m.handleSchedulerCongestion(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(),
		executionOptions{deferredRetryCount: 0, recurrenceHint: recurrenceBucketMedium},
	)

	if !blocked {
		t.Fatalf("expected blocked=true when defer scheduling fails")
	}
	if len(ds.messages) != 1 {
		t.Fatalf("expected one infra skip message on defer scheduling failure, got %d", len(ds.messages))
	}
	if ds.messages[0].Message != schedulerSkipInfraMessage {
		t.Fatalf("expected infra skip message %q, got %q", schedulerSkipInfraMessage, ds.messages[0].Message)
	}
}

func TestHandleSchedulerCongestion_SchedulerInactiveSkipsExecution(t *testing.T) {
	ds := &congestionStoreStub{countToReturn: schedulerMaxExecutionsPerWindow}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: nil}

	_, blocked := m.handleSchedulerCongestion(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(),
		executionOptions{deferredRetryCount: 0, recurrenceHint: recurrenceBucketMedium},
	)

	if !blocked {
		t.Fatalf("expected blocked=true when scheduler is inactive")
	}
	if len(ds.messages) != 1 {
		t.Fatalf("expected one infra skip message when scheduler is inactive, got %d", len(ds.messages))
	}
	if ds.messages[0].Message != schedulerSkipInfraMessage {
		t.Fatalf("expected infra skip message %q, got %q", schedulerSkipInfraMessage, ds.messages[0].Message)
	}
}

func TestHandleSchedulerCongestion_CountErrorSkipsExecution(t *testing.T) {
	ds := &congestionStoreStub{
		countErr: errors.New("datastore unavailable"),
	}
	m := &Manager{ds: ds, logger: zap.NewNop(), sched: &congestionSchedulerStub{}}

	_, blocked := m.handleSchedulerCongestion(
		context.Background(),
		uuid.New(),
		uuid.New(),
		uuid.New(),
		&models.AgentJob{ScheduleType: models.AgentJobScheduleTypeCron},
		time.Now().UTC(),
		executionOptions{deferredRetryCount: 0, recurrenceHint: recurrenceBucketShort},
	)

	if !blocked {
		t.Fatalf("expected blocked=true when congestion check fails")
	}
	if len(ds.messages) != 1 {
		t.Fatalf("expected one infra skip message when congestion check fails, got %d", len(ds.messages))
	}
	if ds.messages[0].Message != schedulerSkipInfraMessage {
		t.Fatalf("expected infra skip message %q, got %q", schedulerSkipInfraMessage, ds.messages[0].Message)
	}
}

// A one-off job has no later run, so a run that cannot go ahead is tried again before the job ends as
// failed. A run made by hand, and an instance that is no longer the leader, leave it to run at its time.
func TestHandleSchedulerCongestion_OneOffJobThatCannotRunYet(t *testing.T) {
	failure := errors.New("datastore unavailable")
	last := executionOptions{deferredRetryCount: schedulerLongRecurrenceRetryLimit, recurrenceHint: recurrenceBucketLong}
	for _, tc := range []struct {
		name            string
		runs            int // runs already in the window
		countErr        error
		recordErr       error
		opts            executionOptions
		notLeader       bool
		wantRetry       bool
		wantFailed      bool
		wantMessage     bool
		wantRescheduled bool
	}{
		{name: "limit unreadable: tried again", countErr: failure, wantRetry: true},
		{name: "limit still unreadable: fails", countErr: failure, opts: last, wantFailed: true, wantMessage: true},
		{name: "failure not stored: scheduled again", countErr: failure, recordErr: failure, opts: last, wantFailed: true, wantMessage: true, wantRescheduled: true},
		{name: "limit unreadable, no longer leader: left for the next one", countErr: failure, notLeader: true},
		{name: "over the limit, no longer leader: left for the next one", runs: schedulerMaxExecutionsPerWindow, notLeader: true},
		{name: "cancelled", countErr: context.Canceled},
		{name: "run by hand", countErr: failure, opts: executionOptions{manual: true}, wantMessage: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := &congestionStoreStub{countToReturn: tc.runs, countErr: tc.countErr, recordErr: tc.recordErr}
			sched := &congestionSchedulerStub{}
			job := &models.AgentJob{ID: uuid.New(), ScheduleType: models.AgentJobScheduleTypeAt, Status: models.AgentJobStatusActive}
			m := &Manager{ds: ds, logger: zap.NewNop(), sched: sched, fingerprints: map[uuid.UUID]string{job.ID: "scheduled"}, runRecordRetryDelays: []time.Duration{}}
			if tc.notLeader {
				m.sched = nil
			}

			_, blocked := m.handleSchedulerCongestion(context.Background(), uuid.New(), job.ID, uuid.New(), job, time.Now(), tc.opts)

			if !blocked {
				t.Fatal("expected the run to be blocked")
			}
			if retried := sched.scheduleCalls == 1; retried != tc.wantRetry {
				t.Fatalf("scheduled %d retries, want one = %v", sched.scheduleCalls, tc.wantRetry)
			}
			failed := len(ds.runs) == 1 && *ds.runs[0].Status == models.AgentJobStatusFailed && ds.runs[0].Error == skippedInfraReason
			if failed != tc.wantFailed || len(ds.runs) > 1 {
				t.Fatalf("recorded %+v, want failed = %v", ds.runs, tc.wantFailed)
			}
			if posted := len(ds.messages) == 1; posted != tc.wantMessage {
				t.Fatalf("posted %+v, want a skip message = %v", ds.messages, tc.wantMessage)
			}
			if _, scheduled := m.fingerprints[job.ID]; scheduled == tc.wantRescheduled {
				t.Fatalf("fingerprint kept = %v, want rescheduled = %v", scheduled, tc.wantRescheduled)
			}
		})
	}
}

func TestClassifyRecurrenceBucket_CronIntervals(t *testing.T) {
	tests := []struct {
		name string
		cron string
		want recurrenceBucket
	}{
		{name: "short every five minutes", cron: "0 0/5 * * * ?", want: recurrenceBucketShort},
		{name: "medium every fifteen minutes", cron: "0 0/15 * * * ?", want: recurrenceBucketMedium},
		{name: "long every thirty minutes", cron: "0 0/30 * * * ?", want: recurrenceBucketLong},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			job := &models.AgentJob{
				ScheduleType: models.AgentJobScheduleTypeCron,
				Schedule:     &tc.cron,
				Timezone:     "UTC",
			}
			got, err := classifyRecurrenceBucket(job, time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatalf("classifyRecurrenceBucket() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("classifyRecurrenceBucket() = %v, want %v", got, tc.want)
			}
		})
	}
}
