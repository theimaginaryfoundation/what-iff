package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// toolFailureLimit is how many calls of one tool may fail in a turn, with no success of that tool
// in between, before the tool is switched off for the rest of the turn (what-iff#763). A model can
// otherwise retry a call that cannot work until a limit ends the turn: an Advanced run resets its
// round counter at every step, so one failing tool could run for the whole step and time limits.
const toolFailureLimit = 5

// toolFailureGuard counts each tool's failed calls since its last success in this turn, and
// withdraws a tool once that count reaches toolFailureLimit. A withdrawn tool is left out of the
// tools the next rounds send (toolRoundFilter), and a call the model makes to it anyway is refused
// without running. It lives on the turn's chatContext, so the count carries across an Advanced
// run's steps and compactions, and is owned by the agent-loop goroutine like the rest of the run.
type toolFailureGuard struct {
	// Both are nil until their first write. Reading or deleting from a nil map is safe in Go.
	streak    map[string]int
	withdrawn map[string]bool
}

// record notes one finished call of name and reports whether this call withdrew the tool.
func (g *toolFailureGuard) record(name string, failed bool) bool {
	if !failed {
		delete(g.streak, name)
		return false
	}
	if g.streak == nil {
		g.streak = map[string]int{}
	}
	g.streak[name]++
	if g.streak[name] < toolFailureLimit || g.withdrawn[name] {
		return false
	}
	if g.withdrawn == nil {
		g.withdrawn = map[string]bool{}
	}
	g.withdrawn[name] = true
	return true
}

// toolWithdrawn reports whether name was switched off for the rest of this turn.
func (c *chatContext) toolWithdrawn(name string) bool {
	return c != nil && c.toolFailures.withdrawn[name]
}

// toolRoundFilter is the predicate a round scopes its tools with (provider.ToolScoper): the tools
// loadedToolFilter hides, plus the ones withdrawn this turn. Nil when nothing is hidden.
func (c *chatContext) toolRoundFilter() func(name string) bool {
	loaded := c.loadedToolFilter()
	if c == nil || len(c.toolFailures.withdrawn) == 0 {
		return loaded
	}
	return func(name string) bool {
		return c.toolWithdrawn(name) || (loaded != nil && loaded(name))
	}
}

// withdrawnToolRefusal is the result of a call to a tool withdrawn this turn, which does not run.
func withdrawnToolRefusal(use provider.ToolUse) provider.ToolResult {
	return provider.ToolResult{
		ID: use.ID,
		Output: fmt.Sprintf("%s is switched off for the rest of this turn because it failed %d times in a row, and this call did not run. "+
			"Do not call it again this turn: carry on with the rest of the work without it, and say in your reply what you could not do.",
			use.Name, toolFailureLimit),
		IsErr: true,
	}
}

// withdrawnToolNote is added to the model-facing result of the call that withdrew a tool.
func withdrawnToolNote(name string) string {
	return fmt.Sprintf("[%s has now failed %d times in a row, so it is switched off for the rest of this turn. "+
		"Do not call it again this turn: carry on with the rest of the work without it, and say in your reply what you could not do.]",
		name, toolFailureLimit)
}

// recordToolOutcome counts a finished call toward the failure guard and returns the note to add to
// its model-facing result when the call withdrew its tool ("" otherwise).
func (a *Agent) recordToolOutcome(chatCtx *chatContext, use provider.ToolUse, r provider.ToolResult) string {
	if chatCtx == nil {
		return ""
	}
	if !chatCtx.toolFailures.record(use.Name, toolResultFailed(r.IsErr, r.Output)) {
		return ""
	}
	fields := []zap.Field{zap.String("tool_name", use.Name), zap.Int("failures_in_a_row", toolFailureLimit)}
	if chatCtx.chat != nil {
		fields = append(fields, zap.String("chat_id", chatCtx.chat.ID.String()))
	}
	a.logger.Warn("tool withdrawn for the rest of the turn after repeated failures", fields...)
	return withdrawnToolNote(use.Name)
}

// toolResultFailed reports whether a tool call failed: a result the loop marked as an error, or an
// output that reports one in a top-level "error" field, as most built-in tools do for a bad
// argument (move_files, for one, answers {"error": "..."} rather than failing the call).
func toolResultFailed(isErr bool, output string) bool {
	return isErr || toolOutputReportsError(output)
}

// toolCallFailed is toolResultFailed for a saved tool call.
func toolCallFailed(tc *models.ToolCall) bool {
	return tc != nil && toolResultFailed(strings.TrimSpace(tc.ToolError) != "", tc.ToolOutput)
}

// toolOutputReportsError reports whether output is a JSON object whose "error" field holds a
// non-empty string or an object. A null, empty or false "error" is not a failure.
func toolOutputReportsError(output string) bool {
	trimmed := strings.TrimSpace(output)
	if !strings.HasPrefix(trimmed, "{") || !strings.Contains(trimmed, `"error"`) {
		return false
	}
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal([]byte(trimmed), &body); err != nil || len(body.Error) == 0 {
		return false
	}
	var msg string
	if err := json.Unmarshal(body.Error, &msg); err == nil {
		return strings.TrimSpace(msg) != ""
	}
	return strings.HasPrefix(strings.TrimSpace(string(body.Error)), "{")
}

// stepMadeProgress reports whether any of a step's tool calls succeeded. A step whose calls all
// failed did no work, so an Advanced run counts it toward its stall guard (advancedMaxStalls).
func stepMadeProgress(calls []*models.ToolCall) bool {
	for _, tc := range calls {
		if !toolCallFailed(tc) {
			return true
		}
	}
	return false
}
