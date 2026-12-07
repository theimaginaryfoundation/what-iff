package agent

import (
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
)

// This file exposes the checkpoint summary request to offline tooling (cmd/summarizer-eval), so an
// eval compares prompts on exactly the request a live checkpoint sends rather than on a copy of it.
// Nothing in the server calls it.

// The live context builder's defaults for what a checkpoint turn replays, so the eval slices
// history the same way and follows any change to them.
const (
	SummaryEvalHistoryPageSize    = defaultHistoryPageSize
	SummaryEvalCarryOverMaxTurns  = carryOverMaxTurns
	SummaryEvalCarryOverMaxTokens = carryOverMaxTokens
)

// CheckpointSummaryInstructions is What Iff's own checkpoint summary prompt: the one a chat's
// summary is written with when no per-chat override is installed.
func CheckpointSummaryInstructions() string {
	return checkpointConversationSummaryInstructions
}

// SummaryEvalTurn is one message of an eval conversation. Role is "user", "assistant" or "tool";
// a tool turn is a carried-forward tool result, the way a live turn sees earlier tool output.
type SummaryEvalTurn struct {
	Role string
	Text string
}

// SummaryEvalInput is the state of a chat at one checkpoint.
type SummaryEvalInput struct {
	// Instructions is the summary prompt under test; "" is CheckpointSummaryInstructions.
	Instructions string
	// PersonalityPrompt is the chat's own system prompt, appended to the base prompt.
	PersonalityPrompt string
	// ExistingSummary is the summary the previous checkpoint wrote; "" for a chat's first.
	ExistingSummary string
	// Scratchpad is the personality scratchpad the turn carried.
	Scratchpad string
	// CarryOver is the few turns from before the previous checkpoint a live turn replays.
	CarryOver []SummaryEvalTurn
	// History is the conversation since the previous checkpoint, oldest first. Its last assistant
	// turn is the reply that triggered the checkpoint.
	History []SummaryEvalTurn
}

// NewCheckpointSummaryEvalRequest builds the request a checkpoint on the context-rebuild path
// (runCheckpointClaude) sends for in: the same context layout buildHistoryContext produces (base
// and personality prompt, the existing summary, the scratchpad, carry-over, then history), the
// just-completed reply appended, and the same update prompt and limits.
func NewCheckpointSummaryEvalRequest(in SummaryEvalInput) (provider.UtilityRequest, error) {
	mc := &provider.ModelContext{}
	mc.Append(provider.SegmentKindSystemPrompt, provider.RoleDeveloper, joinSystemPrompt(baseSystemPrompt, in.PersonalityPrompt), true)
	if in.ExistingSummary != "" {
		mc.Append(provider.SegmentKindCheckpointSummary, provider.RoleDeveloper, in.ExistingSummary, true)
	}
	if in.Scratchpad != "" {
		mc.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, in.Scratchpad, true)
	}

	history := in.History
	reply := ""
	if n := len(history); n > 0 && history[n-1].Role == "assistant" {
		reply = history[n-1].Text
		history = history[:n-1]
	}
	var toolResults []string
	for _, t := range in.CarryOver {
		appendSummaryEvalTurn(mc, t, &toolResults)
	}
	for _, t := range history {
		appendSummaryEvalTurn(mc, t, &toolResults)
	}
	// A live turn appends carried-forward tool results after the history turns.
	appendPersistedToolResults(mc, toolResults)

	return buildCheckpointSummaryRequest(uuid.Nil, in.Instructions, in.ExistingSummary, checkpointSummarySource{
		ModelContext:   mc,
		AssistantReply: reply,
	})
}

func appendSummaryEvalTurn(mc *provider.ModelContext, t SummaryEvalTurn, toolResults *[]string) {
	text := strings.TrimSpace(t.Text)
	if text == "" {
		return
	}
	switch t.Role {
	case "user":
		mc.AppendHistoryTurn(provider.RoleUser, text, nil, true)
	case "assistant":
		mc.AppendHistoryTurn(provider.RoleAssistant, text, nil, true)
	case "tool":
		*toolResults = append(*toolResults, text)
	}
}
