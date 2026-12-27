package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// These tests run whole job runs over the real datastore (the run log, the run claim), with a
// scripted agent in place of the model.

// scriptedAgent answers every run with run's error and counts the runs that reached it.
type scriptedAgent struct {
	mu     sync.Mutex
	runs   int
	skills [][]uuid.UUID     // the skills each run was given
	run    func(n int) error // n is 1 for the first run
}

func (a *scriptedAgent) HandleAgentJobPrompt(_ context.Context, _ uuid.UUID, _ string, _, _ *uuid.UUID, skills []uuid.UUID, _ *models.Job) (*models.ChatMessage, error) {
	a.mu.Lock()
	a.runs++
	a.skills = append(a.skills, skills)
	n := a.runs
	a.mu.Unlock()
	if a.run == nil {
		return &models.ChatMessage{}, nil
	}
	return &models.ChatMessage{}, a.run(n)
}

func (a *scriptedAgent) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.runs
}

type runLimitFixture struct {
	ds     *datastore.Datastore
	client *ent.Client
	userID uuid.UUID
	agent  *scriptedAgent
}

func newRunLimitFixture(t *testing.T) *runLimitFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	// pgvector columns have no SQLite spelling; store them as text.
	require.NoError(t, client.Schema.Create(ctx, schema.WithHooks(func(next schema.Creator) schema.Creator {
		return schema.CreateFunc(func(ctx context.Context, tables ...*schema.Table) error {
			for _, tbl := range tables {
				for _, c := range tbl.Columns {
					if c.SchemaType[dialect.Postgres] != "" && c.SchemaType[dialect.SQLite] == "" {
						c.SchemaType[dialect.SQLite] = "text"
					}
				}
			}
			return next.Create(ctx, tables...)
		})
	})))
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)
	u := client.User.Create().SetUsername("runner").SetEmail("runner@example.com").SetPasswordHash("x").SaveX(ctx)
	return &runLimitFixture{ds: ds, client: client, userID: u.ID, agent: &scriptedAgent{}}
}

// manager is one API instance over the shared datastore.
func (f *runLimitFixture) manager(logger *zap.Logger) (*Manager, *congestionSchedulerStub) {
	sched := &congestionSchedulerStub{}
	m := &Manager{ds: f.ds, agent: f.agent, logger: logger, sched: sched, inFlight: map[uuid.UUID]bool{}, fingerprints: map[uuid.UUID]string{}}
	m.running.Store(true)
	return m, sched
}

func (f *runLimitFixture) job(t *testing.T, cron string) *models.AgentJob {
	t.Helper()
	ctx := context.Background()
	chat := f.client.Chat.Create().SetName("thread").SetOwnerID(f.userID).SaveX(ctx)
	job, err := f.ds.CreateAgentJob(ctx, f.userID, models.AgentJob{
		Prompt: "SECRET PROMPT", ScheduleInput: cron, ScheduleType: models.AgentJobScheduleTypeCron,
		Schedule: &cron, Timezone: "UTC", Status: models.AgentJobStatusActive, ChatID: &chat.ID,
	})
	require.NoError(t, err)
	return job
}

// oneOff is a one-off job with a thread, due at runAt.
func (f *runLimitFixture) oneOff(t *testing.T, runAt time.Time) *models.AgentJob {
	t.Helper()
	ctx := context.Background()
	chat := f.client.Chat.Create().SetName("thread").SetOwnerID(f.userID).SaveX(ctx)
	job, err := f.ds.CreateAgentJob(ctx, f.userID, models.AgentJob{
		Prompt: "remind me", ScheduleInput: "then", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt, NextRunAt: &runAt,
		Timezone: "UTC", Status: models.AgentJobStatusActive, ChatID: &chat.ID,
	})
	require.NoError(t, err)
	return job
}

func (f *runLimitFixture) reload(t *testing.T, job *models.AgentJob) *models.AgentJob {
	t.Helper()
	got, err := f.ds.GetAgentJob(context.Background(), f.userID, job.ID)
	require.NoError(t, err)
	return got
}

// ran logs n earlier runs that started ago before now.
func (f *runLimitFixture) ran(t *testing.T, n int, source models.AgentJobRunSource, ago time.Duration) {
	t.Helper()
	for range n {
		_, err := f.ds.LogAgentJobRun(context.Background(), models.AgentJobRunStart{UserID: f.userID, Source: source, StartedAt: time.Now().Add(-ago)})
		require.NoError(t, err)
	}
}

func (f *runLimitFixture) window(t *testing.T) models.AgentJobRunWindow {
	t.Helper()
	w, err := f.ds.AgentJobRunsSince(context.Background(), f.userID, time.Now().Add(-schedulerExecutionWindow))
	require.NoError(t, err)
	return w
}

const (
	everyMinute = "0 * * * * ?"
	hourly      = "0 0 * * * ?"
)

// Exactly the runs that started are counted, however they ended, and the eleventh is held back.
func TestRunLimit_CountsEveryRunThatStartedOnce(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	f.agent.run = func(n int) error {
		return []error{nil, errors.New("provider down"), agent.ErrTurnStopped, context.Canceled}[n%4]
	}
	job := f.job(t, everyMinute)

	for i := range schedulerMaxExecutionsPerWindow {
		require.Equal(t, i, f.window(t).Count())
		m.executeAgentJob(context.Background(), f.userID, job.ID)
	}
	m.executeAgentJob(context.Background(), f.userID, job.ID)

	require.Equal(t, schedulerMaxExecutionsPerWindow, f.agent.count(), "the run over the limit never reaches the agent")
	require.Equal(t, map[models.AgentJobRunSource]int{models.AgentJobRunScheduled: schedulerMaxExecutionsPerWindow}, f.window(t).BySource)
}

// A run deferred at the limit is not a run; its retry counts once, when it gets to run.
func TestRunLimit_DeferredRetryCountsOnlyWhenItRuns(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	job := f.job(t, hourly)
	f.ran(t, schedulerMaxExecutionsPerWindow-1, models.AgentJobRunScheduled, 10*time.Minute)
	oldest, err := f.ds.LogAgentJobRun(context.Background(), models.AgentJobRunStart{UserID: f.userID, Source: models.AgentJobRunScheduled, StartedAt: time.Now().Add(-20 * time.Minute)})
	require.NoError(t, err)

	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{})
	require.Equal(t, 1, sched.scheduleCalls, "deferred")
	require.Zero(t, f.agent.count())
	require.Equal(t, schedulerMaxExecutionsPerWindow, f.window(t).Count(), "the deferred run is not logged")

	// The oldest run leaves the window before the retry.
	require.NoError(t, f.ds.DiscardAgentJobRun(context.Background(), f.userID, oldest))
	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{deferredRetryCount: 1, recurrenceHint: recurrenceBucketLong})
	require.Equal(t, 1, f.agent.count())
	require.Equal(t, schedulerMaxExecutionsPerWindow, f.window(t).Count(), "the retry counts once")
}

// A one-off job over the limit is tried again twice. If it still cannot run it ends as failed, rather
// than staying active to run at whatever time the scheduler next restarts.
func TestRunLimit_OneOffJobIsRetriedThenFails(t *testing.T) {
	f := newRunLimitFixture(t)
	m, sched := f.manager(zap.NewNop())
	ctx := context.Background()
	f.ran(t, schedulerMaxExecutionsPerWindow, models.AgentJobRunWebhook, time.Minute)
	job := f.oneOff(t, time.Now().Add(-time.Second))

	m.executeAgentJobWithOptions(ctx, f.userID, job.ID, executionOptions{})
	m.executeAgentJobWithOptions(ctx, f.userID, job.ID, executionOptions{deferredRetryCount: 1, recurrenceHint: recurrenceBucketLong})
	require.Equal(t, 2, sched.scheduleCalls)
	require.Equal(t, models.AgentJobStatusActive, f.reload(t, job).Status)

	m.executeAgentJobWithOptions(ctx, f.userID, job.ID, executionOptions{deferredRetryCount: 2, recurrenceHint: recurrenceBucketLong})
	got := f.reload(t, job)
	require.Equal(t, 2, sched.scheduleCalls)
	require.Equal(t, models.AgentJobStatusFailed, got.Status)
	require.Equal(t, skippedLimitReason, got.LastError)
	require.Nil(t, got.NextRunAt)
	require.Zero(t, f.agent.count())
}

// A retry waiting when a one-off job is moved to a later time must not run it early and use it up.
func TestRunLimit_RetryLeavesAMovedOneOffJobAlone(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	job := f.oneOff(t, time.Now().Add(24*time.Hour))

	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{deferredRetryCount: 1, recurrenceHint: recurrenceBucketLong})
	require.Zero(t, f.agent.count())
	require.Equal(t, models.AgentJobStatusActive, f.reload(t, job).Status)

	m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, executionOptions{manual: true})
	require.Equal(t, 1, f.agent.count(), "Run now does not wait for it")
}

// The same firing dispatched on two instances runs once and counts once.
func TestRunLimit_DuplicateDispatchCountsOnce(t *testing.T) {
	f := newRunLimitFixture(t)
	first, _ := f.manager(zap.NewNop())
	second, _ := f.manager(zap.NewNop())
	job := f.job(t, everyMinute)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.agent.run = func(int) error { close(started); <-release; return nil }

	go func() {
		defer close(done)
		first.executeAgentJob(context.Background(), f.userID, job.ID)
	}()
	<-started
	second.executeAgentJob(context.Background(), f.userID, job.ID)
	require.ErrorIs(t, second.RunAgentJobNow(context.Background(), f.userID, job.ID), ErrJobAlreadyRunning)

	active, err := f.ds.CountActiveAgentJobs(context.Background(), f.userID, time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, active)
	require.Equal(t, 1, f.window(t).Count(), "a run counts while it is still going")
	close(release)
	<-done

	active, err = f.ds.CountActiveAgentJobs(context.Background(), f.userID, time.Now())
	require.NoError(t, err)
	require.Zero(t, active, "no job is running any more")
	require.Equal(t, 1, f.window(t).Count(), "but the run keeps its slot in the window")
	require.Equal(t, 1, f.agent.count())
}

// Different jobs starting together on two instances cannot share the last slot.
func TestRunLimit_ConcurrentRunsCannotShareTheLastSlot(t *testing.T) {
	f := newRunLimitFixture(t)
	leader, _ := f.manager(zap.NewNop())
	follower, _ := f.manager(zap.NewNop())
	f.ran(t, schedulerMaxExecutionsPerWindow-1, models.AgentJobRunScheduled, 5*time.Minute)

	var wg sync.WaitGroup
	for i := range 6 {
		job := f.job(t, everyMinute)
		m, opts := leader, executionOptions{}
		if i%2 == 1 {
			m, opts = follower, executionOptions{manual: true, allowPaused: true}
		}
		wg.Go(func() { m.executeAgentJobWithOptions(context.Background(), f.userID, job.ID, opts) })
	}
	wg.Wait()

	require.Equal(t, 1, f.agent.count())
	require.Equal(t, schedulerMaxExecutionsPerWindow, f.window(t).Count())
}

// Ten running jobs do not use up the rate limit by running, and an idle user can be over it: the
// two numbers are independent.
func TestRunLimit_IsNotTheNumberOfRunningJobs(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	ctx := context.Background()
	now := time.Now().UTC()
	for range schedulerMaxExecutionsPerWindow + 2 {
		job := f.job(t, everyMinute)
		ok, err := f.ds.ClaimAgentJobRun(ctx, f.userID, job.ID, uuid.New(), now, now.Add(time.Minute))
		require.NoError(t, err)
		require.True(t, ok)
	}
	require.NoError(t, m.checkManualRunLimit(ctx, f.userID, uuid.New(), now))

	// Claims left by an instance that died stop counting as running when they lapse.
	active, err := f.ds.CountActiveAgentJobs(ctx, f.userID, now.Add(2*time.Minute))
	require.NoError(t, err)
	require.Zero(t, active)

	f.ran(t, schedulerMaxExecutionsPerWindow, models.AgentJobRunScheduled, time.Minute)
	require.ErrorIs(t, m.checkManualRunLimit(ctx, f.userID, uuid.New(), now), ErrRunLimitReached)
}

// A run that dies without finishing (a panic here, a killed process alike) keeps its slot for the
// window and no longer: nothing has to release it.
func TestRunLimit_CrashedRunAgesOut(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	f.agent.run = func(int) error { panic("boom") }
	job := f.job(t, everyMinute)

	m.executeAgentJobDetached(context.Background(), f.userID, job.ID, executionOptions{})

	require.Equal(t, 1, f.window(t).Count())
	later, err := f.ds.AgentJobRunsSince(context.Background(), f.userID, time.Now())
	require.NoError(t, err)
	require.Zero(t, later.Count(), "one window later it is gone")
}

// A run the plan or credits refused did nothing, so it gives its slot back, whatever its schedule.
func TestRunLimit_RefusedByPlanGivesTheSlotBack(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	f.agent.run = func(int) error { return fmt.Errorf("run: %w", agent.ErrQuotaExceeded) }
	job := f.job(t, everyMinute)
	runAt := time.Now().Add(-time.Second)
	once, err := f.ds.CreateAgentJob(context.Background(), f.userID, models.AgentJob{
		Prompt: "once", ScheduleInput: "now", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt,
		Timezone: "UTC", Status: models.AgentJobStatusActive, ChatID: job.ChatID,
	})
	require.NoError(t, err)

	m.executeAgentJob(context.Background(), f.userID, job.ID)
	m.executeAgentJob(context.Background(), f.userID, once.ID)

	require.Equal(t, 2, f.agent.count())
	require.Zero(t, f.window(t).Count())
}

// Issue #188: "the limit was reached with fewer than 10 jobs". Webhook background messages count
// too and are not on the jobs page, so three job runs can meet the limit. The log says so.
func TestRunLimit_LogsWhyFewerThanTenJobRunsMeetTheLimit(t *testing.T) {
	f := newRunLimitFixture(t)
	core, logs := observer.New(zapcore.InfoLevel)
	m, _ := f.manager(zap.New(core))
	f.ran(t, 7, models.AgentJobRunWebhook, 20*time.Minute)
	f.ran(t, 2, models.AgentJobRunScheduled, 10*time.Minute)
	f.ran(t, 1, models.AgentJobRunManual, 5*time.Minute)
	job := f.job(t, everyMinute)

	m.executeAgentJob(context.Background(), f.userID, job.ID)
	var limitErr *RunLimitError
	require.ErrorAs(t, m.RunAgentJobNow(context.Background(), f.userID, job.ID), &limitErr)

	require.Zero(t, f.agent.count())
	entries := logs.FilterMessage("agent job run limit").All()
	require.Len(t, entries, 2)
	skipped, refused := entries[0].ContextMap(), entries[1].ContextMap()
	require.Equal(t, runLimitSkipped, skipped["decision"])
	require.Equal(t, runLimitRefused, refused["decision"])
	for k, want := range map[string]any{
		"scope": "user", "user_id": f.userID.String(), "agent_job_id": job.ID.String(), "source": "scheduled",
		"limit": int64(10), "runs_in_window": int64(10),
		"runs_scheduled": int64(2), "runs_manual": int64(1), "runs_webhook": int64(7),
		"active_jobs": int64(1), // the run being decided holds its job's claim
	} {
		require.Equal(t, want, skipped[k], k)
	}
	require.Equal(t, int64(0), refused["active_jobs"])
	start, end := skipped["window_start"].(time.Time), skipped["window_end"].(time.Time)
	require.Equal(t, schedulerExecutionWindow, end.Sub(start))
	require.WithinDuration(t, time.Now().Add(10*time.Minute), skipped["next_slot_at"].(time.Time), 5*time.Second)
	require.WithinDuration(t, time.Now().Add(10*time.Minute), *limitErr.RetryAt, 5*time.Second)
	for _, e := range logs.All() {
		require.NotContains(t, fmt.Sprint(e.Message, e.ContextMap()), "SECRET PROMPT")
	}
}

// flakyRecordStore fails the first fails writes of how a run ended.
type flakyRecordStore struct {
	*datastore.Datastore
	fails int
	tries int
}

func (s *flakyRecordStore) RecordAgentJobRun(ctx context.Context, userID uuid.UUID, run models.AgentJobRunRecord) (*models.AgentJob, error) {
	s.tries++
	if s.tries <= s.fails {
		return nil, errors.New("connection reset")
	}
	return s.Datastore.RecordAgentJobRun(ctx, userID, run)
}

// A database that is briefly away when a one-off job finishes must not leave the job active, to run a
// second time later.
func TestFinishedOneOffJobIsRecordedAfterABriefDatabaseError(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	store := &flakyRecordStore{Datastore: f.ds, fails: 2}
	m.ds, m.runRecordRetryDelays = store, []time.Duration{0, 0, 0}
	job := f.oneOff(t, time.Now().Add(-time.Second))

	m.executeAgentJob(context.Background(), f.userID, job.ID)

	got := f.reload(t, job)
	require.Equal(t, 3, store.tries)
	require.Equal(t, models.AgentJobStatusComplete, got.Status)
	require.Equal(t, 1, got.RunCount)
	require.Equal(t, 1, f.agent.count())
}

// A job deleted during its run has nothing to record, however often it is tried.
func TestRunOfADeletedJobIsRecordedOnce(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	store := &flakyRecordStore{Datastore: f.ds}
	m.ds, m.runRecordRetryDelays = store, []time.Duration{0, 0, 0}
	job := f.oneOff(t, time.Now().Add(-time.Second))
	f.agent.run = func(int) error { return f.ds.DeleteAgentJob(context.Background(), f.userID, job.ID) }

	m.executeAgentJob(context.Background(), f.userID, job.ID)
	require.Equal(t, 1, store.tries)
}
