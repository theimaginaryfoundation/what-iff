package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// installApprovalWatch records the watched calls and their ends.
func installApprovalWatch(t *testing.T) (calls *[]approvalWatch, ends *[]approvalEnd) {
	t.Helper()
	calls, ends = &[]approvalWatch{}, &[]approvalEnd{}
	prev := watchToolApproval
	t.Cleanup(func() { watchToolApproval = prev })
	watchToolApproval = func(_ context.Context, _ *Agent, _ *chatContext, call approvalWatch) func(approvalEnd) {
		*calls = append(*calls, call)
		return func(end approvalEnd) { *ends = append(*ends, end) }
	}
	return calls, ends
}

func TestApprovalWatch_ReportsWhatThePersonDecided(t *testing.T) {
	for action, want := range map[models.AgentPromptAction]approvalEnd{
		models.AgentPromptAccept:  approvalEndApproved,
		models.AgentPromptDecline: approvalEndDeclined,
	} {
		t.Run(string(want), func(t *testing.T) {
			runs := installBuildGatedTool(t)
			calls, ends := installApprovalWatch(t)
			h := newApprovalHarness(t, time.Minute)
			done := h.call(t, context.Background(), buildGatedToolName, map[string]any{"listing": "x"})
			h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: action})
			require.NoError(t, wait(t, done).err)

			require.Len(t, *calls, 1)
			assert.Equal(t, approvalWatch{tool: buildGatedToolName, input: []byte(`{"listing":"x"}`), title: "Install “Thing”"}, (*calls)[0])
			assert.Equal(t, []approvalEnd{want}, *ends)
			assert.Equal(t, want == approvalEndApproved, runs.Load() == 1)
		})
	}
}

func TestApprovalWatch_NoAnswerAndStop(t *testing.T) {
	installBuildGatedTool(t)
	_, ends := installApprovalWatch(t)
	h := newApprovalHarness(t, 30*time.Millisecond)
	require.NoError(t, wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{})).err)
	assert.Equal(t, []approvalEnd{approvalEndNoAnswer}, *ends)

	h = newApprovalHarness(t, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := h.call(t, ctx, buildGatedToolName, map[string]any{})
	nextPrompt(t, h.prompts)
	cancel()
	require.ErrorIs(t, wait(t, done).err, context.Canceled)
	assert.Equal(t, []approvalEnd{approvalEndNoAnswer, approvalEndStopped}, *ends)
}

func TestApprovalWatch_PreApprovedCall(t *testing.T) {
	calls, ends := installApprovalWatch(t)
	h := newApprovalHarness(t, time.Minute)
	out, err := h.a.runApprovalGated(context.Background(), h.chatCtx, "x", func(context.Context, []byte) (*pendingApproval, error) {
		return &pendingApproval{preApproved: true, execute: func(context.Context, approvalRecord) (string, error) { return "ran", nil }}, nil
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, "ran", out)
	require.Len(t, *calls, 1)
	assert.True(t, (*calls)[0].preApproved)
	assert.Equal(t, []approvalEnd{approvalEndPreApproved}, *ends)
}

func TestApprovalWatch_SeesOnlyCallsThatReachThePerson(t *testing.T) {
	installBuildGatedTool(t)
	calls, _ := installApprovalWatch(t)
	h := newApprovalHarness(t, time.Minute)
	require.Error(t, wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{"bad": true})).err)
	h.chatCtx.promptJob = nil
	require.ErrorIs(t, wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{})).err, errApprovalUnavailable)
	assert.Empty(t, *calls)
}

func TestApprovalWatch_APanicChangesNothing(t *testing.T) {
	runs := installBuildGatedTool(t)
	installApprovalWatch(t)
	for name, watch := range map[string]func(context.Context, *Agent, *chatContext, approvalWatch) func(approvalEnd){
		"at the start": func(context.Context, *Agent, *chatContext, approvalWatch) func(approvalEnd) { panic("boom") },
		"at the end": func(context.Context, *Agent, *chatContext, approvalWatch) func(approvalEnd) {
			return func(approvalEnd) { panic("boom") }
		},
		"no end": func(context.Context, *Agent, *chatContext, approvalWatch) func(approvalEnd) { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			before := runs.Load()
			watchToolApproval = watch
			h := newApprovalHarness(t, time.Minute)
			done := h.call(t, context.Background(), buildGatedToolName, map[string]any{})
			h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
			o := wait(t, done)
			require.NoError(t, o.err)
			assert.Equal(t, "installed", decode(t, o.out)["status"])
			assert.Equal(t, before+1, runs.Load())
		})
	}
}

func TestRememberToolRead(t *testing.T) {
	c := &chatContext{}
	c.rememberToolRead(agenttools.ListToolSpec.Name, "text")
	assert.Empty(t, c.toolReads, "nothing is kept without a watcher")

	installApprovalWatch(t)
	for range maxToolReads + 2 {
		c.rememberToolRead("old", "text")
	}
	c.rememberToolRead("new", strings.Repeat("é", maxToolReadRunes+5))
	c.rememberToolRead("empty", "")
	require.Len(t, c.toolReads, maxToolReads)
	last := c.toolReads[maxToolReads-1]
	assert.Equal(t, "new", last.tool)
	assert.Equal(t, strings.Repeat("é", maxToolReadRunes), last.text)
}
