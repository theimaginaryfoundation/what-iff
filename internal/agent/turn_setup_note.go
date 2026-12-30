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

// turnSetupNoteFor builds a turn's setup note from the model of the thread's last reply, which only
// the context builder knows once it has read the history; nil when the chat does not carry one.
// baseNormsOverride is the chat's replacement for What Iff's norms (baseSystemPromptNormsForChat),
// which the caller has already resolved for the base prompt; "" means none.
func (a *Agent) turnSetupNoteFor(ctx context.Context, chatCtx *chatContext, baseNormsOverride string) func(previousModel string) string {
	if chatCtx == nil || chatCtx.chat == nil {
		return nil
	}
	if turnSetupNoteForChat != nil {
		if !turnSetupNoteForChat(ctx, a, chatCtx.chat) {
			return nil
		}
	} else if baseNormsOverride != "" {
		return nil
	}
	return func(previousModel string) string { return turnSetupNote(chatCtx, previousModel) }
}

// turnSetupNote tells the model what it is running on this turn: its model and provider, reasoning
// effort, agent loop, and whether it can see images or use tools. These change between turns of one
// thread, so the note goes at the end of the context, after everything a provider caches; it must
// never move into the cacheable prefix. It is built from what the turn sends, not from stored
// settings, so it stays true for a job on its own model or a setting the model cannot take.
// previousModel is the model of the thread's last reply ("" when unknown); the note says so when
// this turn's model differs.
func turnSetupNote(chatCtx *chatContext, previousModel string) string {
	if strings.TrimSpace(chatCtx.model) == "" {
		return ""
	}
	lines := []string{
		"Your setup for this reply (it can change between messages, so earlier replies in this thread may have come from another model or other settings):",
		"- Model: " + turnSetupModel(chatCtx) + turnSetupModelChange(chatCtx.model, previousModel),
		"- Reasoning effort: " + turnSetupReasoning(chatCtx),
		"- Agent loop: " + turnSetupLoop(chatCtx.turnSettings),
	}
	if !chatCtx.modelVisionSupport {
		lines = append(lines, "- Images: this model can't see images.")
	}
	if !chatCtx.chat.ToolsEnabled {
		lines = append(lines, "- Tools: this model can't use tools.")
	}
	lines = append(lines, "This is for your own awareness. Use it when it matters or when you're asked; don't bring it up otherwise.")
	return strings.Join(lines, "\n")
}

// turnSetupModel names the model by its API name, the one mode and job tools take, and who serves it.
func turnSetupModel(chatCtx *chatContext) string {
	name := strings.TrimSpace(chatCtx.model)
	if chatCtx.connection != nil {
		return name + " through the user's own provider connection"
	}
	if p := models.ModelProvider(chatCtx.modelProvider); p.Known() {
		return name + " from " + p.DisplayName()
	}
	return name
}

// turnSetupModelChange notes a model other than the one of the thread's last reply, so the agent
// does not take that reply's voice or mistakes for its own.
func turnSetupModelChange(model, previousModel string) string {
	model, previousModel = strings.TrimSpace(model), strings.TrimSpace(previousModel)
	if previousModel == "" || strings.EqualFold(model, previousModel) {
		return ""
	}
	return " (new; the last reply was from " + previousModel + ")"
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
		return "not set (model default)."
	}
	if support == models.ReasoningSupportToggle && chatCtx.reasoningEffort != models.ReasoningEffortOff {
		effort = "on"
	}
	source := chatCtx.turnSettings.ReasoningEffortSource
	if picked := chatCtx.turnSettings.ReasoningEffort; picked != "" && picked != chatCtx.reasoningEffort &&
		support == models.ReasoningSupportAlways {
		// Name the clamp, or "low, the user's account default" reads as if the user picked low.
		return fmt.Sprintf("%s (this model always reasons; %s is%s).", effort, picked, turnSetupSourceOr(source, " what was picked"))
	}
	return effort + turnSetupSource(source) + "."
}

// turnSetupLoop names the agent loop. An explicitly chosen Standard (say, a thread overriding an
// Advanced personality) keeps its source; Standard by default, or because the backend has no
// Advanced loop (resolveTurnSettings clears the source then), stays bare.
func turnSetupLoop(settings models.TurnSettings) string {
	if settings.Advanced() {
		return "Advanced" + turnSetupSource(settings.AgentLoopSource) + "."
	}
	return "Standard" + turnSetupSource(settings.AgentLoopSource) + "."
}

// turnSetupSource says which level a setting came from, so the agent can say where to change it.
func turnSetupSource(source models.SettingSource) string {
	if phrase := turnSetupSourceOr(source, ""); phrase != "" {
		return "," + phrase
	}
	return ""
}

// turnSetupSourceOr is turnSetupSource's phrase without the leading comma, or fallback for a source
// it does not know.
func turnSetupSourceOr(source models.SettingSource, fallback string) string {
	switch source {
	case models.SettingSourceJob:
		return " set on this job"
	case models.SettingSourceMode:
		return " set by the active mode"
	case models.SettingSourceThread:
		return " set on this thread"
	case models.SettingSourcePersonality:
		return " set on your personality"
	case models.SettingSourceAccount:
		return " the user's account default"
	}
	return fallback
}
