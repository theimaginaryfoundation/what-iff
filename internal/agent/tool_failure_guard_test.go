package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// continuingScopingAdapter is a scopingAdapter an Advanced run can drive.
type continuingScopingAdapter struct {
	scopingAdapter
	continuations []string
}

func (c *continuingScopingAdapter) ContinueWith(text string) {
	c.continuations = append(c.continuations, text)
}

func TestToolOutputReportsError(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   bool
	}{
		{`{"error":"\"x.png\" is not a file id"}`, true},
		{`  {"success":false,"error":"bad"}  `, true},
		{`{"error":{"code":404,"message":"not found"}}`, true},
		{`{"error":""}`, false},
		{`{"error":null}`, false},
		{`{"error":false}`, false},
		{`{"success":true,"moved":2}`, false},
		{`the word "error" in plain text`, false},
		{`{"error": "unterminated`, false},
		{``, false},
	} {
		assert.Equal(t, tc.want, toolOutputReportsError(tc.output), tc.output)
	}
}

func TestToolFailureGuard_ASuccessResetsTheCount(t *testing.T) {
	var g toolFailureGuard
	for i := 0; i < toolFailureLimit-1; i++ {
		assert.False(t, g.record("move_files", true))
	}
	assert.False(t, g.record("move_files", false), "a success resets the count")
	for i := 0; i < toolFailureLimit-1; i++ {
		assert.False(t, g.record("move_files", true))
	}
	assert.False(t, g.record("list", true), "other tools keep their own count")
	assert.True(t, g.record("move_files", true), "the limit-th failure in a row withdraws the tool")
	assert.False(t, g.record("move_files", true), "it is withdrawn once")
	assert.True(t, g.withdrawn["move_files"])
	assert.False(t, g.withdrawn["list"])
}

// A model that keeps making a call that cannot work (what-iff#763: move_files with made-up ids)
// has the tool switched off: the call that reaches the limit tells it so, later rounds no longer
// offer the tool, and a call to it anyway is refused without running.
func TestHandleAgentLoop_WithdrawsAToolThatKeepsFailing(t *testing.T) {
	t.Parallel()

	raw, _ := json.Marshal(map[string]any{"ids": []string{"expression-portrait"}})
	adapter := &scopingAdapter{
		probe: []string{"unknown_tool", "other_tool"},
		scriptedAdapter: scriptedAdapter{callFn: func(step int) (*provider.GenerateResponse, []provider.ToolUse, error) {
			if step <= toolFailureLimit {
				return nil, []provider.ToolUse{{ID: fmt.Sprintf("u%d", step), Name: "unknown_tool", Input: raw}}, nil
			}
			return &provider.GenerateResponse{Text: "done without it"}, nil, nil
		}},
	}
	chatCtx := &chatContext{}
	a := &Agent{logger: zap.NewNop()}

	result, toolCalls, _, err := a.handleAgentLoop(context.Background(), chatCtx, adapter)
	require.NoError(t, err)
	assert.Equal(t, "done without it", result.Text)
	require.Len(t, toolCalls, toolFailureLimit+1)
	require.Len(t, adapter.appendedBatches, toolFailureLimit+1)

	last := adapter.appendedBatches[toolFailureLimit-1][0]
	assert.Contains(t, last.Output, "switched off for the rest of this turn", "the call that reaches the limit says so")
	assert.NotContains(t, toolCalls[toolFailureLimit-1].ToolError, "switched off", "the saved call keeps the tool's own error")

	refused := adapter.appendedBatches[toolFailureLimit][0]
	assert.True(t, refused.IsErr)
	assert.Contains(t, refused.Output, "this call did not run")
	assert.Contains(t, toolCalls[toolFailureLimit].ToolError, "did not run", "the person sees the refusal too")

	// Rounds are scoped only once a tool is withdrawn (this context is not load-gated): the round
	// of the refused call and the final one.
	require.Len(t, adapter.hidden, 2)
	for _, round := range adapter.hidden {
		assert.Equal(t, map[string]bool{"unknown_tool": true, "other_tool": false}, round)
	}
}

// An Advanced step whose calls all failed is not progress: two such steps in a row end the run as
// stalled, with a final answer, instead of running to the step limit (what-iff#763).
func TestAdvancedLoop_StepsOfOnlyFailedCallsEndAsStalled(t *testing.T) {
	adapter := &continuingScopingAdapter{scopingAdapter: scopingAdapter{scriptedAdapter: scriptedAdapter{
		callFn: func(step int) (*provider.GenerateResponse, []provider.ToolUse, error) {
			return nil, []provider.ToolUse{unknownUse(fmt.Sprintf("u%d", step))}, nil
		},
	}}}
	a := &Agent{logger: zap.NewNop()}

	result, toolCalls, _, run, err := a.handleAdvancedLoop(context.Background(), advancedTestChatCtx(), adapter, testAdvancedHooks(newAdvancedTranscript(nil, nil)))
	require.NoError(t, err)
	assert.Equal(t, models.AgentRunEndStalled, run.EndReason)
	assert.Len(t, toolCalls, advancedMaxStalls*maxToolCallRounds, "the step limit (10) is never reached")
	assert.Equal(t, 1, adapter.forceFinalCalled, "the pending results get one forced final answer")
	assert.Equal(t, "forced-final", result.Text)
}

// A capped step with a call that worked is still progress.
func TestAdvancedLoop_CappedStepWithASuccessIsProgress(t *testing.T) {
	adapter := &continuingScopingAdapter{scopingAdapter: scopingAdapter{scriptedAdapter: scriptedAdapter{
		callFn: func(step int) (*provider.GenerateResponse, []provider.ToolUse, error) {
			switch {
			case step%maxToolCallRounds == 0 && step < 3*maxToolCallRounds:
				// One plan update per step: it succeeds, so each capped step did some work.
				raw, _ := json.Marshal(map[string]any{"items": []models.PlanItem{{Content: fmt.Sprintf("s%d", step), Status: models.PlanItemInProgress}}})
				return nil, []provider.ToolUse{{ID: fmt.Sprintf("p%d", step), Name: "update_plan", Input: raw}}, nil
			case step < 3*maxToolCallRounds:
				return nil, []provider.ToolUse{unknownUse(fmt.Sprintf("u%d", step))}, nil
			default:
				return &provider.GenerateResponse{Text: "stopping here"}, nil, nil
			}
		},
	}}}
	a := &Agent{logger: zap.NewNop()}

	_, toolCalls, _, _, err := a.handleAdvancedLoop(context.Background(), advancedTestChatCtx(), adapter, testAdvancedHooks(newAdvancedTranscript(nil, nil)))
	require.NoError(t, err)
	assert.Greater(t, len(toolCalls), advancedMaxStalls*maxToolCallRounds, "steps with a successful call keep the run going")
}
