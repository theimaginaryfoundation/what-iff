package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Per-chat turn serialization (issue #254).
//
// Every turn in a chat (a chat_message job, or an agent_job_run job from a webhook or the
// scheduler) waits, before it builds its context, until no OLDER turn job in the same chat is
// still pending or processing. Jobs are ordered by (created_at, id) as stored, so every API
// instance agrees on the order without coordinating: this is job-ordered single-flight. Nothing
// is held while a turn runs (no advisory lock, no pinned connection — a turn can take minutes and
// the pool is shared); waiting is a short indexed read polled with backoff, and a turn in this
// process reaching its reply wakes that chat's local waiters at once.
//
// The gate opens at inference_complete, not at the end of the turn: that is when the reply and the
// chat's response chain are saved (persistInferencePhase writes the chat first, then wakes the
// waiters) and when the web client unlocks its composer. The earlier turn's expression pick,
// checkpoint and memory work then overlaps the next turn. That is safe because a turn builds its
// context from the saved checkpoint summary plus every message since the checkpoint window start,
// and a checkpoint moves that window only to just after the reply it summarized
// (checkpointWindowStart), so a turn that runs while a checkpoint is in flight sees the old
// summary and all the intermediate turns. Only one checkpoint runs per chat at a time
// (claimCheckpoint), and the claim fails for a turn that loaded the chat before the last one
// finished, so a later turn's end-of-turn check does not summarize the same messages again.
//
// Every live turn heartbeats its job row (chatTurnHeartbeatInterval), queued or running, so a job
// whose worker died stops blocking after chatTurnStaleAfter. On shutdown the process finishes its
// in-flight turn jobs (FailInFlightTurns); the reaper and Stop clean up the rest. A turn
// that waits longer than chatTurnWaitTimeout fails with ErrChatTurnWaitTimeout rather than run
// concurrently.

// ErrChatTurnWaitTimeout is returned when a turn gave up waiting for earlier turns in its chat.
var ErrChatTurnWaitTimeout = errors.New("timed out waiting for an earlier turn in this chat to finish")

// errQueuedTurnCancelled is returned when a turn's job was cancelled (e.g. Stop on another
// instance) while it was queued. It wraps context.Canceled so callers record a cancellation.
var errQueuedTurnCancelled = fmt.Errorf("turn cancelled while queued: %w", context.Canceled)

var (
	// chatTurnHeartbeatInterval is how often a live turn refreshes its job's updated_at.
	chatTurnHeartbeatInterval = 30 * time.Second
	// chatTurnStaleAfter is how long a pending/processing job may go without a write before the
	// gate treats its worker as dead (datastore.TurnJobStaleAfter, which the active-job lookup
	// shares, so the two agree on which turn is running).
	chatTurnStaleAfter = datastore.TurnJobStaleAfter
	// chatTurnWaitTimeout bounds how long a turn queues behind live earlier turns (a dead one stops
	// blocking after chatTurnStaleAfter). Queued turns heartbeat too, so this need not stay below
	// the stale bound; it only has to cover a few long inferences ahead in the queue.
	chatTurnWaitTimeout = 10 * time.Minute
	// Poll backoff while queued: starts fast for the common short wait, caps to keep the read
	// rate low across a long one.
	chatTurnPollInitial = 250 * time.Millisecond
	chatTurnPollMax     = 2 * time.Second

	// Post-inference budgets. A provider call is bounded only per HTTP attempt (plus retries), so
	// a hung vendor could otherwise keep a turn's post-processing, and the turn job and checkpoint
	// claim with it, alive for tens of minutes. Each bounds one step; a step that runs out loses
	// only itself (a lost checkpoint is redone by the next one).
	expressionPickTimeout = 2 * time.Minute
	chatNameTimeout       = time.Minute
	checkpointTimeout     = 5 * time.Minute
	// checkpointClaimStaleAfter is how long a chat's checkpoint claim blocks later checkpoints before
	// it is taken over: twice the budget a live checkpoint has, so only one whose worker died.
	checkpointClaimStaleAfter = 2 * checkpointTimeout
)

// turnStageTurnQueueWait times a turn that actually queued behind an earlier one, so its count is
// the queued-turn rate (like turnStageRehydrationWait).
const turnStageTurnQueueWait = "turn_queue_wait"

// chatTurnStore is the slice of the datastore the turn gate uses.
type chatTurnStore interface {
	ListPendingTurnJobsForChat(ctx context.Context, userID, chatID, excludeJobID uuid.UUID) ([]*models.Job, error)
	CreateJob(ctx context.Context, userID uuid.UUID, job models.Job) (*models.Job, error)
	UpdateJobStatus(ctx context.Context, userID, id uuid.UUID, status models.JobStatus, errorMsg string) (*models.Job, error)
	FinalizeAdvancedDraft(ctx context.Context, userID, jobID, chatID uuid.UUID, cancelled bool, failureMessage, failureCode string) (bool, error)
	JobStatus(ctx context.Context, userID, jobID uuid.UUID) (models.JobStatus, error)
	FinishTurnJobIfActive(ctx context.Context, userID, jobID uuid.UUID, replied bool, failMsg string) (models.JobStatus, error)
	TouchJob(ctx context.Context, userID, id uuid.UUID) error
	UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error
}

// blocksLaterTurns reports whether a turn job in this status holds up later turns in its chat.
func blocksLaterTurns(s models.JobStatus) bool {
	return s == models.JobStatusPending || s == models.JobStatusProcessing
}

// chatTurnTracker is this process's view of its live turns: per-chat wake channels for queued
// waiters, and the in-flight turn jobs (for shutdown). The zero value is ready to use.
type chatTurnTracker struct {
	mu       sync.Mutex
	wake     map[uuid.UUID]chan struct{} // chat id -> closed when a turn there moves on
	inFlight map[uuid.UUID]*inFlightTurn // job id -> turn
}

type inFlightTurn struct {
	userID, chatID uuid.UUID
	// replied is set once the job is past inference_complete (its reply is saved).
	replied bool
}

// waitCh returns a channel closed by the next wakeChat(chatID). Take it BEFORE checking the
// condition, so a wake between the check and the wait is not missed.
func (t *chatTurnTracker) waitCh(chatID uuid.UUID) <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.wake == nil {
		t.wake = make(map[uuid.UUID]chan struct{})
	}
	ch, ok := t.wake[chatID]
	if !ok {
		ch = make(chan struct{})
		t.wake[chatID] = ch
	}
	return ch
}

// wakeChat wakes the waiters queued in chatID (only that chat's).
// The close and the delete happen under one lock, so a channel is closed at most once however many
// callers race to wake the chat; a later call finds no entry, or the fresh channel of a later waitCh.
func (t *chatTurnTracker) wakeChat(chatID uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ch, ok := t.wake[chatID]; ok {
		close(ch)
		delete(t.wake, chatID)
	}
}

func (t *chatTurnTracker) add(jobID, userID, chatID uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inFlight == nil {
		t.inFlight = make(map[uuid.UUID]*inFlightTurn)
	}
	t.inFlight[jobID] = &inFlightTurn{userID: userID, chatID: chatID}
}

func (t *chatTurnTracker) remove(jobID uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.inFlight, jobID)
}

// markReplied records that jobID is past inference_complete and returns its chat, if tracked.
func (t *chatTurnTracker) markReplied(jobID uuid.UUID) (uuid.UUID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	turn, ok := t.inFlight[jobID]
	if !ok {
		return uuid.Nil, false
	}
	turn.replied = true
	return turn.chatID, true
}

func (t *chatTurnTracker) snapshot() map[uuid.UUID]inFlightTurn {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[uuid.UUID]inFlightTurn, len(t.inFlight))
	for id, turn := range t.inFlight {
		out[id] = *turn
	}
	return out
}

// chatTurnGate waits for a turn's predecessors. Its fields are the tunables, so tests can shrink
// them without touching package state.
type chatTurnGate struct {
	store             chatTurnStore
	logger            *zap.Logger
	tracker           *chatTurnTracker
	timeout           time.Duration
	staleAfter        time.Duration
	pollInitial       time.Duration
	pollMax           time.Duration
	heartbeatInterval time.Duration
}

// chatTurnGate returns the gate for this agent, or nil when there is no datastore to order turns
// by (unit tests built on a bare Agent).
func (a *Agent) chatTurnGate() *chatTurnGate {
	var store chatTurnStore
	switch {
	case a.testHooks.ChatTurnStore != nil:
		store = a.testHooks.ChatTurnStore
	case a.ds != nil:
		store = a.ds
	default:
		return nil
	}
	return &chatTurnGate{
		store:             store,
		logger:            a.logger,
		tracker:           &a.turns,
		timeout:           chatTurnWaitTimeout,
		staleAfter:        chatTurnStaleAfter,
		pollInitial:       chatTurnPollInitial,
		pollMax:           chatTurnPollMax,
		heartbeatInterval: chatTurnHeartbeatInterval,
	}
}

// awaitChatTurn blocks until no earlier turn in chatID is still before its reply. From the start
// of the wait until release, job is tracked as in flight and heartbeats. release must be called
// once the turn is over; it also wakes turns queued in this chat.
func (a *Agent) awaitChatTurn(ctx context.Context, job *models.Job, chatID uuid.UUID) (release func(), err error) {
	g := a.chatTurnGate()
	if g == nil || job == nil {
		return func() {}, nil
	}
	return g.acquire(ctx, job, chatID, func(waited time.Duration) {
		a.recordTurnStage(ctx, turnStageTurnQueueWait, waited)
	})
}

// acquire is awaitChatTurn on the gate; recordWait is called with the queued time when the turn
// had to wait.
func (g *chatTurnGate) acquire(ctx context.Context, job *models.Job, chatID uuid.UUID, recordWait func(time.Duration)) (func(), error) {
	g.tracker.add(job.ID, job.UserID, chatID)
	hbCtx, stopHeartbeat := context.WithCancel(context.WithoutCancel(ctx))
	go heartbeatJob(hbCtx, g.store, g.logger, g.heartbeatInterval, job)
	release := func() {
		stopHeartbeat()
		g.tracker.remove(job.ID)
		g.tracker.wakeChat(chatID)
	}

	waited, err := g.wait(ctx, job, chatID)
	if waited > 0 && recordWait != nil {
		recordWait(waited)
	}
	if err == nil {
		// The job may have been cancelled since its worker started: a follow-up taken in by the running
		// turn, or a Stop on another instance, which has no way to stop a worker here that is not yet
		// running a turn. Checked even when there was no wait, as the turn that took it in may have
		// finished before this worker got here.
		if st, serr := g.store.JobStatus(ctx, job.UserID, job.ID); serr == nil && st == models.JobStatusCancelled {
			err = errQueuedTurnCancelled
		}
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// jobToucher refreshes a job's updated_at.
type jobToucher interface {
	TouchJob(ctx context.Context, userID, id uuid.UUID) error
}

// heartbeatJob refreshes the job's updated_at until ctx ends, so any instance can tell a job that
// is being worked on from one whose worker died.
func heartbeatJob(ctx context.Context, store jobToucher, logger *zap.Logger, every time.Duration, job *models.Job) {
	if every <= 0 {
		return
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := store.TouchJob(ctx, job.UserID, job.ID); err != nil && ctx.Err() == nil {
				logger.Warn("job heartbeat failed", zap.String("job_id", job.ID.String()), zap.Error(err))
			}
		}
	}
}

// noteTurnJobStatus is called after a turn job's status changes. Once the job no longer blocks
// later turns (it reached inference_complete or beyond), it wakes the turns queued in its chat in
// this process instead of leaving them to their next poll.
func (a *Agent) noteTurnJobStatus(job *models.Job) {
	if job == nil || blocksLaterTurns(job.Status) {
		return
	}
	if chatID, ok := a.turns.markReplied(job.ID); ok {
		a.turns.wakeChat(chatID)
	}
}

// awaitUserChatTurn is awaitChatTurn for handleUserMessage, which owns its job's status. Its
// release also makes sure the job is terminal: a job the worker left non-terminal (a failed final
// status write) is otherwise left for Stop or the reaper.
func (a *Agent) awaitUserChatTurn(ctx context.Context, job *models.Job, chatID uuid.UUID) (func(), error) {
	wake, err := a.awaitChatTurn(ctx, job, chatID)
	if err != nil {
		return nil, err
	}
	return func() {
		a.finishAbandonedTurnJob(job)
		wake()
	}, nil
}

// turnBrokeOffMessage is the error of a turn that ended without saying why (a panic, or a status
// write that failed). People read it, so the cause itself goes only to the log.
const turnBrokeOffMessage = "Something went wrong and the reply could not be finished. Please try again."

// finishAbandonedTurnJob marks job terminal when its turn ended without doing so: complete when
// it already produced its reply (ResultID set at inference_complete, here or on the row), failed
// otherwise. The write is conditional on the row still being non-terminal, so a status another
// instance wrote meanwhile (Stop, the reaper) is left alone.
func (a *Agent) finishAbandonedTurnJob(job *models.Job) {
	g := a.chatTurnGate()
	if g == nil || job == nil || isTerminalJobStatus(job.Status) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), jobTerminalPersistTimeout)
	defer cancel()
	status, err := g.store.FinishTurnJobIfActive(ctx, job.UserID, job.ID, job.ResultID != nil, turnBrokeOffMessage)
	if err != nil {
		a.logger.Error("failed to finish chat job left non-terminal", zap.String("job_id", job.ID.String()), zap.Error(err))
		return
	}
	if status == "" {
		return
	}
	a.logger.Warn("chat job ended its turn non-terminal; finished it",
		zap.String("job_id", job.ID.String()), zap.String("was", string(job.Status)), zap.String("status", string(status)))
	job.Status = status
}

// FailInFlightTurns finishes the turn jobs this process is running or queueing, for a shutdown
// that will not let them complete: a turn that already saved its reply is marked complete, any
// other failed, so neither the client nor later turns in the chat wait on a worker that is gone.
// The workers are still running, so the row decides at the moment of the write.
// Jobs the database already shows terminal are left alone. Best effort: errors are logged.
func (a *Agent) FailInFlightTurns(ctx context.Context) {
	g := a.chatTurnGate()
	if g == nil {
		return
	}
	turns := g.tracker.snapshot()
	finished := 0
	for jobID, turn := range turns {
		current, err := g.store.JobStatus(ctx, turn.userID, jobID)
		if err != nil || isTerminalJobStatus(current) {
			continue
		}
		if err := finishInterruptedTurn(ctx, g.store, jobID, turn, turn.replied || !blocksLaterTurns(current)); err != nil {
			a.logger.Warn("shutdown: failed to finish in-flight turn job", zap.String("job_id", jobID.String()), zap.Error(err))
			continue
		}
		finished++
	}
	if finished > 0 {
		a.logger.Info("shutdown: finished in-flight turn jobs", zap.Int("count", finished))
	}
}

// finishInterruptedTurn ends a turn the shutdown interrupted. An Advanced run (ADR 0x026) that has
// not replied keeps the work in its draft as a partial reply, with the draft's generation metadata;
// a Standard turn that has not is only failed (its failure banner offers a retry).
func finishInterruptedTurn(ctx context.Context, store chatTurnStore, jobID uuid.UUID, turn inFlightTurn, replied bool) error {
	const msg = "Interrupted by a server shutdown"
	if !replied && turn.chatID != uuid.Nil {
		if handled, err := store.FinalizeAdvancedDraft(ctx, turn.userID, jobID, turn.chatID, false, msg, ""); err == nil && handled {
			return nil
		}
	}
	_, err := store.FinishTurnJobIfActive(ctx, turn.userID, jobID, replied, msg)
	return err
}

// endTurnBeforeReply records why a turn ended before its reply began, and returns the error the
// turn ends with: cancelled when it was stopped (its context ended, or its job was cancelled while
// queued), failed with cause otherwise, which also flags the user message so the thread offers a
// retry. A Stop surfaces as whatever step it interrupted, and has ended the turn's context, so the
// context is checked as well as cause, and the writes use one of their own.
func (a *Agent) endTurnBeforeReply(ctx context.Context, job *models.Job, cause error) error {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
	defer cancel()
	if !errors.Is(cause, context.Canceled) && ctx.Err() == nil {
		a.setJobStatusFailed(persistCtx, job, cause)
		return cause
	}
	if updated, err := a.ds.UpdateJobStatus(persistCtx, job.UserID, job.ID, models.JobStatusCancelled, ""); err != nil {
		a.logger.Error("failed to mark stopped chat job cancelled", zap.String("job_id", job.ID.String()), zap.Error(err))
	} else {
		*job = *updated
	}
	if !errors.Is(cause, context.Canceled) {
		cause = fmt.Errorf("%w: %w", context.Canceled, cause)
	}
	return cause
}

// beginEphemeralChatTurn takes this agent-job/webhook turn's place in its chat's queue and waits
// for it. A tracked turn (async webhook) queues as its own job, whose status the caller owns. An
// untracked one (a scheduled run) has no job row, so a ticket job is created to hold its place
// and is finished by end. end must be called with the turn's outcome once the turn is over. A
// ticket turn may end early, as soon as its reply is saved, and end is then a no-op the second time.
// ticket is that ticket job (nil for a tracked turn): it also holds an untracked Advanced run's
// draft (ADR 0x026).
func (a *Agent) beginEphemeralChatTurn(ctx context.Context, userID, chatID uuid.UUID, trackingJob *models.Job) (end func(error), ticket *models.Job, err error) {
	if trackingJob != nil {
		release, err := a.awaitChatTurn(ctx, trackingJob, chatID)
		if err != nil {
			return nil, nil, err
		}
		return func(error) { release() }, nil, nil
	}
	g := a.chatTurnGate()
	if g == nil {
		return func(error) {}, nil, nil
	}
	ticket, err = g.store.CreateJob(ctx, userID, models.Job{
		JobType:     JobTypeAgentJobRun,
		Reference:   chatID.String(),
		Status:      models.JobStatusPending,
		DraftDeltas: []string{},
		// The job the run is for, so a client following the ticket can name it (ADR 0x040).
		JobRun: models.JobRunFromContext(ctx),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to queue turn: %w", err)
	}
	finish := func(outcome error) {
		status, msg := models.JobStatusComplete, ""
		switch {
		case outcome == nil:
		case errors.Is(outcome, context.Canceled):
			status = models.JobStatusCancelled
		default:
			status, msg = models.JobStatusFailed, outcome.Error()
		}
		persistCtx, cancel := context.WithTimeout(context.Background(), jobTerminalPersistTimeout)
		defer cancel()
		if _, uerr := g.store.UpdateJobStatus(persistCtx, userID, ticket.ID, status, msg); uerr != nil {
			a.logger.Error("failed to finish turn ticket job", zap.String("job_id", ticket.ID.String()), zap.Error(uerr))
		} else if status == models.JobStatusFailed && failsWithoutPartial(outcome) {
			a.recordJobFailureCode(persistCtx, userID, ticket.ID, outcome)
		}
	}
	release, err := a.awaitChatTurn(ctx, ticket, chatID)
	if err != nil {
		finish(err)
		return nil, nil, err
	}
	if _, uerr := g.store.UpdateJobStatus(ctx, userID, ticket.ID, models.JobStatusProcessing, ""); uerr != nil {
		a.logger.Warn("failed to mark turn ticket job processing", zap.String("job_id", ticket.ID.String()), zap.Error(uerr))
	}
	// The ticket can be ended early, once the reply is saved (see handleEphemeralPrompt), so a
	// second call from the turn's deferred cleanup must do nothing.
	var once sync.Once
	return func(outcome error) {
		once.Do(func() {
			finish(outcome)
			release()
		})
	}, ticket, nil
}

// wait polls until no earlier live turn remains in chatID, returning how long it queued (zero
// when it never had to).
func (g *chatTurnGate) wait(ctx context.Context, self *models.Job, chatID uuid.UUID) (time.Duration, error) {
	start := time.Now()
	deadline := start.Add(g.timeout)
	delay := g.pollInitial
	queued := false
	var shown models.ChatTurnWaiting // what the queued turn's progress currently says it waits on
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			return queuedFor(queued, start), err
		}
		wake := g.tracker.waitCh(chatID)
		jobs, err := g.store.ListPendingTurnJobsForChat(ctx, self.UserID, chatID, self.ID)
		if err != nil {
			if ctx.Err() != nil {
				return queuedFor(queued, start), ctx.Err()
			}
			lastErr = err
			g.logger.Warn("chat turn gate: failed to list active turns; retrying",
				zap.String("job_id", self.ID.String()), zap.String("chat_id", chatID.String()), zap.Error(err))
		} else {
			lastErr = nil
			blockers := g.blockingTurnJobs(jobs, self, time.Now())
			if len(blockers) == 0 {
				if shown != "" {
					g.showWaiting(ctx, self, "")
				}
				if queued {
					g.logger.Info("chat turn gate: earlier turns replied; proceeding",
						zap.String("job_id", self.ID.String()), zap.String("chat_id", chatID.String()),
						zap.Duration("waited", time.Since(start)))
				}
				return queuedFor(queued, start), nil
			}
			if !queued {
				queued = true
				g.logger.Info("chat turn gate: queued behind earlier turns in this chat",
					zap.String("job_id", self.ID.String()), zap.String("chat_id", chatID.String()),
					zap.Int("ahead", len(blockers)), zap.String("next_job_id", blockers[0].ID.String()))
			}
			if shown == "" {
				shown = models.ChatTurnWaitingReply
				g.showWaiting(ctx, self, shown)
			}
		}
		if !time.Now().Before(deadline) {
			err := fmt.Errorf("%w (waited %s)", ErrChatTurnWaitTimeout, g.timeout)
			if lastErr != nil {
				err = fmt.Errorf("%w; last error: %w", err, lastErr)
			}
			g.logger.Warn("chat turn gate: gave up waiting for earlier turns",
				zap.String("job_id", self.ID.String()), zap.String("chat_id", chatID.String()))
			return queuedFor(queued, start), err
		}
		timer := time.NewTimer(min(delay, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return queuedFor(queued, start), ctx.Err()
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
		delay = min(delay*2, g.pollMax)
	}
}

// showWaiting records on self's job what it is queued behind (empty clears it), so a polling
// client can say why there is no reply yet. Best-effort and bounded: it is cosmetic and must
// never hold up or fail the turn. The turn has not started yet, so its progress holds nothing
// else to overwrite.
func (g *chatTurnGate) showWaiting(ctx context.Context, self *models.Job, waiting models.ChatTurnWaiting) {
	raw, err := json.Marshal(models.ChatTurnProgress{ToolCalls: []models.ChatTurnToolCall{}, WaitingOn: waiting})
	if err != nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), toolProgressPersistTimeout)
	defer cancel()
	if err := g.store.UpdateJobProgress(writeCtx, self.UserID, self.ID, string(raw)); err != nil {
		g.logger.Warn("chat turn gate: failed to record what the turn waits on",
			zap.String("job_id", self.ID.String()), zap.Error(err))
	}
}

func queuedFor(queued bool, start time.Time) time.Duration {
	if !queued {
		return 0
	}
	return time.Since(start)
}

// blockingTurnJobs returns the jobs in jobs that self must wait for: still before their reply,
// ordered before self, and not stale.
func (g *chatTurnGate) blockingTurnJobs(jobs []*models.Job, self *models.Job, now time.Time) []*models.Job {
	var out []*models.Job
	for _, j := range jobs {
		if j == nil || j.ID == self.ID || !blocksLaterTurns(j.Status) {
			continue
		}
		if !turnJobBefore(j.CreatedAt, j.ID, self.CreatedAt, self.ID) {
			continue
		}
		if g.staleAfter > 0 && now.Sub(j.UpdatedAt) > g.staleAfter {
			g.logger.Debug("chat turn gate: ignoring stale earlier turn",
				zap.String("job_id", self.ID.String()), zap.String("stale_job_id", j.ID.String()),
				zap.Time("updated_at", j.UpdatedAt))
			continue
		}
		out = append(out, j)
	}
	return out
}

// turnJobBefore reports whether job a precedes job b in turn order: created first, ties broken
// by id. Times compare at microseconds, the database's precision, so a job's in-memory
// created_at (nanoseconds) orders the same way as its stored one.
func turnJobBefore(aCreated time.Time, aID uuid.UUID, bCreated time.Time, bID uuid.UUID) bool {
	aCreated, bCreated = aCreated.Round(time.Microsecond), bCreated.Round(time.Microsecond)
	if !aCreated.Equal(bCreated) {
		return aCreated.Before(bCreated)
	}
	return aID.String() < bID.String()
}

func isTerminalJobStatus(s models.JobStatus) bool {
	return s == models.JobStatusComplete || s == models.JobStatusCancelled || s == models.JobStatusFailed
}
