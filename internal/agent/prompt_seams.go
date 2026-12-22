package agent

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Per-chat prompt overrides. Each is a func var that is nil in this repository, so every chat gets
// What Iff's own prompt. A build that serves another app's users under that app's own voice sets
// them from an init() in a file composed into this package, the same pattern as
// external_tools_seam.go, and answers per chat. An empty answer (after trimming) also means
// "What Iff's own", so an override only has to answer for the chats it cares about.
//
// The resolved value is used exactly where the constant was: the overrides change text, never where
// it goes or what else is sent.

// baseSystemPromptNormsForChat, when non-nil, replaces What Iff's norms (baseSystemPromptNorms) in
// the base prompt of a chat turn and of a sub-agent the turn starts. The mechanics
// (baseSystemPromptMechanics) are always kept after it.
var baseSystemPromptNormsForChat func(ctx context.Context, a *Agent, chat *models.Chat) string

// checkpointSummaryInstructionsForChat, when non-nil, replaces checkpointConversationSummaryInstructions
// wherever a chat's summary is written: when the chat is compacted at a checkpoint, and when an
// imported or remote-synced thread is rehydrated (thread_rehydration.go), so a catch-up that folds
// new messages into a summary the chat's checkpoints wrote keeps writing it the same way. In
// rehydration it is the final summary's instructions; the section summaries of a long transcript's
// map step keep rehydrationChunkInstructions.
var checkpointSummaryInstructionsForChat func(ctx context.Context, a *Agent, chat *models.Chat) string

// scratchpadUpdatePromptForChat, when non-nil, replaces the app's scratchpadUpdatePrompt as the
// default for a chat whose personality has no ScratchpadUpdatePrompt of its own. The personality's
// own prompt still wins, and the first scratchpad (scratchpadInitialPrompt) is unchanged, exactly
// as for a personality's own prompt.
var scratchpadUpdatePromptForChat func(ctx context.Context, a *Agent, chat *models.Chat) string

// memoryExtractionPromptForChat, when non-nil, replaces the guidance part of the checkpoint memory
// extraction prompt (memoryExtractionPrompt: what is worth remembering and how to phrase it) for a
// chat, in both the one-shot extraction and the extraction loop. memoryExtractionPostamble is always
// kept after it: it carries the scope and confidence definitions the extraction schema's fields
// take, the scratchpad delta rule, and the "return an empty list" ending the loop's procedure
// rewrites into tool calls, so an override changes what is remembered, never how it is returned.
// Memory extraction from an imported thread (importMemoryExtractionInstructions) is unchanged.
var memoryExtractionPromptForChat func(ctx context.Context, a *Agent, chat *models.Chat) string

// elapsedNoteForChat, when non-nil, decides per chat whether user messages' [sys:…] stamps carry
// the elapsed-time note (withElapsedNote: "2 days since the last message"). Nil, or true, keeps it;
// false leaves the stamps without it, for a chat whose time is not wall-clock time (a story
// roleplay, where the note could push the model to skip time in the story). The answer covers the
// whole turn, history included, so a chat renders consistently either way. Unlike the overrides
// above it decides whether, not what text.
var elapsedNoteForChat func(ctx context.Context, a *Agent, chat *models.Chat) bool

// elapsedNotesFor reports whether a chat's turns carry the elapsed-time note (elapsedNoteForChat).
func (a *Agent) elapsedNotesFor(ctx context.Context, chat *models.Chat) bool {
	if elapsedNoteForChat == nil || chat == nil {
		return true
	}
	return elapsedNoteForChat(ctx, a, chat)
}

// composeBaseSystemPrompt is the base prompt with norms in place of What Iff's: the norms, the
// separator, then the mechanics. Empty norms give baseSystemPrompt itself.
func composeBaseSystemPrompt(norms string) string {
	norms = strings.TrimSpace(norms)
	if norms == "" {
		return baseSystemPrompt
	}
	return norms + baseSystemPromptSeparator + baseSystemPromptMechanics
}

// chatPromptOverride asks one of the seams above, treating nil, a nil chat and a blank answer alike
// as "no override".
func (a *Agent) chatPromptOverride(ctx context.Context, seam func(context.Context, *Agent, *models.Chat) string, chat *models.Chat) string {
	if seam == nil || chat == nil {
		return ""
	}
	return strings.TrimSpace(seam(ctx, a, chat))
}

// baseSystemPromptForChat is the base prompt a chat's turns and sub-agents start with.
func (a *Agent) baseSystemPromptForChat(ctx context.Context, chat *models.Chat) string {
	return composeBaseSystemPrompt(a.chatPromptOverride(ctx, baseSystemPromptNormsForChat, chat))
}

// checkpointSummaryInstructionsFor is the instructions a chat's checkpoint summary is written with.
func (a *Agent) checkpointSummaryInstructionsFor(ctx context.Context, chat *models.Chat) string {
	if s := a.chatPromptOverride(ctx, checkpointSummaryInstructionsForChat, chat); s != "" {
		return s
	}
	return checkpointConversationSummaryInstructions
}

// checkpointSummaryInstructionsForChatID is checkpointSummaryInstructionsFor for a caller that holds
// only the chat's ID (thread rehydration). The chat is loaded only when an override is installed, so
// without one this costs nothing; an error is the datastore's (datastore.ErrChatNotFound when the
// chat is gone).
func (a *Agent) checkpointSummaryInstructionsForChatID(ctx context.Context, userID, chatID uuid.UUID) (string, error) {
	if checkpointSummaryInstructionsForChat == nil {
		return checkpointConversationSummaryInstructions, nil
	}
	chat, err := a.ds.GetChat(ctx, userID, chatID)
	if err != nil {
		return "", err
	}
	return a.checkpointSummaryInstructionsFor(ctx, chat), nil
}

// defaultScratchpadUpdatePromptFor is the scratchpad update prompt for a chat whose personality has
// none of its own.
func (a *Agent) defaultScratchpadUpdatePromptFor(ctx context.Context, chat *models.Chat) string {
	if s := a.chatPromptOverride(ctx, scratchpadUpdatePromptForChat, chat); s != "" {
		return s
	}
	return scratchpadUpdatePrompt
}

// memoryWritePromptFor is the memory extraction prompt a chat's checkpoint asks with: the
// override's guidance, or What Iff's, then the postamble.
func (a *Agent) memoryWritePromptFor(ctx context.Context, chat *models.Chat) string {
	return composeMemoryWritePrompt(a.chatPromptOverride(ctx, memoryExtractionPromptForChat, chat))
}
