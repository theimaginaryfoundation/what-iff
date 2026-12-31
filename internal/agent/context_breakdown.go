package agent

import (
	"context"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// buildContextBreakdown snapshots the model context into a per-turn, per-segment token
// breakdown (the "Context X-ray"). Context segments and tool definitions are best-effort
// cl100k estimates; when vendor input usage is available, the total is authoritative and
// an explicit remainder captures provider framing, image input, and other un-attributable cost.
func (a *Agent) buildContextBreakdown(chatCtx *chatContext, modelContext *provider.ModelContext, inputTokens int64, toolCalls []*models.ToolCall) *modeltypes.ContextBreakdown {
	if modelContext == nil {
		return nil
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	stats := modelContext.SegmentBreakdown(counter)
	if len(stats) == 0 {
		return nil
	}
	segments := make([]modeltypes.ContextSegmentStat, 0, len(stats))
	total := 0
	for _, s := range stats {
		segments = append(segments, modeltypes.ContextSegmentStat{
			Kind:      string(s.Kind),
			Segments:  s.Segments,
			Tokens:    s.Tokens,
			Cacheable: s.Cacheable,
			Images:    s.Images,
		})
		total += s.Tokens
	}
	currentToolTokens, currentToolSegments := a.countCurrentToolCallTokens(toolCalls)
	if currentToolTokens > 0 {
		merged := false
		for i := range segments {
			if segments[i].Kind != string(provider.SegmentKindToolResult) {
				continue
			}
			segments[i].Tokens += currentToolTokens
			segments[i].Segments += currentToolSegments
			merged = true
			break
		}
		if !merged {
			segments = append(segments, modeltypes.ContextSegmentStat{
				Kind:     string(provider.SegmentKindToolResult),
				Segments: currentToolSegments,
				Tokens:   currentToolTokens,
			})
		}
		total += currentToolTokens
	}
	if inputTokens > 0 {
		// ContextBreakdown uses ints for JSON/UI compatibility. Clamp only an
		// implausibly large provider report rather than allowing a narrow-int
		// overflow to turn billed usage negative.
		billed := clampTokensToInt(inputTokens)
		if remainder := billed - total; remainder > 0 {
			segments = append(segments, modeltypes.ContextSegmentStat{
				Kind:     "vendor_prompt_other",
				Segments: 1,
				Tokens:   remainder,
			})
		}
		total = billed
	}
	breakdown := &modeltypes.ContextBreakdown{
		Version:     modeltypes.ContextBreakdownVersion,
		Segments:    segments,
		TotalTokens: total,
		CapturedAt:  time.Now().UTC(),
		Inputs:      contextInputs(chatCtx, modelContext),
	}
	applyContextBudgets(breakdown, chatCtx, inputTokens)
	if chatCtx != nil {
		breakdown.Model = chatCtx.model
		breakdown.Provider = chatCtx.modelProvider
	}
	return breakdown
}

// applyContextBudgets sets the X-ray's budgets from what enforces them, so the gauge cannot drift
// from the turn's real limits (#397): the checkpoint ceiling the chat's context budget resolves
// to (resolveContextBudget, as postMessageProcessing uses) with the input it is compared to
// (turnContextTokensFrom), and on an Advanced turn the run's own compaction ceiling. An Advanced
// run's final call carries its steps' work, so its total is read against the run ceiling, not
// the checkpoint one.
func applyContextBudgets(breakdown *modeltypes.ContextBreakdown, chatCtx *chatContext, finalInputTokens int64) {
	breakdown.BudgetTokens = resolveTurnContextBudget(chatCtx).MaxLastInputTokens
	breakdown.AgentLoop = string(models.AgentLoopStandard)
	if finalInputTokens > 0 {
		breakdown.CheckpointInputTokens = clampTokensToInt(turnContextTokensFrom(chatCtx, finalInputTokens))
	}
	if chatCtx == nil || chatCtx.agentRun == nil {
		// agentRun is set only once the Advanced loop actually ran (an adapter that cannot
		// continue falls back to the Standard loop).
		return
	}
	breakdown.AgentLoop = string(models.AgentLoopAdvanced)
	breakdown.RunBudgetTokens = clampTokensToInt(chatCtx.advancedContext.ceilingTokens)
	breakdown.RunCompactions = chatCtx.advancedContext.compactions
}

// clampTokensToInt narrows a token count for the int-typed ContextBreakdown fields.
func clampTokensToInt(tokens int64) int {
	maxInt := int64(^uint(0) >> 1)
	if tokens > maxInt {
		return int(maxInt)
	}
	return int(tokens)
}

// countCurrentToolCallTokens estimates the dynamic tool-call material replayed during
// this turn. Tool calls are persisted on the assistant message only after generation;
// counting them here keeps the X-ray faithful without changing the model context used
// for inference. Provider-specific wrappers remain in vendor_prompt_other.
func (a *Agent) countCurrentToolCallTokens(toolCalls []*models.ToolCall) (tokens, segments int) {
	if len(toolCalls) == 0 {
		return 0, 0
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	for _, toolCall := range toolCalls {
		if toolCall == nil {
			continue
		}
		segments++
		for _, content := range []string{toolCall.ToolInput, toolCall.ToolOutput, toolCall.ToolError} {
			if content == "" {
				continue
			}
			if n, err := counter.CountTokens(content); err == nil {
				tokens += n
			}
		}
	}
	return tokens, segments
}

// persistContextBreakdown captures and stores the model-context X-ray for an assistant
// message. Best-effort: failures are logged and never surfaced to the turn, and the value
// is also set on the in-memory message so callers that keep using it stay consistent.
func (a *Agent) persistContextBreakdown(ctx context.Context, userID uuid.UUID, agentMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext, result *provider.GenerateResponse) {
	if agentMessage == nil {
		return
	}
	inputTokens := int64(0)
	if result != nil {
		inputTokens = result.InputTokens
	}
	breakdown := a.buildContextBreakdown(chatCtx, modelContext, inputTokens, agentMessage.ToolCalls)
	if breakdown == nil {
		return
	}
	agentMessage.ContextBreakdown = breakdown
	if err := a.ds.SetChatMessageContextBreakdown(ctx, userID, agentMessage.ID, breakdown); err != nil {
		a.logger.Warn("failed to persist context breakdown",
			zap.String("chat_message_id", agentMessage.ID.String()),
			zap.Error(err),
		)
	}
}
