package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// turnSetupNoteForChat, when non-nil, decides per chat whether a turn carries the setup note
// (turnSetupNote). Nil leaves it to the default: every chat except one whose base prompt a
// deployment replaced (baseSystemPromptNormsForChat), since such a chat speaks as another product
// that may not want its model named.
//
// Like the prompt seams, it is set once from an overlay's init and only read after that. A test that
// sets it must not run in parallel.
var turnSetupNoteForChat func(ctx context.Context, a *Agent, chat *models.Chat) bool

// turnSetupNoteFor is the setup note for a turn, or "" when its chat does not carry one.
func (a *Agent) turnSetupNoteFor(ctx context.Context, chatCtx *chatContext) string {
	if chatCtx == nil || chatCtx.chat == nil {
		return ""
	}
	if turnSetupNoteForChat != nil {
		if !turnSetupNoteForChat(ctx, a, chatCtx.chat) {
			return ""
		}
	} else if a.chatPromptOverride(ctx, baseSystemPromptNormsForChat, chatCtx.chat) != "" {
		return ""
	}
	return turnSetupNote(chatCtx)
}

// turnSetupNote tells the model what it is running on this turn: its model and provider, reasoning
// effort, agent loop, and whether it can see images or use tools. These change between turns of one
// thread, so the note goes at the end of the context, after everything a provider caches; it must
// never move into the cacheable prefix. It is built from what the turn sends, not from stored
// settings, so it stays true for a job on its own model or a setting the model cannot take.
func turnSetupNote(chatCtx *chatContext) string {
	if strings.TrimSpace(chatCtx.model) == "" {
		return ""
	}
	lines := []string{
		"Your setup for this reply (it can change between messages, so earlier replies in this thread may have come from another model or other settings):",
		"- Model: " + turnSetupModel(chatCtx),
		"- Reasoning effort: " + turnSetupReasoning(chatCtx),
		"- Agent loop: " + turnSetupLoop(chatCtx.turnSettings),
	}
	if !chatCtx.modelVisionSupport {
		lines = append(lines, "- Images: this model can't see images.")
	}
	if !chatCtx.chat.ToolsEnabled {
		lines = append(lines, "- Tools: off for this thread.")
	}
	lines = append(lines, "This is for your own awareness. Use it when it matters or when you're asked; don't bring it up otherwise.")
	return strings.Join(lines, "\n")
}

// turnSetupModel names the model as the app shows it, with its API name and who serves it.
func turnSetupModel(chatCtx *chatContext) string {
	name, display := strings.TrimSpace(chatCtx.model), strings.TrimSpace(chatCtx.modelDisplayName)
	label := name
	if display != "" && !strings.EqualFold(display, name) {
		label = fmt.Sprintf("%s (%s)", display, name)
	}
	if chatCtx.connection != nil {
		return label + ", through the user's own provider connection"
	}
	if p := models.ModelProvider(chatCtx.modelProvider); p.Known() {
		return label + ", from " + p.DisplayName()
	}
	return label
}

func turnSetupReasoning(chatCtx *chatContext) string {
	support := chatCtx.reasoningSupport()
	if support == models.ReasoningSupportNone {
		return "this model has no reasoning setting."
	}
	// reasoningEffort is what the request carries, so an effort the model ran as another is
	// reported as what it runs at.
	effort := string(chatCtx.reasoningEffort)
	if effort == "" {
		return "not set, so the default for this model."
	}
	if support == models.ReasoningSupportToggle && chatCtx.reasoningEffort != models.ReasoningEffortOff {
		effort = "on"
	}
	return effort + turnSetupSource(chatCtx.turnSettings.ReasoningEffortSource) + "."
}

func turnSetupLoop(settings models.TurnSettings) string {
	if settings.Advanced() {
		return "Advanced" + turnSetupSource(settings.AgentLoopSource) + "."
	}
	return "Standard."
}

// turnSetupSource says which level a setting came from, so the agent can say where to change it.
func turnSetupSource(source models.SettingSource) string {
	switch source {
	case models.SettingSourceJob:
		return ", set on this job"
	case models.SettingSourceMode:
		return ", set by the active mode"
	case models.SettingSourceThread:
		return ", set on this thread"
	case models.SettingSourcePersonality:
		return ", set on your personality"
	case models.SettingSourceAccount:
		return ", the user's account default"
	}
	return ""
}
