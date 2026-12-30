package agent

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

const (
	// toolProgressPreviewRunes caps tool input/output previews in the live timeline. The full
	// values land on the persisted ToolCall rows; the timeline only needs enough to recognise
	// the call, and every write rewrites the whole payload.
	toolProgressPreviewRunes = 1000
	// toolProgressCardOutputRunes is the cap for the outputs the chat renders as a card while the
	// turn is still running (toolProgressCardTools), which must arrive whole to parse.
	toolProgressCardOutputRunes = 6000
	toolProgressPersistTimeout  = 2 * time.Second
	// advancedProgressMaxEntries caps the live timeline of an Advanced run (ADR 0x026), which can
	// make hundreds of calls: every write rewrites the whole payload, so only the newest calls
	// are kept live. Every call is still saved on the reply.
	advancedProgressMaxEntries = 60
)

// jobProgressWriter is the slice of the datastore the recorder needs.
type jobProgressWriter interface {
	UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error
}

// jobToolProgress records the agent loop's tool calls into a chat_message job's Progress
// (models.ChatTurnProgress) as they start and finish, so a polling client can show a live
// tool timeline instead of a bare typing indicator. All methods are nil-safe: paths without a
// job (sync agent runs, tests) simply don't record.
type jobToolProgress struct {
	persistParent context.Context
	ds            jobProgressWriter
	logger        *zap.Logger
	userID        uuid.UUID
	jobID         uuid.UUID
	// beforeTool runs before a call is recorded as started — used to flush buffered reply
	// text so a preamble ("let me check…") reaches the client ahead of the tool row.
	beforeTool func()
	now        func() time.Time

	mu      sync.Mutex
	entries []models.ChatTurnToolCall
	// step and plan are the Advanced run's current step and checklist (zero on Standard turns).
	step int
	plan []models.PlanItem
	// prompt is the question the turn is waiting on (ADR 0x042), nil when it is not waiting.
	prompt *models.AgentPromptView
	// pending is the newest snapshot not yet written; the writer goroutine always takes the
	// latest, so writes can't land out of order and a burst of updates coalesces into one.
	pending string

	wake      chan struct{} // capacity 1: "there is something pending"
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// newChatToolProgress builds the recorder for a chat turn, or nil when there is no datastore.
// The nil check happens on the concrete pointer: a nil *Datastore wrapped in jobProgressWriter
// would be a non-nil interface and panic on the first write.
func (a *Agent) newChatToolProgress(job *models.Job, beforeTool func()) *jobToolProgress {
	if a.ds == nil {
		return nil
	}
	return newJobToolProgress(a.lifecycleCtx, a.ds, a.logger, job, beforeTool)
}

func newJobToolProgress(persistParent context.Context, ds jobProgressWriter, logger *zap.Logger, job *models.Job, beforeTool func()) *jobToolProgress {
	if job == nil || ds == nil || job.ID == uuid.Nil || job.UserID == uuid.Nil {
		return nil
	}
	if persistParent == nil {
		persistParent = context.Background()
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	p := &jobToolProgress{
		persistParent: persistParent,
		ds:            ds,
		logger:        logger,
		userID:        job.UserID,
		jobID:         job.ID,
		beforeTool:    beforeTool,
		now:           time.Now,
		wake:          make(chan struct{}, 1),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
	go p.writeLoop()
	return p
}

// Close writes the final snapshot and stops the writer. Call it once the agent loop returns.
// The wait is bounded, so a stuck write can't hold up the end of the turn. Safe on nil and to
// call twice.
func (p *jobToolProgress) Close() {
	if p == nil {
		return
	}
	p.closeOnce.Do(func() { close(p.stop) })
	select {
	case <-p.done:
	case <-time.After(toolProgressPersistTimeout + time.Second):
		p.logger.Warn("chat turn progress writer did not finish in time", zap.String("job_id", p.jobID.String()))
	}
}

// writeLoop persists snapshots off the agent loop goroutine: progress is cosmetic, so a slow
// datastore must never hold up tool execution or streaming.
func (p *jobToolProgress) writeLoop() {
	defer close(p.done)
	// An unrecovered panic in this goroutine would take down the whole server over a cosmetic
	// feature; log it and stop writing progress for this turn instead.
	defer func() {
		if r := recover(); r != nil {
			p.logger.Error("chat turn progress writer panicked", zap.String("job_id", p.jobID.String()), zap.Any("panic", r))
		}
	}()
	for {
		select {
		case <-p.wake:
			p.writePending()
		case <-p.stop:
			p.writePending()
			return
		}
	}
}

func (p *jobToolProgress) writePending() {
	p.mu.Lock()
	payload := p.pending
	p.pending = ""
	p.mu.Unlock()
	p.persist(payload)
}

// schedule hands the newest snapshot to the writer without blocking. Call with p.mu held.
func (p *jobToolProgress) scheduleLocked() {
	p.pending = p.snapshotLocked()
	select {
	case p.wake <- struct{}{}:
	default: // a wake-up is already queued; the writer will pick up this newer snapshot
	}
}

// Seed starts the timeline with rows recorded before the agent loop (the memory-load row), so
// later snapshots keep them. Call it once, before the first Started; it writes nothing itself.
func (p *jobToolProgress) Seed(entries []models.ChatTurnToolCall) {
	if p == nil || len(entries) == 0 {
		return
	}
	p.mu.Lock()
	p.entries = append(p.entries, entries...)
	p.mu.Unlock()
}

// Started records use as running.
func (p *jobToolProgress) Started(round int, use provider.ToolUse) {
	if p == nil {
		return
	}
	if p.beforeTool != nil {
		p.beforeTool()
	}
	p.mu.Lock()
	p.entries = append(p.entries, models.ChatTurnToolCall{
		ID:        use.ID,
		Name:      use.Name,
		Input:     tools.TruncateRunes(string(use.Input), toolProgressPreviewRunes),
		Status:    models.ChatTurnToolRunning,
		Round:     round,
		Step:      p.step,
		StartedAt: p.now().UTC(),
	})
	if p.step > 0 && len(p.entries) > advancedProgressMaxEntries {
		p.entries = append([]models.ChatTurnToolCall(nil), p.entries[len(p.entries)-advancedProgressMaxEntries:]...)
	}
	p.scheduleLocked()
	p.mu.Unlock()
}

// SetStep records the Advanced run's current step (1-based); later calls are tagged with it.
func (p *jobToolProgress) SetStep(step int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.step = step
	p.scheduleLocked()
	p.mu.Unlock()
}

// SetPlan publishes the Advanced run's current plan.
func (p *jobToolProgress) SetPlan(plan []models.PlanItem) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.plan = append([]models.PlanItem(nil), plan...)
	p.scheduleLocked()
	p.mu.Unlock()
}

// SetPrompt publishes the question the turn waits on, or clears it (nil).
func (p *jobToolProgress) SetPrompt(prompt *models.AgentPromptView) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.prompt = prompt
	p.scheduleLocked()
	p.mu.Unlock()
}

// Finished marks the running entry for result.ID complete with an output preview, or failed by the
// same rule as the saved call (toolResultFailed), so both show it alike.
func (p *jobToolProgress) Finished(result provider.ToolResult) {
	if p == nil {
		return
	}
	p.mu.Lock()
	idx := -1
	for i := len(p.entries) - 1; i >= 0; i-- {
		if p.entries[i].ID == result.ID && p.entries[i].Status == models.ChatTurnToolRunning {
			idx = i
			break
		}
	}
	if idx < 0 {
		p.mu.Unlock()
		return
	}
	finishedAt := p.now().UTC()
	entry := &p.entries[idx]
	entry.Status = models.ChatTurnToolComplete
	if toolResultFailed(result.IsErr, result.Output) {
		entry.Status = models.ChatTurnToolError
	}
	entry.Output = tools.TruncateRunes(result.Output, toolProgressOutputCap(entry.Name))
	entry.FinishedAt = &finishedAt
	p.scheduleLocked()
	p.mu.Unlock()
}

func (p *jobToolProgress) snapshotLocked() string {
	raw, err := json.Marshal(models.ChatTurnProgress{ToolCalls: p.entries, Step: p.step, Plan: p.plan, Prompt: p.prompt})
	if err != nil {
		p.logger.Warn("failed to encode chat turn progress", zap.String("job_id", p.jobID.String()), zap.Error(err))
		return ""
	}
	return string(raw)
}

// persist is best-effort: the timeline is cosmetic, so a failed write is logged and the turn
// carries on. It runs on the writer goroutine, bounded by toolProgressPersistTimeout.
func (p *jobToolProgress) persist(payload string) {
	if payload == "" {
		return
	}
	writeCtx, cancel := context.WithTimeout(p.persistParent, toolProgressPersistTimeout)
	defer cancel()
	if err := p.ds.UpdateJobProgress(writeCtx, p.userID, p.jobID, payload); err != nil {
		p.logger.Warn("failed to persist chat turn progress", zap.String("job_id", p.jobID.String()), zap.Error(err))
	}
}

// toolProgressCardTools are the tools whose live output the chat renders as a card mid-turn, so
// the person can act on it while the turn waits (generate_expressions' candidates, while ask_user
// asks which to keep).
var toolProgressCardTools = map[string]struct{}{
	tools.GenerateExpressionsToolSpec.Name: {},
}

// toolProgressOutputCap is how much of a tool's output the live timeline keeps.
func toolProgressOutputCap(name string) int {
	if _, ok := toolProgressCardTools[name]; ok {
		return toolProgressCardOutputRunes
	}
	return toolProgressPreviewRunes
}
