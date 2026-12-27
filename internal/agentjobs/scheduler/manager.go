package scheduler

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reugn/go-quartz/quartz"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/schedule"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	// schedulerMisfireBufferSize keeps a small burst buffer for delayed jobs.
	schedulerMisfireBufferSize = 64
	// schedulerWorkerLimit bounds quartz workers. They only dispatch: each run then executes on its
	// own goroutine (agentJobQuartzJob.Execute), since a run may queue behind a busy chat turn.
	schedulerWorkerLimit = 2
	// schedulerOutdatedThreshold treats jobs older than this as misfires.
	schedulerOutdatedThreshold = 30 * time.Minute
	// schedulerReconcileInterval controls how often DB state is reconciled to in-memory schedules.
	schedulerReconcileInterval = 30 * time.Second
	// schedulerLockHealthInterval controls how often lock connectivity is checked while leader.
	schedulerLockHealthInterval = 5 * time.Second
	// schedulerExecutionWindow is the sliding window used for per-user execution limiting.
	schedulerExecutionWindow = 30 * time.Minute
	// schedulerMaxExecutionsPerWindow is the max agent-job runs allowed per user per window
	// (datastore.ReserveAgentJobRun). It says nothing about how many run at once (run_limit.go).
	schedulerMaxExecutionsPerWindow = 10
	// schedulerShortRecurrenceThreshold skips immediately when over limit.
	schedulerShortRecurrenceThreshold = 10 * time.Minute
	// schedulerMediumRecurrenceThreshold allows one deferred retry when over limit.
	schedulerMediumRecurrenceThreshold = 20 * time.Minute
	// schedulerRetryDelay controls defer wait time before retry execution.
	schedulerRetryDelay = 5 * time.Minute
	// schedulerMediumRecurrenceRetryLimit allows one deferred retry (retry #1) for <=20m recurrences.
	schedulerMediumRecurrenceRetryLimit = 1
	// schedulerLongRecurrenceRetryLimit allows two deferred retries (retry #1 and #2) for >20m recurrences.
	schedulerLongRecurrenceRetryLimit = 2
	// schedulerRecurrenceSampleRuns bounds the cron sample size when deriving recurrence interval buckets.
	schedulerRecurrenceSampleRuns = 64
	// schedulerSkipInfraMessage is sent when congestion guard infrastructure fails while over-limit.
	schedulerSkipInfraMessage = "I skipped this scheduled run because the scheduler has encountered an error. Please try again in a few minutes."
	// skippedInfraReason is the last error of a one-off job skipped with schedulerSkipInfraMessage.
	skippedInfraReason = "Skipped because the scheduler encountered an error."
	// schedulerSystemGenerationPersonality tags hardcoded scheduler messages as system personality.
	schedulerSystemGenerationPersonality = "system"
	// schedulerSystemGenerationModel tags hardcoded scheduler messages as non-LLM generated.
	schedulerSystemGenerationModel = "none"
)

var (
	// schedulerSkipMessage is sent when a run is skipped due to congestion/rate limiting.
	schedulerSkipMessage = fmt.Sprintf("I skipped this scheduled run because you reached the limit of %d job runs in %d minutes. Runs you start yourself and background webhook messages count too. Please revise your schedules to run less frequently.",
		schedulerMaxExecutionsPerWindow, int(schedulerExecutionWindow/time.Minute))
	// skippedLimitReason is the last error of a one-off job skipped with schedulerSkipMessage.
	skippedLimitReason = fmt.Sprintf("Skipped because you reached the limit of %d job runs in %d minutes.",
		schedulerMaxExecutionsPerWindow, int(schedulerExecutionWindow/time.Minute))
	// schedulerManualSkipMessage is sent when a manual run loses the last slot in the window to
	// another run after RunAgentJobNow accepted it.
	schedulerManualSkipMessage = fmt.Sprintf("I skipped this run because you reached the limit of %d job runs in %d minutes. Please try again later.",
		schedulerMaxExecutionsPerWindow, int(schedulerExecutionWindow/time.Minute))
)

// lockStore contains only distributed leadership coordination operations.
type lockStore interface {
	TryAcquireSchedulerLeaderLock(ctx context.Context, lockKey int64) (datastore.SchedulerLeaderLock, bool, error)
}

// reconciliationStore contains methods used to project DB AgentJobs state into
// the in-memory quartz schedule.
type reconciliationStore interface {
	ListAgentJobsForScheduler(ctx context.Context) ([]*models.AgentJob, error)
	SetAgentJobNextRunAt(ctx context.Context, userID, id uuid.UUID, nextRunAt *time.Time) (*models.AgentJob, error)
}

// executionStore contains methods used while executing individual AgentJobs.
type executionStore interface {
	GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error)
	ReserveAgentJobRun(ctx context.Context, run models.AgentJobRunStart, limit int, window time.Duration) (uuid.UUID, models.AgentJobRunWindow, error)
	DiscardAgentJobRun(ctx context.Context, userID, id uuid.UUID) error
	AgentJobRunsSince(ctx context.Context, userID uuid.UUID, since time.Time) (models.AgentJobRunWindow, error)
	CountActiveAgentJobs(ctx context.Context, userID uuid.UUID, now time.Time) (int, error)
	RecordAgentJobRun(ctx context.Context, userID uuid.UUID, run models.AgentJobRunRecord) (*models.AgentJob, error)
	RecordAgentJobSkip(ctx context.Context, userID uuid.UUID, job models.AgentJob, nextRunAt *time.Time, reason string) error
	SetAgentJobChat(ctx context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error)
	ClaimAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID, now, until time.Time) (bool, error)
	ReleaseAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID) error
	CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error)
	GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error)
	CheckAccountAccess(ctx context.Context, userID uuid.UUID) error
	CreateChatMessage(ctx context.Context, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error)
}

// schedulerStore is the narrow surface required by the scheduler package.
// Datastore satisfies this contract without exposing unrelated APIs here.
type schedulerStore interface {
	lockStore
	reconciliationStore
	executionStore
}

// jobAgent runs a job's prompt (*agent.Agent).
type jobAgent interface {
	HandleAgentJobPrompt(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID, personalityOverrideID *uuid.UUID, ritualIDs []uuid.UUID, trackingJob *models.Job) (*models.ChatMessage, error)
}

type Config struct {
	Distributed       bool
	LockKey           int64
	LockRetryInterval time.Duration
	LockRetryJitter   time.Duration
	InstanceID        string
}

// runRecordRetryDelays is how long to wait before each new try at storing how a run ended.
var runRecordRetryDelays = []time.Duration{time.Second, 5 * time.Second, 15 * time.Second}

var ErrSchedulerNotActive = errors.New("scheduler is not active")

type leaderLifecycle struct {
	isLeader        bool
	leaderLock      datastore.SchedulerLeaderLock
	reconcileCancel context.CancelFunc
	reconcileDone   chan struct{}
}

type Manager struct {
	ds     schedulerStore
	agent  jobAgent
	logger *zap.Logger

	cfg Config

	mu           sync.RWMutex
	fingerprints map[uuid.UUID]string
	inFlight     map[uuid.UUID]bool

	sched quartz.Scheduler

	// lifecycleMu protects all leader lifecycle fields in lifecycle.
	//
	// Locking invariants:
	//   - lifecycle fields are read/written only while lifecycleMu is held.
	//   - startLeader/stopLeader require lifecycleMu to be held by caller.
	//   - mu protects scheduler runtime state (sched/fingerprints/inFlight).
	//   - lock ordering rule: lifecycleMu -> mu (never reverse).
	lifecycleMu sync.Mutex
	lifecycle   leaderLifecycle
	rng         *rand.Rand

	schedulerFactory   func() (quartz.Scheduler, error)
	lockHealthInterval time.Duration
	// misfires gets the missed jobs of every scheduler this manager makes (one each time it becomes
	// leader), read by one goroutine. Quartz never closes it, so a channel and a reader per
	// scheduler would be left behind on every change of leader.
	misfires     chan quartz.ScheduledJob
	readMisfires sync.Once
	// now is the clock reconcile reads (time.Now; tests fix it).
	now func() time.Time

	// running is true while this instance's manager is up: after a successful Start, or for the
	// whole of Run (leader or follower). Manual runs need only this (RunAgentJobNow), not the
	// quartz scheduler, which only the leader has.
	running atomic.Bool

	// runClaimLease and runClaimRenewInterval override the run claim timings (run_claim.go) in
	// tests; zero means the defaults.
	runClaimLease         time.Duration
	runClaimRenewInterval time.Duration
	// runRecordRetryDelays overrides the package default in tests; nil means the default.
	runRecordRetryDelays []time.Duration
}

func NewManager(ds schedulerStore, a *agent.Agent, logger *zap.Logger, cfg Config) (*Manager, error) {
	if cfg.LockRetryInterval <= 0 {
		cfg.LockRetryInterval = 2 * time.Second
	}
	if cfg.LockRetryJitter < 0 {
		cfg.LockRetryJitter = 0
	}
	if cfg.InstanceID == "" {
		cfg.InstanceID = "unknown"
	}

	m := &Manager{
		ds:                 ds,
		agent:              a,
		logger:             logger,
		cfg:                cfg,
		fingerprints:       map[uuid.UUID]string{},
		inFlight:           map[uuid.UUID]bool{},
		rng:                rand.New(rand.NewSource(time.Now().UnixNano())),
		lockHealthInterval: schedulerLockHealthInterval,
		misfires:           make(chan quartz.ScheduledJob, schedulerMisfireBufferSize),
		now:                time.Now,
	}
	m.schedulerFactory = m.newQuartzScheduler
	return m, nil
}

func (m *Manager) newQuartzScheduler() (quartz.Scheduler, error) {
	s, err := quartz.NewStdScheduler(
		quartz.WithWorkerLimit(schedulerWorkerLimit),
		quartz.WithOutdatedThreshold(schedulerOutdatedThreshold),
		quartz.WithMisfiredChan(m.misfires),
		quartz.WithJobMetadata(),
	)
	if err != nil {
		return nil, fmt.Errorf("create scheduler: %w", err)
	}
	m.readMisfires.Do(func() { go m.logMisfires(m.misfires) })
	return s, nil
}

func (m *Manager) Start(ctx context.Context) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	if m.cfg.Distributed {
		m.logger.Warn("Start called in distributed mode; use Run instead")
		return
	}
	if m.lifecycle.isLeader {
		return
	}
	if err := m.startLeader(ctx, nil); err != nil {
		// running stays false: a manager whose start failed refuses manual runs.
		m.logger.Error("agent job scheduler start failed", zap.Error(err))
		return
	}
	m.running.Store(true)
}

func (m *Manager) Stop(ctx context.Context) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	// Cleared under lifecycleMu, like Start and Run set it, so a concurrent Start cannot leave it
	// true after this Stop.
	m.running.Store(false)
	m.stopLeader(ctx, "stop-called")
}

// Run executes distributed leader-election mode. In non-distributed mode it behaves
// like Start and blocks until context cancellation.
func (m *Manager) Run(ctx context.Context) {
	if !m.cfg.Distributed {
		m.Start(ctx)
		<-ctx.Done()
		return
	}

	// A follower serves manual runs too, so the manager counts as running from here until Stop.
	m.lifecycleMu.Lock()
	m.running.Store(true)
	m.lifecycleMu.Unlock()
	m.logger.Info("agent job scheduler distributed mode started",
		zap.String("instance_id", m.cfg.InstanceID),
		zap.Int64("lock_key", m.cfg.LockKey),
	)

	for {
		select {
		case <-ctx.Done():
			m.Stop(context.Background())
			m.logger.Info("agent job scheduler distributed mode stopped",
				zap.String("instance_id", m.cfg.InstanceID),
			)
			return
		default:
		}

		lock, acquired, err := m.ds.TryAcquireSchedulerLeaderLock(ctx, m.cfg.LockKey)
		if err != nil {
			m.logger.Warn("agent job scheduler lock acquisition failed",
				zap.String("instance_id", m.cfg.InstanceID),
				zap.Int64("lock_key", m.cfg.LockKey),
				zap.Error(err),
			)
			m.sleepLockRetry(ctx)
			continue
		}

		if !acquired {
			m.logger.Debug("agent job scheduler follower waiting",
				zap.String("instance_id", m.cfg.InstanceID),
				zap.Int64("lock_key", m.cfg.LockKey),
			)
			m.sleepLockRetry(ctx)
			continue
		}

		leaderCtx, leaderCancel := context.WithCancel(ctx)

		m.lifecycleMu.Lock()
		if err := m.startLeader(leaderCtx, lock); err != nil {
			m.lifecycleMu.Unlock()
			m.logger.Error("agent job scheduler failed to start as leader",
				zap.String("instance_id", m.cfg.InstanceID),
				zap.Error(err),
			)
			leaderCancel()
			if releaseErr := lock.Release(context.Background()); releaseErr != nil {
				m.logger.Warn("failed to release scheduler leader lock after start failure",
					zap.String("instance_id", m.cfg.InstanceID),
					zap.Int64("lock_key", lock.Key()),
					zap.Error(releaseErr),
				)
			}
			m.sleepLockRetry(ctx)
			continue
		}
		m.lifecycleMu.Unlock()

		m.monitorLeaderLock(leaderCtx, leaderCancel)
		leaderCancel()

		m.lifecycleMu.Lock()
		m.stopLeader(context.Background(), "leadership-lost")
		m.lifecycleMu.Unlock()
		m.sleepLockRetry(ctx)
	}
}

func (m *Manager) monitorLeaderLock(ctx context.Context, cancelLeader context.CancelFunc) {
	interval := schedulerLockHealthInterval
	if m.lockHealthInterval > 0 {
		interval = m.lockHealthInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.lifecycleMu.Lock()
			lock := m.lifecycle.leaderLock
			m.lifecycleMu.Unlock()
			if lock == nil {
				return
			}

			healthy, err := lock.IsHealthy(ctx)
			if err != nil || !healthy {
				if cancelLeader != nil {
					// Stop leader session immediately to shrink the lock-loss race window.
					cancelLeader()
				}
				m.logger.Warn("agent job scheduler leader lock unhealthy",
					zap.String("instance_id", m.cfg.InstanceID),
					zap.Int64("lock_key", lock.Key()),
					zap.Error(err),
				)
				return
			}
		}
	}
}

func (m *Manager) sleepLockRetry(ctx context.Context) {
	delay := m.cfg.LockRetryInterval
	if m.cfg.LockRetryJitter > 0 {
		jitter := time.Duration(m.rng.Int63n(int64(m.cfg.LockRetryJitter) + 1))
		delay += jitter
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (m *Manager) startLeader(ctx context.Context, lock datastore.SchedulerLeaderLock) error {
	if m.lifecycle.isLeader {
		return nil
	}

	s, err := m.schedulerFactory()
	if err != nil {
		return err
	}

	reconcileCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})

	m.mu.Lock()
	m.sched = s
	m.fingerprints = map[uuid.UUID]string{}
	m.inFlight = map[uuid.UUID]bool{}
	m.mu.Unlock()

	m.lifecycle.reconcileCancel = cancel
	m.lifecycle.reconcileDone = done
	m.lifecycle.leaderLock = lock
	m.lifecycle.isLeader = true

	m.sched.Start(ctx)
	go func() {
		defer close(done)
		m.reconcileLoop(reconcileCtx, schedulerReconcileInterval)
	}()

	fields := []zap.Field{
		zap.String("instance_id", m.cfg.InstanceID),
	}
	if lock != nil {
		fields = append(fields, zap.Int64("lock_key", lock.Key()))
	}
	m.logger.Info("agent job scheduler leader acquired", fields...)
	return nil
}

func (m *Manager) stopLeader(ctx context.Context, reason string) {
	if !m.lifecycle.isLeader {
		return
	}

	if m.lifecycle.reconcileCancel != nil {
		m.lifecycle.reconcileCancel()
	}
	if m.lifecycle.reconcileDone != nil {
		select {
		case <-m.lifecycle.reconcileDone:
		case <-ctx.Done():
		}
	}

	m.mu.RLock()
	s := m.sched
	m.mu.RUnlock()
	if s != nil {
		s.Stop()
		s.Wait(ctx)
	}

	if m.lifecycle.leaderLock != nil {
		if err := m.lifecycle.leaderLock.Release(ctx); err != nil {
			m.logger.Warn("failed to release scheduler leader lock", zap.Error(err))
		}
	}

	m.mu.Lock()
	m.sched = nil
	m.fingerprints = map[uuid.UUID]string{}
	m.inFlight = map[uuid.UUID]bool{}
	m.mu.Unlock()

	m.lifecycle.reconcileCancel = nil
	m.lifecycle.reconcileDone = nil
	m.lifecycle.leaderLock = nil
	m.lifecycle.isLeader = false

	m.logger.Info("agent job scheduler leader stopped",
		zap.String("instance_id", m.cfg.InstanceID),
		zap.String("reason", reason),
	)
}

func (m *Manager) reconcileLoop(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()

	m.reconcileOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.reconcileOnce(ctx)
		}
	}
}

func (m *Manager) reconcileOnce(ctx context.Context) {
	jobs, err := m.ds.ListAgentJobsForScheduler(ctx)
	if err != nil {
		m.logger.Error("agent job scheduler reconcile: failed to list jobs", zap.Error(err))
		return
	}

	active := make(map[uuid.UUID]models.AgentJob, len(jobs))
	for _, j := range jobs {
		if j == nil {
			continue
		}
		if j.Status != models.AgentJobStatusActive {
			continue
		}
		active[j.ID] = *j
	}

	// Unschedule any jobs that are no longer active.
	inactiveIDs := make([]uuid.UUID, 0)
	m.mu.RLock()
	for id := range m.fingerprints {
		if _, ok := active[id]; ok {
			continue
		}
		inactiveIDs = append(inactiveIDs, id)
	}
	s := m.sched
	m.mu.RUnlock()

	for _, id := range inactiveIDs {
		if s != nil {
			_ = s.DeleteJob(quartz.NewJobKey(id.String()))
		}
	}

	m.mu.Lock()
	for _, id := range inactiveIDs {
		delete(m.fingerprints, id)
	}
	m.mu.Unlock()

	// Ensure active jobs are scheduled with the latest schedule fields.
	for _, j := range active {
		fp := fingerprint(j)
		m.mu.Lock()
		prev, ok := m.fingerprints[j.ID]
		m.mu.Unlock()

		if ok && prev == fp {
			continue
		}

		next, err := m.scheduleOrReschedule(ctx, j)
		if err != nil {
			if errors.Is(err, ErrSchedulerNotActive) {
				// Leadership can be lost during reconciliation; treat as transient and
				// let the next active leader reconcile again.
				m.logger.Debug("agent job scheduler reconcile aborted: scheduler not active")
				return
			}
			m.logger.Error("agent job scheduler reconcile: failed to schedule job",
				zap.String("agent_job_id", j.ID.String()),
				zap.Error(err),
			)
			continue
		}

		m.mu.Lock()
		m.fingerprints[j.ID] = fp
		m.mu.Unlock()

		// A job that follows the user moves when their timezone does, and nothing else updates its
		// stored next run until it runs. Also on the first schedule after startup or a leader
		// handover, in case the timezone changed in between; it writes only a changed value.
		if j.FollowUserTimezone && j.ScheduleType == models.AgentJobScheduleTypeCron {
			m.storeNextRunAt(ctx, j, next)
		}
		// Moving east can skip a run that had passed in the new timezone but not come up in the old
		// one; run it once now. Checked on every (re)schedule, startup included: the run records the
		// new timezone, so it does not repeat.
		if j.FollowUserTimezone && schedule.LostSlotOnMove(j, m.now()) {
			m.runCatchUp(ctx, j)
		}
	}
}

// runCatchUp runs a job once now, in place of a slot its timezone change skipped. Like a regular
// firing it runs detached from reconcile (its context is not cancelled with reconcile's), so a slow
// run does not hold up scheduling; the run's own limits apply as for any scheduled run.
func (m *Manager) runCatchUp(ctx context.Context, j models.AgentJob) {
	m.logger.Info("agent job catch-up run after timezone change",
		zap.String("agent_job_id", j.ID.String()),
		zap.String("timezone", j.ScheduleTimezone()),
	)
	go m.executeAgentJobDetached(context.WithoutCancel(ctx), j.UserID, j.ID, executionOptions{catchUp: true})
}

// storeNextRunAt writes the rescheduled job's next fire time when it differs from the stored one.
func (m *Manager) storeNextRunAt(ctx context.Context, j models.AgentJob, next *time.Time) {
	if next == nil || (j.NextRunAt != nil && j.NextRunAt.Equal(*next)) {
		return
	}
	if _, err := m.ds.SetAgentJobNextRunAt(ctx, j.UserID, j.ID, next); err != nil {
		m.logger.Warn("agent job scheduler reconcile: failed to store next run",
			zap.String("agent_job_id", j.ID.String()),
			zap.Error(err),
		)
	}
}

// scheduleOrReschedule (re)schedules the job and returns its next fire time (nil when unknown).
func (m *Manager) scheduleOrReschedule(ctx context.Context, j models.AgentJob) (*time.Time, error) {
	jobKey := quartz.NewJobKey(j.ID.String())
	m.mu.RLock()
	s := m.sched
	m.mu.RUnlock()
	if s == nil {
		return nil, ErrSchedulerNotActive
	}
	_ = s.DeleteJob(jobKey)

	now := m.now()
	trigger, err := buildTrigger(j, now)
	if err != nil {
		return nil, err
	}

	qJob := &agentJobQuartzJob{
		manager:    m,
		agentJobID: j.ID,
		userID:     j.UserID,
	}
	if err := s.ScheduleJob(quartz.NewJobDetail(qJob, jobKey), trigger); err != nil {
		return nil, err
	}

	var next *time.Time
	if ns, err := trigger.NextFireTime(now.UnixNano()); err == nil {
		t := time.Unix(0, ns).UTC()
		next = &t
	}
	return next, nil
}

func (m *Manager) logMisfires(ch chan quartz.ScheduledJob) {
	for sj := range ch {
		if sj == nil || sj.JobDetail() == nil || sj.JobDetail().JobKey() == nil {
			continue
		}
		recordRun(context.Background(), runOutcomeMisfire)
		m.logger.Warn("agent job misfire",
			zap.String("job_key", sj.JobDetail().JobKey().String()),
			zap.Int64("next_run_time", sj.NextRunTime()),
		)
	}
}

// fingerprint changes whenever the job must be rescheduled. A repeat job's trigger is built from
// its stored next run, which each recorded run moves; it does not depend on a timezone.
func fingerprint(j models.AgentJob) string {
	if j.ScheduleType == models.AgentJobScheduleTypeRepeat {
		interval, next := 0, ""
		if j.RepeatIntervalMinutes != nil {
			interval = *j.RepeatIntervalMinutes
		}
		if j.NextRunAt != nil {
			next = j.NextRunAt.UTC().Format(time.RFC3339Nano)
		}
		return fmt.Sprintf("%s|%d|%s", j.ScheduleType, interval, next)
	}
	sched := ""
	if j.Schedule != nil {
		sched = *j.Schedule
	}
	runAt := ""
	if j.RunAt != nil {
		runAt = j.RunAt.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("%s|%s|%s|%s", j.ScheduleType, sched, runAt, j.ScheduleTimezone())
}
