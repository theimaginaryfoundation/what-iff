package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The extraction loop's instructions (ADR 0x058). What makes a good memory is the one-shot
// extraction's own guidance (memoryExtractionPrompt, or the chat's memoryExtractionPromptForChat
// override, then memoryExtractionPostamble), reused word for word; what follows it here is only how
// to work with the tools.

// extractionLoopProcedure is how the loop works: check, then write, then finish.
const extractionLoopProcedure = `**How to work (you have tools for this):**

You are maintaining long-term memory, not chatting: nobody sees your messages, only what your tools do and the log.

1. Decide what in the recent conversation is worth remembering, using the guidance above.
2. Before saving something that may already be stored, check with find_context (mode "search", a short query). The loaded memories listed in the developer message are already known: do not search for those.
3. Then, for each thing worth remembering:
   - new: save it with create_memory (one fact per call). Where the guidance above says to return a list of memories, save each one with create_memory instead.
   - already stored and still right: skip it, and say so with log_note (kind "skip").
   - stored but now out of date or slightly wrong: correct it with update_memory.
   - stored and no longer true at all: archive it with archive_memory, then save the new fact if there is one.
4. If you notice a loaded or found memory that is plainly wrong, fix it the same way, even if the conversation did not dwell on it. Do not touch memories you merely doubt: leave a log_note instead.
5. Use log_note for decisions your tool calls do not show: what you skipped and why, and anything you noticed but left alone.
6. Work in as few rounds as you can: call several tools at once when they don't depend on each other. Most checkpoints need two or three rounds.
7. When you are done, stop calling tools and reply with one or two plain sentences saying what you did. That reply goes in the log.

If nothing is worth remembering, reply saying so without calling any tool.`

// extractionLoopPrompt is the loop's ask: the one-shot extraction's prompt for the chat
// (memoryWritePromptFor), then how to do it with the tools.
func (a *Agent) extractionLoopPrompt(ctx context.Context, chat *models.Chat) string {
	return a.memoryWritePromptFor(ctx, chat) + "\n\n" + extractionLoopProcedure
}

// maxExtractionLoadedMemoryLines bounds the loaded-memory list in the loop's developer note.
const maxExtractionLoadedMemoryLines = 60

// extractionLoopDeveloperNote is what to weigh (the one-shot extraction's note: scratchpad delta,
// relay provenance) and the memories already loaded, each with the id the tools take, so the loop
// can correct one without searching for it first. now dates their ages.
func extractionLoopDeveloperNote(chatCtx *chatContext, now time.Time) string {
	var sb strings.Builder
	sb.WriteString(memoryExtractionDeveloperNote(chatCtx))
	if chatCtx == nil || len(chatCtx.liveMemories) == 0 {
		sb.WriteString("\n\nNo stored memories were loaded in this conversation segment.")
		return sb.String()
	}
	sb.WriteString("\n\nThese stored memories were loaded in this conversation segment. Do not save them again; correct or archive one by its id if the conversation shows it is wrong:\n")
	n := 0
	for _, mem := range chatCtx.liveMemories {
		if mem == nil {
			continue
		}
		if n == maxExtractionLoadedMemoryLines {
			fmt.Fprintf(&sb, "\n(%d more not listed; find_context finds them.)", len(chatCtx.liveMemories)-n)
			break
		}
		fmt.Fprintf(&sb, "\n- memory:%s (%s) %s", mem.ID, memoryScopeLabel(mem.Scope), memoryutil.FormatMemoryForContextAt(mem, now))
		n++
	}
	return sb.String()
}

// memoryScopeLabel names a stored memory's scope for the loop's list.
func memoryScopeLabel(scope string) string {
	if scope == "" {
		return "memory"
	}
	return scope
}
