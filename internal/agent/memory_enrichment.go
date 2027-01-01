package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"go.uber.org/zap"
)

// memoryEnrichmentToolCallName is the display-only pseudo tool-call name used to surface
// the automatic per-turn memory enrichment in the chat UI. It is not a real dispatched
// tool; toolContextPolicyFor excludes it from cross-turn persistence since the same
// memories are re-fetched fresh each turn.
const memoryEnrichmentToolCallName = "Load Memory"

// contextEnrichmentToolCallName is that same row on a turn whose retrieval ran the extended plan
// (ADR 0x056): it loads entities, other conversations' summaries and file pointers as well as
// memories, so "Load Memory" understated it. Rows saved before the rename keep the old name.
const contextEnrichmentToolCallName = "Load Context"

// enrichmentToolCallName is the row's name for a turn: "Load Context" when its retrieval ran
// extended, "Load Memory" otherwise.
func enrichmentToolCallName(extended bool) string {
	if extended {
		return contextEnrichmentToolCallName
	}
	return memoryEnrichmentToolCallName
}

func memoryToolCall(memories []string) *models.ToolCall {
	return enrichmentToolCall(false, memories)
}

func enrichmentToolCall(extended bool, memories []string) *models.ToolCall {
	header := "Retrieved memories:"
	// Retrieved context alone (no memories) gets its own header rather than an empty memory list.
	if len(memories) > 0 && memories[0] == retrievedDisplayHeader {
		header, memories = "Retrieved context:", memories[1:]
	}
	output := fmt.Sprintf("%s\n\n %s", header, strings.Join(memories, "\n\n"))
	return &models.ToolCall{
		ToolName:   enrichmentToolCallName(extended),
		ToolOutput: output,
	}
}

const memoryEnrichmentFailureMessage = "Failed to retrieve memories"

func failedMemoryEnrichmentToolCall(extended bool) *models.ToolCall {
	return &models.ToolCall{
		ToolName:  enrichmentToolCallName(extended),
		ToolError: memoryEnrichmentFailureMessage,
	}
}

func additionalContextItemsFromChatContext(chatCtx *chatContext) []models.AdditionalContextItem {
	if chatCtx == nil || (len(chatCtx.memories) == 0 && len(chatCtx.retrievedItems) == 0) {
		return nil
	}

	out := make([]models.AdditionalContextItem, 0, len(chatCtx.memories)+len(chatCtx.retrievedItems))
	for _, formatted := range chatCtx.memories {
		if strings.TrimSpace(formatted) == "" {
			continue
		}
		if strings.HasPrefix(formatted, "Note on recalled memories:") {
			continue
		}
		item := models.AdditionalContextItem{Type: models.AdditionalContextTypeMemory, Content: formatted}
		if chatCtx.isUserNameLine(formatted) {
			item.Type = models.AdditionalContextTypeUserName
			out = append(out, item)
			continue
		}
		if mem := matchLiveMemoryByFormattedContent(formatted, chatCtx.liveMemories); mem != nil {
			id := mem.ID
			item.MemoryID = &id
			item.Scope = normalizeMemoryScope(mem.Scope)
		}
		out = append(out, item)
	}
	// Retrieved items (ADR 0x056) persist alongside, so later turns replay them like memories.
	out = append(out, chatCtx.retrievedItems...)
	if len(out) == 0 {
		return nil
	}
	return out
}

func memoryToolCallsForChatContext(chatCtx *chatContext) []*models.ToolCall {
	if chatCtx == nil {
		return nil
	}
	if chatCtx.memoryEnrichmentFailed {
		return []*models.ToolCall{failedMemoryEnrichmentToolCall(chatCtx.extendedRecall)}
	}
	// A recall-off turn retrieved nothing: its user-name line alone is no "Load Memory" call.
	if len(chatCtx.memories) > 0 && !chatCtx.recallOffWithoutMemories() {
		return []*models.ToolCall{enrichmentToolCall(chatCtx.extendedRecall, append(append([]string{}, chatCtx.memories...), retrievedDisplayLines(chatCtx.retrievedItems)...))}
	}
	// Retrieved items alone (no memories, such as an entity hint) still show what was loaded.
	if len(chatCtx.retrievedItems) > 0 {
		return []*models.ToolCall{enrichmentToolCall(chatCtx.extendedRecall, retrievedDisplayLines(chatCtx.retrievedItems))}
	}
	return nil
}

// getMemoriesForEnrichment is getMemories, or the test override (which adds no user-name line),
// or nothing in mock/local mode.
func (a *Agent) getMemoriesForEnrichment(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, err error) {
	if a.testHooks.GetMemoriesOverride != nil {
		formatted, err := a.testHooks.GetMemoriesOverride(ctx, userID, chatID, personalityID, userMessage)
		return formatted, nil, "", err
	}
	if !a.memoryEnrichmentRuns() {
		a.logger.Debug("mock/local mode: skipping memory enrichment", zap.String("chat_id", chatID.String()))
		return nil, nil, "", nil
	}
	return a.getMemories(ctx, userID, chatID, personalityID, userMessage, sandboxed)
}

// memoryEnrichmentRuns reports whether getMemoriesForEnrichment will actually retrieve memories.
// Mock/local mode: memory enrichment needs a provider call (query inference + embeddings), so it
// is a deliberate no-op rather than a surprise deny-transport failure mid-flow. A test override
// always counts as running.
func (a *Agent) memoryEnrichmentRuns() bool {
	return a.testHooks.GetMemoriesOverride != nil || !a.nonVendorLLM()
}

// loadTurnMemories runs best-effort memory enrichment for a turn, shown in the job's live tool
// timeline as a "Load Memory" row: running during retrieval, then complete with the memories (or
// an error). The row is only added when retrieval really runs, so mock/local turns (which skip
// it) never show one. userNameLine is the user-name line getMemories put first in memories ("" when
// none, or when retrieval failed and memories is empty).
func (a *Agent) loadTurnMemories(ctx context.Context, progress *memoryLoadProgress, userID, chatID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, failed bool) {
	if progress != nil && a.memoryEnrichmentRuns() {
		progress.Started(ctx)
	}
	memories, liveMemories, userNameLine, failed = a.getMemoriesBestEffort(ctx, userID, chatID, personalityID, userMessage, sandboxed)
	if progress != nil {
		progress.Finished(ctx, memories, failed)
	}
	return memories, liveMemories, userNameLine, failed
}

// getMemoriesBestEffort attempts memory enrichment and degrades gracefully on any failure.
// When it fails, it logs the error and returns an empty memory list (and no user-name line) along
// with a failure flag.
func (a *Agent) getMemoriesBestEffort(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, failed bool) {
	defer a.timeTurnStage(ctx, turnStageMemoryEnrichment)()
	memories, liveMemories, userNameLine, err := a.getMemoriesForEnrichment(ctx, userID, chatID, personalityID, userMessage, sandboxed)
	if err != nil {
		// Note: the underlying memory retrieval path logs errors at the failure site(s).
		// Keep this at Debug to avoid duplicate error logs while still attaching user/chat context.
		a.logger.Info("memory enrichment failed; proceeding without memories",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err),
		)
		// Lines the turn built before the failure (the user's name on a first message) still go.
		if memories == nil {
			memories = []string{}
		}
		return memories, nil, userNameLine, true
	}
	return memories, liveMemories, userNameLine, false
}

// appendMemoryMessages adds memory messages to the input message list
func appendMemoryMessages(messages []responses.ResponseInputItemUnionParam, memories []string) []responses.ResponseInputItemUnionParam {
	if len(memories) > 0 {
		memoryText := fmt.Sprintf("Here are potentially relevant memories:\n\n %s", strings.Join(memories, "\n\n"))
		messages = append(messages, responses.ResponseInputItemParamOfMessage(memoryText, provider.RoleDeveloper))
	}
	return messages
}
