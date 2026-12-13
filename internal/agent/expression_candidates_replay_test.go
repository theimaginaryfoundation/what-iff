package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func generateExpressionsCall(t *testing.T, res generateExpressionsResult) *models.ToolCall {
	t.Helper()
	b, err := json.Marshal(res)
	require.NoError(t, err)
	return &models.ToolCall{ID: uuid.New(), ToolName: agenttools.GenerateExpressionsToolSpec.Name, ToolOutput: string(b)}
}

func TestExpressionCandidateStates_SaysWhatTheUserChose(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.candidateRun(t, ExpressionCandidatesOriginAgent, []string{"happy", "in-love", "sad", "smug"})
	f.store.expressions["happy"] = ids["happy"]
	f.store.expressions["blissful"] = ids["in-love"]
	delete(f.store.files, ids["sad"])

	ready := generateExpressionsResult{Status: "ready", PersonalityID: f.person.ID.String(), PersonalityName: "Vix", JobID: j.ID.String()}
	for _, k := range []string{"happy", "in-love", "sad", "smug"} {
		ready.Candidates = append(ready.Candidates, expressionToolCandidate{CandidateID: ids[k], Expression: k})
	}
	call := generateExpressionsCall(t, ready)
	other := &models.ToolCall{ID: uuid.New(), ToolName: "list", ToolOutput: "[]"}
	msg := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginAssistant, ToolCalls: []*models.ToolCall{other, call}}
	plain := &models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginAssistant}
	turns := []*models.ChatMessage{plain, msg}

	out := withExpressionCandidateStates(context.Background(), f.store, f.chat.UserID, turns)

	got := out[1].ToolCalls[1].ToolOutput
	require.Contains(t, got, "4 expression portrait(s) for Vix")
	require.Contains(t, got, "- kept: happy, in love (as blissful)")
	require.Contains(t, got, "- discarded: sad")
	require.Contains(t, got, "- not decided yet (still on the card in the chat): smug")
	require.Contains(t, got, "don't ask them which to keep")
	require.Same(t, other, out[1].ToolCalls[0], "other calls untouched")
	require.Same(t, plain, out[0], "turns without the tool are not copied")
	require.Equal(t, string(mustJSON(t, ready)), call.ToolOutput, "the loaded history is not changed")
}

func TestExpressionCandidateStates_AllDecided(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.candidateRun(t, ExpressionCandidatesOriginAgent, []string{"happy"})
	f.store.expressions["happy"] = ids["happy"]
	call := generateExpressionsCall(t, generateExpressionsResult{Status: "ready", PersonalityID: f.person.ID.String(), JobID: j.ID.String(),
		Candidates: []expressionToolCandidate{{CandidateID: ids["happy"], Expression: "happy"}}})
	out := withExpressionCandidateStates(context.Background(), f.store, f.chat.UserID, []*models.ChatMessage{{ToolCalls: []*models.ToolCall{call}}})
	got := out[0].ToolCalls[0].ToolOutput
	require.Contains(t, got, "for the personality")
	require.Contains(t, got, "- kept: happy")
	require.NotContains(t, got, "don't ask")
}

func TestExpressionCandidateStates_PendingRuns(t *testing.T) {
	f := newExpressionToolFixture(t)
	pending := func(j *models.Job) *models.ToolCall {
		return generateExpressionsCall(t, generateExpressionsResult{Status: "pending", PersonalityID: f.person.ID.String(), PersonalityName: "Vix", JobID: j.ID.String()})
	}
	replay := func(call *models.ToolCall) string {
		out := withExpressionCandidateStates(context.Background(), f.store, f.chat.UserID, []*models.ChatMessage{{ToolCalls: []*models.ToolCall{call}}})
		return out[0].ToolCalls[0].ToolOutput
	}

	// Finished since: its candidates, as for a ready result.
	ids, done := f.candidateRun(t, ExpressionCandidatesOriginAgent, []string{"smug"})
	require.Contains(t, replay(pending(done)), "not decided yet (still on the card in the chat): smug")
	_ = ids

	running := f.store.addJob(models.JobStatusProcessing, ExpressionCandidatesProgress{Mode: ExpressionCandidatesMode})
	require.Contains(t, replay(pending(running)), "still generating")

	failed := f.store.addJob(models.JobStatusFailed, ExpressionCandidatesProgress{Mode: ExpressionCandidatesMode})
	require.Contains(t, replay(pending(failed)), "no credits were charged")
}

func TestExpressionCandidateStates_LeavesOtherResultsAlone(t *testing.T) {
	f := newExpressionToolFixture(t)
	refused := generateExpressionsCall(t, generateExpressionsResult{Status: "refused", Error: "not enough credits"})
	garbled := &models.ToolCall{ToolName: agenttools.GenerateExpressionsToolSpec.Name, ToolOutput: "{not json"}
	turns := []*models.ChatMessage{{ToolCalls: []*models.ToolCall{refused, garbled}}}
	out := withExpressionCandidateStates(context.Background(), f.store, f.chat.UserID, turns)
	require.Same(t, turns[0], out[0])

	require.Equal(t, turns, withExpressionCandidateStates(context.Background(), nil, f.chat.UserID, turns), "no lookup, no change")
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}
