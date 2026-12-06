package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const buildGatedToolName = "build_gated_install"

// installBuildGatedTool registers an approval-required tool the way a composed build does: a
// catalog entry through tools.AdditionalFunctionToolCatalog and a gate implementation through
// extraApprovalGatedToolsForChat. It counts executions and restores both seams on cleanup.
func installBuildGatedTool(t *testing.T) *atomic.Int32 {
	t.Helper()
	var runs atomic.Int32
	prevCatalog := agenttools.AdditionalFunctionToolCatalog
	prevGated := extraApprovalGatedToolsForChat
	t.Cleanup(func() {
		agenttools.AdditionalFunctionToolCatalog = prevCatalog
		extraApprovalGatedToolsForChat = prevGated
	})
	agenttools.AdditionalFunctionToolCatalog = func() []agenttools.FunctionToolDefinition {
		var defs []agenttools.FunctionToolDefinition
		if prevCatalog != nil {
			defs = prevCatalog()
		}
		return append(defs, agenttools.FunctionToolDefinition{
			Spec:             agenttools.FunctionToolSpec{Name: buildGatedToolName, Description: "Install a thing."},
			AgentDefault:     true,
			RequiresApproval: true,
		})
	}
	extraApprovalGatedToolsForChat = func(a *Agent, chatCtx *chatContext) map[string]approvalGatedTool {
		out := map[string]approvalGatedTool{}
		if prevGated != nil {
			for k, v := range prevGated(a, chatCtx) {
				out[k] = v
			}
		}
		out[buildGatedToolName] = func(_ context.Context, input []byte) (*pendingApproval, error) {
			if string(input) == `{"bad":true}` {
				return nil, errors.New("no such listing")
			}
			return &pendingApproval{
				title:   "Install “Thing”",
				changes: []models.AgentPromptChange{{Field: "kind", Label: "Kind", After: "skill"}},
				execute: func(context.Context, approvalRecord) (string, error) {
					runs.Add(1)
					return `{"status":"installed"}`, nil
				},
			}, nil
		}
		// A build cannot replace a gate the public tree implements.
		out[agenttools.CreatePersonalityToolSpec.Name] = func(context.Context, []byte) (*pendingApproval, error) {
			t.Fatal("a build-contributed gate replaced a built-in one")
			return nil, nil
		}
		return out
	}
	return &runs
}

func TestApprovalSeam_BuildToolRunsOnlyOnceApproved(t *testing.T) {
	runs := installBuildGatedTool(t)
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), buildGatedToolName, map[string]any{"listing": "x"})

	p := nextPrompt(t, h.prompts)
	assert.Equal(t, models.AgentPromptSourceToolApproval, p.Source)
	assert.Equal(t, buildGatedToolName, p.Payload.ToolName)
	assert.Equal(t, "Install “Thing”", p.Payload.Title)
	require.Len(t, p.Payload.Changes, 1)
	assert.Equal(t, int32(0), runs.Load(), "nothing runs before the answer")

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, "installed", decode(t, o.out)["status"])
	assert.Equal(t, int32(1), runs.Load())
}

func TestApprovalSeam_DeclineRunsNothing(t *testing.T) {
	runs := installBuildGatedTool(t)
	h := newApprovalHarness(t, time.Minute)
	done := h.call(t, context.Background(), buildGatedToolName, map[string]any{"listing": "x"})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptDecline})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, "declined", decode(t, o.out)["status"])
	assert.Equal(t, int32(0), runs.Load())
}

func TestApprovalSeam_FailsClosedWithoutAHuman(t *testing.T) {
	runs := installBuildGatedTool(t)
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.promptJob = nil
	o := wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{"listing": "x"}))
	assert.ErrorIs(t, o.err, errApprovalUnavailable)
	assert.Equal(t, int32(0), runs.Load())

	disabled := map[string]bool{}
	disableApprovalToolsWithoutHuman(&chatContext{}, disabled)
	assert.True(t, disabled[buildGatedToolName], "a build's approval tool is not offered where nobody can answer")
}

func TestApprovalSeam_InvalidCallAsksNobody(t *testing.T) {
	installBuildGatedTool(t)
	h := newApprovalHarness(t, time.Minute)
	o := wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{"bad": true}))
	require.EqualError(t, o.err, "no such listing")
	select {
	case <-h.prompts.created:
		t.Fatal("an invalid call must not reach the person")
	default:
	}
}

func TestApprovalSeam_BuiltinGatesWinAndEveryApprovalToolIsGated(t *testing.T) {
	installBuildGatedTool(t)
	a := &Agent{}
	chatCtx := &chatContext{chat: &models.Chat{}}
	gated := a.approvalGatedTools(chatCtx)
	assert.Contains(t, gated, buildGatedToolName)
	for _, name := range agenttools.ApprovalRequiredToolNames() {
		assert.Contains(t, gated, name)
	}
	// The built-in create_personality gate is the one that runs (the build's would t.Fatal).
	_, err := gated[agenttools.CreatePersonalityToolSpec.Name](context.Background(), []byte(`{"name":""}`))
	require.Error(t, err)
}

func TestApprovalSeam_NilFromTheSeamLeavesTheBuiltins(t *testing.T) {
	prev := extraApprovalGatedToolsForChat
	t.Cleanup(func() { extraApprovalGatedToolsForChat = prev })
	a := &Agent{}
	want := len(a.builtinApprovalGatedTools(nil))

	extraApprovalGatedToolsForChat = nil
	assert.Len(t, a.approvalGatedTools(nil), want, "no seam installed")

	extraApprovalGatedToolsForChat = func(*Agent, *chatContext) map[string]approvalGatedTool { return nil }
	assert.Len(t, a.approvalGatedTools(nil), want, "a seam returning a nil map adds nothing and does not panic")
}
