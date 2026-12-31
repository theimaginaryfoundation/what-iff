package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func isFirstCheckpoint(chatCtx *chatContext) bool {
	return chatCtx.chat.CheckpointSummary == ""
}

func maxTurnsBeforeCheckpoint(chatCtx *chatContext) int {
	if isFirstCheckpoint(chatCtx) {
		return checkpointMaxAssistantMessagesSinceStart
	}
	return checkpointMaxAssistantMessagesSinceSummary
}

// claimCheckpoint takes the chat's checkpoint claim for a due checkpoint, so only one runs per chat
// at a time. The next turn no longer waits for a running checkpoint, so its own end-of-turn check
// can fire while the pass is still going; it would summarize the same turns again and race the
// pass's writes. A turn that does not get the claim just carries on with the saved summary, and the
// check runs again at the end of the next turn. checkpointCount is the chat's count the decision used:
// a checkpoint that finished since the turn loaded the chat has moved it, and this turn's messages
// were not due after all. ok is false when the checkpoint must not run; call release when it is over.
func (a *Agent) claimCheckpoint(ctx context.Context, userID, chatID uuid.UUID, checkpointCount int, decision checkpointDecision) (release func(), ok bool) {
	claimedAt, claimed, err := a.ds.ClaimChatCheckpoint(ctx, userID, chatID, checkpointCount, checkpointClaimStaleAfter)
	if err != nil {
		a.logger.Warn("failed to claim the chat checkpoint; skipping it this turn",
			zap.String("chat_id", chatID.String()), zap.Error(err))
		return nil, false
	}
	if !claimed {
		a.metrics().Add(ctx, telemetry.ChatCheckpointsSkipped, 1, telemetry.AttrReason.String(decision.Trigger))
		a.logger.Info("another checkpoint is running or has finished since this turn started; skipping",
			zap.String("chat_id", chatID.String()), zap.String("reason", decision.Reason))
		return nil, false
	}
	return func() {
		// Detached: the turn's context may already be cancelled, and the claim must not outlive it.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
		defer cancel()
		_ = a.ds.ReleaseChatCheckpoint(releaseCtx, userID, chatID, claimedAt)
	}, true
}

// postMessageProcessing runs the turn's checkpoint (summary, scratchpad, memories) when one is due.
func (a *Agent) postMessageProcessing(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) {
	// Mock/local mode: checkpoint summarization requires provider calls (summary
	// inference, scratchpad/memory archival), so compaction is intentionally
	// skipped rather than allowed to hit the deny transport mid-checkpoint.
	if a.nonVendorLLM() {
		a.logger.Debug("mock/local mode: skipping checkpoint evaluation", zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}

	if chatCtx.historyUnread {
		a.logger.Warn("skipping the checkpoint check: this turn could not read its history",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}

	assistantMessageCount, err := a.ds.GetChatMessageCount(ctx, userID, chatMessage.ChatID, models.MessageOriginFilterAssistant)
	if err != nil {
		a.logger.Error("failed to get assistant message count", zap.Error(err))
		return
	}

	// Token-based heuristics: chatMessage.Tokens holds the last call's input token usage.
	lastInputTokens := int(chatMessage.Tokens)

	estimatedContextTokens := 0
	if n, err := a.OpenAIProvider.CountTokens(chatCtx.chat.CheckpointSummary); err == nil {
		estimatedContextTokens += n
	}
	if n, err := a.OpenAIProvider.CountTokens(chatCtx.chat.Scratchpad); err == nil {
		estimatedContextTokens += n
	}
	budget := resolveTurnContextBudget(chatCtx)
	decision := decideCheckpoint(checkpointPolicy{
		MinAssistantMessagesSinceCheckpoint: maxTurnsBeforeCheckpoint(chatCtx),
		MaxLastInputTokens:                  budget.MaxLastInputTokens,
		MaxEstimatedContextTokens:           budget.MaxEstimatedContextTokens,
		MinTurnsBetweenCheckpoints:          budget.MinTurnsBetweenCheckpoints,
	}, checkpointInputs{
		TotalAssistantMessages:          assistantMessageCount,
		CheckpointAssistantMessageCount: chatCtx.chat.CheckpointUserMessageCount, // Backward-compatible storage field; currently tracks checkpoint message count.
		LastInputTokens:                 lastInputTokens,
		EstimatedContextTokens:          estimatedContextTokens,
	})

	if !decision.ShouldCheckpoint {
		return
	}
	releaseCheckpoint, ok := a.claimCheckpoint(ctx, userID, chatMessage.ChatID, chatCtx.chat.CheckpointUserMessageCount, decision)
	if !ok {
		return
	}
	defer releaseCheckpoint()
	a.metrics().Add(ctx, telemetry.ChatCheckpoints, 1, telemetry.AttrReason.String(decision.Trigger))
	a.metrics().Record(ctx, telemetry.ChatCheckpointContextTokens, float64(estimatedContextTokens))
	a.metrics().Record(ctx, telemetry.ChatCheckpointMessages, float64(chatCtx.chat.CheckpointUserMessageCount))
	a.logger.Debug("checkpointing chat",
		zap.String("chat_id", chatMessage.ChatID.String()),
		zap.String("reason", decision.Reason),
		zap.String("user", userID.String()),
		zap.Int("assistant_messages_since_checkpoint", decision.AssistantMessagesSinceCheck),
		zap.Int("assistant_message_count", assistantMessageCount),
		zap.Int("last_input_tokens", lastInputTokens),
		zap.Int("estimated_context_tokens", estimatedContextTokens),
	)
	// The checkpoint is bounded: a provider that hangs costs this checkpoint (and the claim above),
	// which the next one redoes, not the thread.
	checkpointCtx, cancelCheckpoint := context.WithTimeout(ctx, checkpointTimeout)
	defer cancelCheckpoint()
	// Only genuine OpenAI (Responses API) chats can thread checkpoints off a
	// PreviousResponseID. Every other chat (Anthropic, z.ai, Gemini, a connection
	// model) rebuilds context from the DB via the "Claude" checkpoint path. Both paths
	// run their scratchpad, memory and summary steps on the memory role's model.
	// A connection model rebuilds from the DB too: no connection returns an
	// OpenAI response id to chain off.
	//
	// The memory model is resolved once and pinned for the whole checkpoint. Its steps would
	// otherwise each resolve it again, and a choice saved mid-checkpoint, or a settings read
	// that failed only the first time, would send a step that continues the stored response
	// to a model that can't. It is resolved inside the run, so a fallback becomes its notice.
	a.withBackgroundNotices(checkpointCtx, userID, chatMessage.ChatID, func(checkpointCtx context.Context) {
		memory, err := a.utilityTargetFor(checkpointCtx, provider.UtilityRoleMemory)
		if err != nil {
			// Every step runs on the memory role's model: with none to use, none runs, and each
			// says why (or, for a role switched off, clears what it said before).
			a.logCheckpointSkipped(chatMessage.ChatID, err)
			run := backgroundRunFrom(checkpointCtx)
			for _, step := range checkpointNoticeSteps(chatCtx.chat) {
				run.step(step, err)
			}
			return
		}
		checkpointCtx = withUtilityTarget(checkpointCtx, provider.UtilityRoleMemory, memory)
		if !checkpointChainsResponses(chatCtx, memory) {
			a.runCheckpointClaude(checkpointCtx, userID, chatMessage, agentMessage, chatCtx, assistantMessageCount, modelContext, decision.Reason)
		} else {
			a.runCheckpointOpenAI(checkpointCtx, userID, chatMessage, agentMessage, chatCtx, assistantMessageCount, modelContext, decision.Reason)
		}
	})
	if errors.Is(checkpointCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		a.logger.Warn("checkpoint ran out of time; the next checkpoint will retry it",
			zap.String("chat_id", chatMessage.ChatID.String()),
			zap.Duration("budget", checkpointTimeout))
	}
}

// checkpointNoticeSteps are the steps a checkpoint on chat would run with a memory model, so a
// skipped checkpoint leaves notices only for steps whose later success can clear them.
func checkpointNoticeSteps(chat *models.Chat) []models.BackgroundStep {
	steps := []models.BackgroundStep{models.BackgroundStepSummary}
	runScratchpad, _ := checkpointSteps(chat, false)
	if runScratchpad {
		steps = append(steps, models.BackgroundStepScratchpad)
	}
	if _, runExtraction := checkpointSteps(chat, runScratchpad); runExtraction {
		steps = append(steps, models.BackgroundStepMemory)
	}
	return steps
}

// logCheckpointSkipped logs a checkpoint that can't run because its memory model can't be
// resolved: quietly when the role is switched off, which the account chose.
func (a *Agent) logCheckpointSkipped(chatID uuid.UUID, err error) {
	if errors.Is(err, ErrUtilityRoleOff) {
		a.logger.Debug("checkpoint skipped: the memory role is switched off", zap.String("chat_id", chatID.String()))
		return
	}
	a.logger.Warn("checkpoint skipped: no memory model to run it on",
		zap.String("chat_id", chatID.String()), zap.Error(err))
}

// checkpointRebuildsFromDB reports whether a chat's checkpoint rebuilds its
// context from the DB (the "Claude" path) rather than chaining off an OpenAI
// Responses id: every chat but one on OpenAI's own Responses API, and every turn that carried
// pre/post context (models.TurnOptions), whatever its model. That turn's response chain holds the
// caller's context in its input, so chaining off it would let the scratchpad, memories and summary
// see it; the rebuild reads the context with the turn's context stripped. A later turn without
// context chains safely: each turn's Responses input is built afresh from the DB (the adapter
// chains previous_response_id only across one turn's own tool rounds), so its chain never reaches
// an earlier turn's response.
func checkpointRebuildsFromDB(chatCtx *chatContext) bool {
	return chatCtx.turnOptions.HasContext() ||
		chatCtx.connection != nil ||
		models.UsesAnthropicMessagesAPI(chatCtx.modelProvider, chatCtx.model) ||
		models.UsesOpenAIChatCompletionsAPI(chatCtx.modelProvider, chatCtx.model)
}

// runCheckpointOpenAI performs the scratchpad → memory → summary checkpoint sequence for
// OpenAI-model chats using PreviousResponseID threading off the last agent response.
func (a *Agent) runCheckpointOpenAI(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, assistantMessageCount int, inferenceModelContext *provider.ModelContext, reason string) {
	// OpenAI checkpointing relies on PreviousResponseID chaining.
	if agentMessage == nil || agentMessage.ResponseID == nil || strings.TrimSpace(*agentMessage.ResponseID) == "" {
		a.logger.Error("cannot checkpoint OpenAI without a non-empty PreviousResponseID",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}

	// 1) Scratchpad generation
	var newScratchpadContent, oldScratchpadContent string
	var newScratchpadResponseID *string
	hasScratchpad := false
	// A sandboxed chat updates its own sandbox scratchpad, never the personality-wide one; if that
	// fails, memory extraction still runs, off the turn's own response (see checkpointSteps).
	sandboxed := chatCtx.chat.IsSandboxed()
	if runScratchpad, _ := checkpointSteps(chatCtx.chat, false); runScratchpad {
		doneScratchpad := a.timeTurnStage(ctx, turnStageCheckpointScratchpad)
		newScratchpad, err := a.updateScratchpad(ctx, userID, agentMessage.ResponseID, chatCtx)
		doneScratchpad()
		backgroundRunFrom(ctx).step(models.BackgroundStepScratchpad, err)
		if err != nil {
			a.logger.Error("failed to update scratchpad during checkpoint", zap.Error(err))
		} else {
			newScratchpadContent = newScratchpad.Content
			oldScratchpadContent = newScratchpad.Previous
			newScratchpadResponseID = newScratchpad.ResponseID
			hasScratchpad = true
		}
	}

	// Open the compaction audit record now that the new scratchpad exists but BEFORE memory
	// extraction, so every merge/link/create event groups under this compaction.
	compactionEventID := a.beginCompactionEvent(ctx, userID, chatCtx, inferenceModelContext, chatMessage.ChatID, "OpenAI", reason, agentMessage.ID, oldScratchpadContent, newScratchpadContent, hasScratchpad, agentMessage.ToolCalls)

	// 2) Memory extraction — hangs off the scratchpad response so the model sees the scratchpad
	// delta (old vs new) without advancing the user thread pointer. If scratchpad generation
	// failed, intentionally defer both extraction and roll-forward dedupe to the next checkpoint:
	// compaction requires that delta, and a later checkpoint safely retries it.
	if sandboxed && !hasScratchpad {
		newScratchpadResponseID = agentMessage.ResponseID
	}
	if _, runExtraction := checkpointSteps(chatCtx.chat, hasScratchpad); runExtraction && a.checkpointMayExtractMemories(chatCtx, chatMessage.ChatID) {
		doneMemory := a.timeTurnStage(ctx, turnStageCheckpointMemory)
		err := a.extractMemoriesWithScratchpadDelta(ctx, userID, chatMessage.ChatID, newScratchpadResponseID, inferenceModelContext, chatCtx, compactionEventID)
		doneMemory()
		backgroundRunFrom(ctx).step(models.BackgroundStepMemory, err)
	}

	// 3) Conversation summarization
	doneSummary := a.timeTurnStage(ctx, turnStageCheckpointSummary)
	summary, err := a.summarizeConversationForCheckpoint(ctx, userID, chatCtx, checkpointSummarySource{
		PreviousResponseID: agentMessage.ResponseID,
	})
	doneSummary()
	backgroundRunFrom(ctx).step(models.BackgroundStepSummary, err)
	if err != nil {
		a.logger.Error("failed to summarize conversation for checkpoint", zap.Error(err))
		return
	}

	donePersist := a.timeTurnStage(ctx, turnStageCheckpointPersist)
	if a.persistCheckpointSummary(ctx, userID, chatMessage.ChatID, summary, assistantMessageCount, "OpenAI", chatMessage, agentMessage) {
		a.finishCompactionEvent(ctx, userID, compactionEventID, summary)
		a.unloadToolsUnusedInSegment(ctx, userID, chatMessage.ChatID, checkpointSegmentStart(chatCtx))
	}
	donePersist()
}

// runCheckpointClaude performs the scratchpad → memory → summary checkpoint sequence for
// every chat that can't chain off an OpenAI response ("Claude" is historical) by rebuilding
// conversation context from the DB (no PreviousResponseID).
func (a *Agent) runCheckpointClaude(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, assistantMessageCount int, modelContext *provider.ModelContext, reason string) {
	if agentMessage == nil {
		a.logger.Warn("skipping Claude checkpoint: assistant message is nil",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}
	if modelContext == nil {
		a.logger.Error("skipping Claude checkpoint: model context is nil",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}
	// 1) Scratchpad generation.
	//
	// The scratchpad and memory steps mutate the ModelContext they are given
	// (updateScratchpadClaude appends the scratchpad-update *prompt* turn, and the
	// memory step appends the scratchpad content + extraction prompt). Those
	// instruction turns were found to confuse the summarizer into writing about the
	// scratchpad instead of the conversation. So run the scratchpad → memory steps on
	// a clone and keep the original modelContext pristine for the summarizer (step 3).
	// Inference modelContext predates the assistant reply; include it so scratchpad/memory
	// match what OpenAI sees via PreviousResponseID on the same turn.
	archivalCtx := checkpointArchivalContext(modelContext, agentMessage.Message)
	var newScratchpadContent, oldScratchpadContent string
	hasScratchpad := false
	var scratchpadCtx *provider.ModelContext
	runScratchpad, _ := checkpointSteps(chatCtx.chat, false)
	if runScratchpad || chatCtx.chat.IsSandboxed() {
		// Sandboxed chats extract memories from this context even when their scratchpad step fails.
		scratchpadCtx = archivalCtx.Clone()
	}
	if runScratchpad {
		doneScratchpad := a.timeTurnStage(ctx, turnStageCheckpointScratchpad)
		newScratchpad, err := a.updateScratchpadClaude(ctx, userID, chatCtx, scratchpadCtx)
		doneScratchpad()
		backgroundRunFrom(ctx).step(models.BackgroundStepScratchpad, err)
		if err != nil {
			a.logger.Error("failed to update scratchpad during Claude checkpoint", zap.Error(err))
		} else {
			newScratchpadContent = newScratchpad.Content
			oldScratchpadContent = newScratchpad.Previous
			hasScratchpad = true
			scratchpadCtx.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, newScratchpad.Content, false)
		}
	}

	// Open the compaction audit record before memory extraction so merge events group under it.
	compactionEventID := a.beginCompactionEvent(ctx, userID, chatCtx, modelContext, chatMessage.ChatID, "Claude", reason, agentMessage.ID, oldScratchpadContent, newScratchpadContent, hasScratchpad, agentMessage.ToolCalls)

	// 2) Memory extraction — old scratchpad is chatCtx.chat.Scratchpad (pre-turn value); new
	// scratchpad is the just-generated content. If scratchpad generation failed, intentionally
	// defer both extraction and roll-forward dedupe to the next checkpoint: compaction requires
	// that delta, and a later checkpoint safely retries it.
	if _, runExtraction := checkpointSteps(chatCtx.chat, hasScratchpad); runExtraction && a.checkpointMayExtractMemories(chatCtx, chatMessage.ChatID) {
		doneMemory := a.timeTurnStage(ctx, turnStageCheckpointMemory)
		err := a.extractMemoriesWithScratchpadDeltaClaude(ctx, userID, chatMessage.ChatID, scratchpadCtx, modelContext, chatCtx, compactionEventID)
		backgroundRunFrom(ctx).step(models.BackgroundStepMemory, err)
		if err != nil {
			a.logger.Error("failed to extract memories during Claude checkpoint", zap.Error(err))
		}
		doneMemory()
	}

	// 3) Conversation summarization — uses pristine inference modelContext plus the
	// assistant reply (explicit OpenAI input items; same prompt as the threaded path).
	doneSummary := a.timeTurnStage(ctx, turnStageCheckpointSummary)
	summary, err := a.summarizeConversationForCheckpoint(ctx, userID, chatCtx, checkpointSummarySource{
		ModelContext:   modelContext,
		AssistantReply: agentMessage.Message,
	})
	doneSummary()
	backgroundRunFrom(ctx).step(models.BackgroundStepSummary, err)
	if err != nil {
		a.logger.Error("failed to summarize conversation for Claude checkpoint", zap.Error(err))
		return
	}

	donePersist := a.timeTurnStage(ctx, turnStageCheckpointPersist)
	if a.persistCheckpointSummary(ctx, userID, chatMessage.ChatID, summary, assistantMessageCount, "Claude", chatMessage, agentMessage) {
		a.finishCompactionEvent(ctx, userID, compactionEventID, summary)
		a.unloadToolsUnusedInSegment(ctx, userID, chatMessage.ChatID, checkpointSegmentStart(chatCtx))
	}
	donePersist()
}

// persistCheckpointSummary writes the live checkpoint state for the turn userMsg -> agentMsg (either
// may be nil). It returns false only when that authoritative chat write fails; best-effort
// summary-memory failures do not prevent the checkpoint from completing.
func (a *Agent) persistCheckpointSummary(ctx context.Context, userID, chatID uuid.UUID, summary string, assistantMessageCount int, providerName string, userMsg, agentMsg *models.ChatMessage) bool {
	assistantMessageID := uuid.Nil
	if agentMsg != nil {
		assistantMessageID = agentMsg.ID
	}
	if a.memoryTool != nil {
		embeddingVector, err := a.memoryTool.CreateEmbedding(ctx, summary)
		if err != nil {
			a.logger.Error("failed to create summary memory embedding",
				zap.String("provider", providerName),
				zap.String("chat_id", chatID.String()),
				zap.Error(err))
		} else if err := a.ds.UpsertChatSummaryMemory(ctx, userID, chatID, summary, embeddingVector); err != nil {
			a.logger.Error("failed to upsert checkpoint summary memory",
				zap.String("provider", providerName),
				zap.String("chat_id", chatID.String()),
				zap.Error(err))
		}
	}

	// Preserve the legacy checkpoint column and clear response_id atomically so
	// conversation continuity survives summary-memory write failures.
	windowStart := a.checkpointWindowStart(ctx, userID, chatID, userMsg, agentMsg)
	if err := a.ds.UpdateChatCheckpointStateAndClearResponseID(ctx, userID, chatID, summary, assistantMessageCount, windowStart); err != nil {
		a.logger.Error("failed to persist chat checkpoint state and clear response id after checkpoint",
			zap.String("provider", providerName),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		return false
	}
	if assistantMessageID != uuid.Nil {
		if err := a.ds.SetChatMessageCheckpointCompletedAt(ctx, userID, assistantMessageID, time.Now().UTC()); err != nil {
			a.logger.Warn("failed to set checkpoint_completed_at on assistant message",
				zap.String("message_id", assistantMessageID.String()),
				zap.Error(err))
		}
	}
	return true
}

// checkpointWindowStart returns where the chat's live history window starts after a checkpoint of
// the turn userMsg -> agentMsg. It is stored as last_checkpoint_at, and history loads the messages
// sent at or after it. The summary covers the conversation up to and including agentMsg, so the
// window starts just after the reply, not when the checkpoint finished. A message sent while the
// checkpoint ran (the next user message, queued behind this turn) then stays in history instead of
// hiding behind a summary that never saw it (#268).
//
// A message saved during the turn itself, other than the reply, was not seen by the summary either
// (it arrived mid-inference, from a webhook or a second tab). Then the window starts just before the
// turn's user message, so that message and the whole turn stay live together. With no reply time to
// go on it falls back to now, the old cursor; a failed lookup is logged and treated as no such
// message.
func (a *Agent) checkpointWindowStart(ctx context.Context, userID, chatID uuid.UUID, userMsg, agentMsg *models.ChatMessage) time.Time {
	if agentMsg == nil || agentMsg.SentAt.IsZero() {
		return time.Now()
	}
	if userMsg == nil || userMsg.SentAt.IsZero() || a.ds == nil {
		return checkpointWindowStartAfter(time.Time{}, agentMsg.SentAt, nil)
	}
	firstOther, err := a.ds.FirstChatMessageSentAtSince(ctx, userID, chatID, userMsg.SentAt, userMsg.ID, agentMsg.ID)
	if err != nil {
		a.logger.Warn("checkpoint: failed to look for messages the summary did not see; starting the window after the reply",
			zap.String("chat_id", chatID.String()), zap.Error(err))
		firstOther = nil
	}
	return checkpointWindowStartAfter(userMsg.SentAt, agentMsg.SentAt, firstOther)
}

// checkpointWindowStartAfter is checkpointWindowStart's rule, one microsecond (the database's
// precision) either side: just after the reply, or, when another message (firstOther, the earliest
// sent at or after the user message) came before the reply, just before the user message.
func checkpointWindowStartAfter(userSentAt, replySentAt time.Time, firstOther *time.Time) time.Time {
	afterReply := replySentAt.Add(time.Microsecond)
	if firstOther != nil && firstOther.Before(afterReply) && !userSentAt.IsZero() {
		return userSentAt.Add(-time.Microsecond)
	}
	return afterReply
}
