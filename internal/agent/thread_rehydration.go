package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

const (
	// JobTypeThreadRehydration is the Job.job_type for lazy summarization of an imported thread
	// triggered when the user first opens or prepares it, or a turn arrives, after it was restored from the archive.
	JobTypeThreadRehydration = "thread_rehydration"

	// rehydrationKeepTurns is how many trailing user turns stay live (loaded verbatim) after
	// rehydration; everything before is captured in the checkpoint summary. Per product design the
	// restored thread keeps a few turns of real context so the next reply feels continuous.
	rehydrationKeepTurns = 5

	// rehydrationSinglePassChars is the transcript size (characters) below which we summarize in one
	// pass. Above it we chunk + roll up to stay within model/context and cost budgets on very long
	// (100+ turn) imported threads. ~200k chars is roughly 50k tokens.
	rehydrationSinglePassChars = 200_000
	// rehydrationChunkChars bounds each map-reduce chunk for long transcripts.
	rehydrationChunkChars = 120_000

	rehydrationSummaryMaxTokens = 1200
	rehydrationChunkMaxTokens   = 800

	// rehydrationWaitTimeout bounds how long an inbound inference turn stalls waiting for an
	// in-flight rehydration summary before proceeding without it (graceful degrade).
	rehydrationWaitTimeout  = 120 * time.Second
	rehydrationPollInterval = 1 * time.Second

	// importMemoryMaxPerThread caps how many seeded memories we keep per imported thread so one long
	// conversation can't flood the user's memory store. Set generously: extraction is intentionally
	// eager (see importMemoryExtractionInstructions), so this is a safety ceiling, not a target.
	importMemoryMaxPerThread = 30
	// importMemoryExtractMaxTokens bounds the JSON memory-extraction response per chunk; sized for the
	// eager target (~15-25 memories) plus headroom.
	importMemoryExtractMaxTokens = 3000
)

// WaitForThreadRehydration stalls until an in-flight rehydration for the chat reaches a terminal
// state (ready/failed), or the timeout/ctx elapses. It is a no-op for threads that are not pending
// (native threads, already-ready imports). This is the "stall the inference job" gate: it lets a user
// send a message immediately after restoring a thread while the summary finishes, instead of blocking
// the UI. On timeout normal imports degrade; prepareChatContextOn rejects guided restores until ready.
//
// It also starts the summary for an imported thread that has none yet, so a turn that arrives without
// the thread ever being opened (webhook, API, scheduled job, a thread that was unarchived in bulk)
// still runs on the summary + recent window rather than the full history. A turn into an archived
// thread counts as intent too.
func (a *Agent) WaitForThreadRehydration(ctx context.Context, userID, chatID uuid.UUID) {
	info, err := a.ds.GetChatRehydrationInfo(ctx, userID, chatID)
	if err != nil {
		a.logger.Warn("rehydration gate: failed to read state", zap.String("chat_id", chatID.String()), zap.Error(err))
		return
	}
	state := info.State
	if info.NeedsRehydration() {
		if a.EnqueueThreadRehydration(ctx, userID, chatID, true) {
			state = models.RehydrationStatePending
		} else if state, err = a.ds.GetChatRehydrationState(ctx, userID, chatID); err != nil {
			// Another caller may have claimed it first, so the state has moved on.
			a.logger.Warn("rehydration gate: failed to re-read state", zap.String("chat_id", chatID.String()), zap.Error(err))
			return
		}
	}
	if !isRehydrationInFlight(state) {
		return
	}
	// Only a turn that actually stalls records the stage, so its count is the stalled-turn rate.
	defer a.timeTurnStage(ctx, turnStageRehydrationWait)()

	a.logger.Info("rehydration gate: stalling turn until summary ready", zap.String("chat_id", chatID.String()))
	deadline := time.Now().Add(rehydrationWaitTimeout)
	ticker := time.NewTicker(rehydrationPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state, err = a.ds.GetChatRehydrationState(ctx, userID, chatID)
			if err != nil {
				// A missing/unauthorized chat will never settle — stop instead of polling to timeout.
				if errors.Is(err, datastore.ErrChatNotFound) {
					a.logger.Warn("rehydration gate: chat not found; proceeding", zap.String("chat_id", chatID.String()))
					return
				}
				a.logger.Warn("rehydration gate: poll failed", zap.String("chat_id", chatID.String()), zap.Error(err))
				continue
			}
			if !isRehydrationInFlight(state) {
				a.logger.Info("rehydration gate: summary settled, proceeding",
					zap.String("chat_id", chatID.String()), zap.String("state", state))
				return
			}
			if time.Now().After(deadline) {
				a.logger.Warn("rehydration gate: timed out waiting for summary; proceeding degraded",
					zap.String("chat_id", chatID.String()))
				return
			}
		}
	}
}

func isRehydrationInFlight(state string) bool {
	return state == models.RehydrationStatePending || state == models.RehydrationStateProcessing
}

// EnqueueThreadRehydration claims an imported thread for its one-time summary (state pending) and
// runs summarization in the background, reporting whether it started one. Callers run it on a signal
// of intent to talk in the thread (opening it, preparing it, a turn arriving), not when it is
// unarchived: bulk unarchiving a hundred threads must not start a hundred summaries for threads that
// will mostly never be used. The claim is atomic and only succeeds for an imported thread without a
// summary that is not already in flight or done, so repeats are no-ops. includeArchived lets a turn
// into an archived thread start it; opening one never does. It is safe to call on the request
// goroutine: it detaches the context so the work outlives the HTTP response.
// An explicitly guided unarchive is also intent: it starts preparation immediately and may
// claim a native conversation or a failed guided attempt with an older checkpoint.
func (a *Agent) EnqueueThreadRehydration(ctx context.Context, userID, chatID uuid.UUID, includeArchived bool) bool {
	// The caller's user is authoritative: a turn's context may not carry it.
	detachedCtx, _ := middleware.CopyUserToIDContext(context.WithValue(ctx, middleware.UserIDKey, userID), context.Background())

	claimed, err := a.ds.ClaimChatRehydration(detachedCtx, userID, chatID, includeArchived)
	if err != nil {
		a.logger.Error("thread rehydration: failed to claim", zap.String("chat_id", chatID.String()), zap.Error(err))
		return false
	}
	if !claimed {
		return false
	}

	job, err := a.ds.CreateJob(detachedCtx, userID, models.Job{
		JobType:   JobTypeThreadRehydration,
		Reference: chatID.String(),
		Status:    models.JobStatusPending,
	})
	if err != nil {
		a.logger.Error("thread rehydration: failed to create job", zap.String("chat_id", chatID.String()), zap.Error(err))
		// Release the claim so the next open retries; left pending, nothing would ever run it.
		if serr := a.ds.SetChatRehydrationState(detachedCtx, userID, chatID, models.RehydrationStateFailed); serr != nil {
			a.logger.Error("thread rehydration: failed to mark failed after job error", zap.String("chat_id", chatID.String()), zap.Error(serr))
		}
		return false
	}

	go func() {
		finish := a.startJobRun(detachedCtx, job)
		outcome := telemetry.JobOutcomePanic
		defer func() { finish(outcome) }()
		outcome = a.runThreadRehydration(detachedCtx, userID, chatID, job.ID)
	}()
	return true
}

// SupportsGuidedRestore reports whether this backend can rebuild a real working summary.
// Mock/local backends intentionally do not implement the summarization utility.
func (a *Agent) SupportsGuidedRestore() bool {
	return a != nil && !a.nonVendorLLM()
}

// runThreadRehydration executes the summarization and persists the checkpoint + window pointer.
// On any failure it marks the chat rehydration_state=failed so the inference gate stops waiting.
// It returns the job outcome for telemetry (success, failed or panic).
func (a *Agent) runThreadRehydration(ctx context.Context, userID, chatID, jobID uuid.UUID) (outcome string) {
	defer func() {
		if v := recover(); v != nil {
			outcome = telemetry.JobOutcomePanic
			a.logger.Error("thread rehydration: panic",
				zap.String("chat_id", chatID.String()),
				zap.Any("panic", v),
				zap.ByteString("stack", debug.Stack()))
			a.failRehydration(ctx, userID, chatID, jobID, "panic during rehydration")
		}
	}()

	if _, err := a.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusProcessing, ""); err != nil {
		a.logger.Warn("thread rehydration: failed to mark job processing", zap.String("job_id", jobID.String()), zap.Error(err))
	}
	if err := a.ds.SetChatRehydrationState(ctx, userID, chatID, models.RehydrationStateProcessing); err != nil {
		a.logger.Warn("thread rehydration: failed to mark processing", zap.String("chat_id", chatID.String()), zap.Error(err))
	}

	msgs, err := a.ds.GetChatMessagesForSummary(ctx, userID, chatID)
	if err != nil {
		a.failRehydration(ctx, userID, chatID, jobID, fmt.Sprintf("load messages: %v", err))
		return telemetry.JobOutcomeFailed
	}

	// A thread that already has a summary (remote sync flagged it stale: more messages arrived
	// after the summary than a reply reads) is caught up: only the messages from its window start
	// on are split, and the older part of them is folded into the existing summary.
	prior, err := a.ds.GetChatSummary(ctx, userID, chatID)
	if errors.Is(err, datastore.ErrChatNotFound) {
		// Deleted since the transcript was read: nothing to persist to, and nothing wrong.
		a.logger.Info("thread rehydration: chat gone before summarizing", zap.String("chat_id", chatID.String()))
		if _, err := a.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusComplete, ""); err != nil {
			a.logger.Warn("thread rehydration: failed to complete job", zap.String("job_id", jobID.String()), zap.Error(err))
		}
		return telemetry.JobOutcomeSuccess
	}
	if err != nil {
		a.failRehydration(ctx, userID, chatID, jobID, fmt.Sprintf("load summary: %v", err))
		return telemetry.JobOutcomeFailed
	}
	pending, priorSummary := msgs, ""
	guidance := strings.TrimSpace(prior.RestoreGuidance)
	// Never replace real working context with the import-only mock placeholder.
	// Also protect queued restores if the deployment backend changed after confirmation.
	if guidance != "" && !a.SupportsGuidedRestore() {
		a.failRehydration(ctx, userID, chatID, jobID, "guided restore is unavailable in mock/local mode; unarchive without guidance or use a summarization-capable backend")
		return telemetry.JobOutcomeFailed
	}
	if guidance == "" && prior.Summary != "" && prior.WindowStart != nil {
		// Empty when nothing came after the summary: the split below then finds no turns to
		// summarize and the thread is simply marked ready again.
		pending, priorSummary = messagesFrom(msgs, *prior.WindowStart), prior.Summary
	}

	summarizeMsgs, windowStartIdx, needs := splitForRehydration(pending, rehydrationKeepTurns)
	if guidance != "" && len(msgs) > 0 {
		// Explicit restoration preferences rebuild from the full original transcript, not a stale
		// summary. Old raw turns are not replayed after this guided working summary is prepared.
		summarizeMsgs, needs = msgs, true
	}
	if !needs {
		// Thread is short enough to load in full; no summary needed. Mark ready without a checkpoint
		// so the entire (small) history is used as context. (A caught-up thread keeps its summary.)
		if err := a.ds.SetChatRehydrationState(ctx, userID, chatID, models.RehydrationStateReady); err != nil {
			a.failRehydration(ctx, userID, chatID, jobID, fmt.Sprintf("mark ready: %v", err))
			return telemetry.JobOutcomeFailed
		}
		// Seed long-term memories from the (short) thread too — even a few turns can carry durable
		// facts. Runs after the gate is released; best-effort so it never fails the job. A caught-up
		// thread has nothing new outside the live window, which its own checkpoints will cover.
		if priorSummary == "" && guidance == "" {
			a.extractAndStoreImportedMemories(ctx, userID, chatID, msgs)
		}
		if _, err := a.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusComplete, ""); err != nil {
			a.logger.Warn("thread rehydration: failed to complete short-thread job", zap.String("job_id", jobID.String()), zap.Error(err))
		}
		a.logger.Info("thread rehydration: thread short enough, no summary needed",
			zap.String("chat_id", chatID.String()), zap.Int("messages", len(msgs)))
		return telemetry.JobOutcomeSuccess
	}

	var summary string
	if a.nonVendorLLM() {
		// Mock/local mode: summarization is a provider call. Use a deterministic
		// fake so the rehydration state machine still completes and imported
		// threads remain chattable (WaitForThreadRehydration gates every turn on them).
		summary = fmt.Sprintf("Mock rehydration summary of %d imported messages.", len(summarizeMsgs))
		if priorSummary != "" {
			summary = priorSummary + "\n" + summary
		}
		a.logger.Debug("mock/local mode: using deterministic rehydration summary", zap.String("chat_id", chatID.String()))
	} else {
		var err error
		summary, err = a.summarizeImportedThreadWithGuidance(ctx, userID, priorSummary, summarizeMsgs, guidance)
		if err != nil {
			a.failRehydration(ctx, userID, chatID, jobID, fmt.Sprintf("summarize: %v", err))
			return telemetry.JobOutcomeFailed
		}
	}

	windowStart := restoredWindowStart(pending, windowStartIdx, guidance != "")
	// The checkpoint cadence counts every reply before the window, summarized now or before.
	assistantCount := countAssistantMessagesBefore(msgs, windowStart)

	if err := a.ds.SetImportedThreadRehydrated(ctx, userID, chatID, summary, assistantCount, windowStart, guidance != ""); err != nil {
		a.failRehydration(ctx, userID, chatID, jobID, fmt.Sprintf("persist: %v", err))
		return telemetry.JobOutcomeFailed
	}

	// Best-effort: index the summary as a searchable Summary-scope memory, mirroring live checkpoints.
	// Skipped in mock/local mode: embeddings are a provider call.
	if a.memoryTool != nil && !a.nonVendorLLM() {
		if vec, embErr := a.memoryTool.CreateEmbedding(ctx, summary); embErr != nil {
			a.logger.Warn("thread rehydration: summary embedding failed", zap.String("chat_id", chatID.String()), zap.Error(embErr))
		} else if upErr := a.ds.UpsertChatSummaryMemory(ctx, userID, chatID, summary, vec); upErr != nil {
			a.logger.Warn("thread rehydration: summary memory upsert failed", zap.String("chat_id", chatID.String()), zap.Error(upErr))
		}
	}

	// Seed long-term memories from the full transcript, or for a caught-up thread from the part
	// just folded in. The state is already ready (gate released), so this extra LLM work delays
	// only job completion, not the user's next turn. Best-effort.
	memorySource := msgs
	if priorSummary != "" {
		memorySource = summarizeMsgs
	}
	// Do not mine new long-term memories from omitted raw history during a guided restore.
	// Existing memories remain stored; the user can explicitly save selected facts later.
	if guidance == "" {
		a.extractAndStoreImportedMemories(ctx, userID, chatID, memorySource)
	}

	if _, err := a.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusComplete, ""); err != nil {
		a.logger.Warn("thread rehydration: failed to complete job", zap.String("job_id", jobID.String()), zap.Error(err))
	}

	a.logger.Info("thread rehydration complete",
		zap.String("chat_id", chatID.String()),
		zap.Int("summarized_messages", len(summarizeMsgs)),
		zap.Int("kept_turns", rehydrationKeepTurns),
		zap.Time("window_start", windowStart))
	return telemetry.JobOutcomeSuccess
}

func (a *Agent) failRehydration(ctx context.Context, userID, chatID, jobID uuid.UUID, reason string) {
	a.logger.Error("thread rehydration failed", zap.String("chat_id", chatID.String()), zap.String("reason", reason))
	if err := a.ds.SetChatRehydrationState(ctx, userID, chatID, models.RehydrationStateFailed); err != nil {
		a.logger.Error("thread rehydration: failed to mark failed", zap.String("chat_id", chatID.String()), zap.Error(err))
	}
	if _, err := a.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusFailed, reason); err != nil {
		a.logger.Error("thread rehydration: failed to mark job failed", zap.String("job_id", jobID.String()), zap.Error(err))
	}
}

// splitForRehydration partitions a chronological message list into the prefix to summarize and the
// trailing window to keep live. needs is false when there are not more than keepTurns user turns,
// meaning the thread is short enough to load fully without a summary.
func splitForRehydration(msgs []models.ChatMessage, keepTurns int) (summarize []models.ChatMessage, windowStartIdx int, needs bool) {
	if keepTurns < 1 {
		keepTurns = 1
	}

	var userIdxs []int
	for i, m := range msgs {
		if m.Origin == models.MessageOriginUser {
			userIdxs = append(userIdxs, i)
		}
	}

	if len(userIdxs) <= keepTurns {
		return nil, 0, false
	}

	windowStartIdx = userIdxs[len(userIdxs)-keepTurns]
	return msgs[:windowStartIdx], windowStartIdx, true
}

// countAssistantMessagesBefore counts the replies in a chronological message list sent before t.
func countAssistantMessagesBefore(msgs []models.ChatMessage, t time.Time) int {
	n := 0
	for _, m := range msgs {
		if !m.SentAt.Before(t) {
			break
		}
		if m.Origin == models.MessageOriginAssistant {
			n++
		}
	}
	return n
}

func countAssistantMessages(msgs []models.ChatMessage) int {
	n := 0
	for _, m := range msgs {
		if m.Origin == models.MessageOriginAssistant {
			n++
		}
	}
	return n
}

// buildTranscript renders messages as a role-tagged plain-text transcript for summarization.
func buildTranscript(msgs []models.ChatMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		role := "User"
		if m.Origin == models.MessageOriginAssistant {
			role = "Assistant"
		}
		text := strings.TrimSpace(m.Message)
		if text == "" {
			continue
		}
		b.WriteString(role)
		b.WriteString(": ")
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	return b.String()
}

// summarizeImportedThread produces a single compact summary of the pre-window transcript. For long
// threads it map-reduces: summarize message chunks, then roll the partial summaries up into one.
// prior, when set, is the thread's existing summary of everything before msgs: the result covers
// both (a catch-up after remote sync appended messages past the summary).
func (a *Agent) summarizeImportedThread(ctx context.Context, userID uuid.UUID, prior string, msgs []models.ChatMessage) (string, error) {
	return a.summarizeImportedThreadWithGuidance(ctx, userID, prior, msgs, "")
}

func (a *Agent) summarizeImportedThreadWithGuidance(ctx context.Context, userID uuid.UUID, prior string, msgs []models.ChatMessage, guidance string) (string, error) {
	transcript := buildTranscript(msgs)
	if strings.TrimSpace(transcript) == "" {
		return "", fmt.Errorf("empty transcript")
	}

	if len(transcript) <= rehydrationSinglePassChars {
		return a.summarizeText(ctx, userID, summaryInstructionsWithRestoreGuidance(checkpointConversationSummaryInstructions, guidance), withPriorSummary(prior, transcript), rehydrationSummaryMaxTokens)
	}

	// Map: chunk by message boundaries within a character budget and summarize each chunk.
	chunks := chunkMessagesByChars(msgs, rehydrationChunkChars)
	partials := make([]string, 0, len(chunks))
	for i, chunk := range chunks {
		part, err := a.summarizeText(ctx, userID, summaryInstructionsWithRestoreGuidance(rehydrationChunkInstructions, guidance), buildTranscript(chunk), rehydrationChunkMaxTokens)
		if err != nil {
			return "", fmt.Errorf("summarizing chunk %d/%d: %w", i+1, len(chunks), err)
		}
		partials = append(partials, fmt.Sprintf("Section %d:\n%s", i+1, part))
	}

	// Reduce: roll the section summaries up into one cohesive summary.
	rollupInput := fmt.Sprintf("The following are ordered section summaries of one long conversation. Produce a single cohesive summary as instructed.\n\n%s", strings.Join(partials, "\n\n"))
	return a.summarizeText(ctx, userID, summaryInstructionsWithRestoreGuidance(checkpointConversationSummaryInstructions, guidance), withPriorSummary(prior, rollupInput), rehydrationSummaryMaxTokens)
}

// restoredWindowStart excludes pre-restore raw turns for guided restores, using the database's
// microsecond precision. Standard restores retain their existing recent-turn window.
func restoredWindowStart(msgs []models.ChatMessage, index int, guided bool) time.Time {
	if guided {
		return msgs[len(msgs)-1].SentAt.Add(time.Microsecond)
	}
	return msgs[index].SentAt
}

// withPriorSummary puts a thread's existing summary ahead of what continues it, so one summary
// covers both.
func withPriorSummary(prior, input string) string {
	if strings.TrimSpace(prior) == "" {
		return input
	}
	return "Summary of the conversation up to this point:\n" + prior + "\n\nThe conversation then continued:\n\n" + input
}

// messagesFrom returns the suffix of a chronological message list sent at or after from (empty
// when every message is older).
func messagesFrom(msgs []models.ChatMessage, from time.Time) []models.ChatMessage {
	for i, m := range msgs {
		if !m.SentAt.Before(from) {
			return msgs[i:]
		}
	}
	return msgs[len(msgs):]
}

// chunkMessagesByChars groups consecutive messages so each chunk's transcript stays under maxChars.
// A single oversized message becomes its own chunk (it will be truncated by the model's own limits).
func chunkMessagesByChars(msgs []models.ChatMessage, maxChars int) [][]models.ChatMessage {
	if maxChars < 1 {
		maxChars = rehydrationChunkChars
	}
	var (
		chunks  [][]models.ChatMessage
		current []models.ChatMessage
		size    int
	)
	for _, m := range msgs {
		mlen := len(m.Message) + 16 // role label + separators
		if size+mlen > maxChars && len(current) > 0 {
			chunks = append(chunks, current)
			current = nil
			size = 0
		}
		current = append(current, m)
		size += mlen
	}
	if len(current) > 0 {
		chunks = append(chunks, current)
	}
	return chunks
}

// extractAndStoreImportedMemories mines durable long-term memories from a freshly rehydrated imported
// thread and persists them, mirroring the live checkpoint memory-extraction pipeline minus the
// scratchpad delta (imported threads have no scratchpad). It chunks long transcripts, accumulates up
// to importMemoryMaxPerThread, and stores each as an embedded Memory tied to the chat. Best-effort:
// every failure is logged and never fails the rehydration job. Per product design, this seeds the
// user's memory store so an import leaves them with ~10-20 memories per rehydrated thread.
func (a *Agent) extractAndStoreImportedMemories(ctx context.Context, userID, chatID uuid.UUID, msgs []models.ChatMessage) {
	if a.OpenAIProvider == nil || a.memoryTool == nil {
		return
	}
	// Mock/local mode: memory mining is inference + embeddings — deliberately skipped.
	if a.nonVendorLLM() {
		a.logger.Debug("mock/local mode: skipping imported-memory extraction", zap.String("chat_id", chatID.String()))
		return
	}
	if strings.TrimSpace(buildTranscript(msgs)) == "" {
		return
	}

	// Chunk long transcripts so each extraction call stays within budget; accumulate across chunks up
	// to the per-thread cap.
	chunks := chunkMessagesByChars(msgs, rehydrationChunkChars)
	var extracted []models.ExtractedMemory
	for _, chunk := range chunks {
		if len(extracted) >= importMemoryMaxPerThread {
			break
		}
		mems, err := a.extractMemoriesFromTranscript(ctx, userID, buildTranscript(chunk))
		if err != nil {
			a.logger.Warn("imported memory extraction: chunk failed",
				zap.String("chat_id", chatID.String()), zap.Error(err))
			continue
		}
		extracted = append(extracted, mems...)
	}

	memories := memoryutil.NormalizeExtractedMemories(extracted, importMemoryMaxPerThread)

	// Evaluate the thread's personality now, at rehydration time (not when it was imported or
	// unarchived), so a personality assigned or re-assigned since is honoured. CreateMemory applies
	// the shared auto-pin rule to it: a User-scoped memory is pinned to the personality only if that
	// personality has auto_pin_memories on; otherwise it stays global. A failed lookup degrades to
	// unpinned (global), the pre-personality behaviour, rather than guessing.
	personalityID, err := a.ds.GetChatPersonalityID(ctx, userID, chatID)
	if err != nil {
		a.logger.Warn("imported memory extraction: personality lookup failed; storing unpinned",
			zap.String("chat_id", chatID.String()), zap.Error(err))
		personalityID = uuid.Nil
	}

	stored, pinned := 0, 0
	for _, mem := range memories {
		embedding, err := a.memoryTool.CreateEmbedding(ctx, mem.Content)
		if err != nil {
			a.logger.Warn("imported memory extraction: embedding failed",
				zap.String("chat_id", chatID.String()), zap.Error(err))
			continue
		}
		created, err := a.ds.CreateMemory(ctx, userID, models.Memory{
			ChatID:     chatID,
			Content:    mem.Content,
			Scope:      mem.Scope,
			Confidence: mem.Confidence.Float(),
			Status:     models.MemoryStatusActive,
		}, embedding, personalityID)
		if err != nil {
			a.logger.Warn("imported memory extraction: create memory failed",
				zap.String("chat_id", chatID.String()), zap.Error(err))
			continue
		}
		stored++
		if created.PinnedPersonalityID != nil {
			pinned++
		}
	}

	// The scope decision is recorded on each memory (chat_id = source thread, pinned_personality_id
	// = personality scope, none = global/thread); this logs it per run so it is inspectable too.
	a.logger.Info("imported memory extraction complete",
		zap.String("chat_id", chatID.String()),
		zap.String("personality_id", personalityID.String()),
		zap.Int("candidates", len(memories)),
		zap.Int("stored", stored),
		zap.Int("pinned_to_personality", pinned))
}

// extractMemoriesFromTranscript runs one structured-JSON memory-extraction call over a plain
// role-tagged transcript using the fixed archival model. Unlike the live path it does not chain off a
// PreviousResponseID; the transcript is the direct input.
func (a *Agent) extractMemoriesFromTranscript(ctx context.Context, userID uuid.UUID, transcript string) ([]models.ExtractedMemory, error) {
	if strings.TrimSpace(transcript) == "" {
		return nil, nil
	}
	params := responses.ResponseNewParams{
		Model:            archivalOpenAIModel,
		SafetyIdentifier: openai.String(userID.String()),
		MaxOutputTokens:  openai.Int(importMemoryExtractMaxTokens),
		Instructions:     openai.String(importMemoryExtractionInstructions),
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String(transcript),
		},
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name:        "MemoryExtraction",
					Schema:      memoryExtractionSchema,
					Strict:      openai.Bool(true),
					Description: openai.String("Memory Extraction JSON"),
					Type:        "json_schema",
				},
			},
		},
	}
	resp, err := a.OpenAIProvider.CallWithRetry(telemetry.WithCallPath(ctx, telemetry.CallPathMemory), params)
	if err != nil {
		return nil, fmt.Errorf("openai memory extraction: %w", err)
	}
	var out models.ExtractedMemoryResponse
	if err := json.Unmarshal([]byte(resp.OutputText()), &out); err != nil {
		return nil, fmt.Errorf("unmarshal memory extraction: %w", err)
	}
	return out.Memories, nil
}

// summarizeText runs a one-shot summarization with the given instructions over input text using the
// fixed archival OpenAI model (the app's primary provider). Returns an error if no OpenAI provider is
// configured; there is no secondary provider for archival summarization.
func (a *Agent) summarizeText(ctx context.Context, userID uuid.UUID, instructions, input string, maxTokens int) (string, error) {
	pathCtx := telemetry.WithCallPath(ctx, telemetry.CallPathConversationSummary)

	if a.OpenAIProvider != nil {
		params := responses.ResponseNewParams{
			Model:            archivalOpenAIModel,
			SafetyIdentifier: openai.String(userID.String()),
			MaxOutputTokens:  openai.Int(int64(maxTokens)),
			Instructions:     openai.String(instructions),
			Input: responses.ResponseNewParamsInputUnion{
				OfString: openai.String(input),
			},
		}
		resp, err := a.OpenAIProvider.CallWithRetry(pathCtx, params)
		if err != nil {
			return "", fmt.Errorf("openai summarize: %w", err)
		}
		summary := strings.TrimSpace(resp.OutputText())
		if summary == "" {
			return "", fmt.Errorf("openai summarize returned empty summary")
		}
		return summary, nil
	}

	return "", fmt.Errorf("no summarization provider configured")
}
