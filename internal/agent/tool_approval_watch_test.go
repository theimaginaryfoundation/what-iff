package agent

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// installApprovalWatch records the watched calls and their ends.
func installApprovalWatch(t *testing.T) (calls *[]approvalWatch, ends *[]approvalEnd) {
	t.Helper()
	calls, ends = &[]approvalWatch{}, &[]approvalEnd{}
	prev := watchToolApproval
	t.Cleanup(func() { watchToolApproval = prev })
	watchToolApproval = func(_ context.Context, _ approvalWatchTools, call approvalWatch) func(approvalEnd) {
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
			assert.Equal(t, approvalWatch{
				tool:   buildGatedToolName,
				input:  []byte(`{"listing":"x"}`),
				title:  "Install “Thing”",
				userID: h.chatCtx.userID,
				chatID: h.chatCtx.chat.ID,
				canAsk: true,
			}, (*calls)[0])
			assert.Equal(t, []approvalEnd{want}, *ends)
			assert.Equal(t, want == approvalEndApproved, runs.Load() == 1)
		})
	}
}

// A watcher that writes over everything it was given does not reach the turn or the call.
func TestApprovalWatch_GetsACopyOfTheTurn(t *testing.T) {
	installApprovalWatch(t)
	var got approvalWatch
	watchToolApproval = func(_ context.Context, _ approvalWatchTools, call approvalWatch) func(approvalEnd) {
		got = call
		got.input, got.followUps, got.toolReads = bytes.Clone(call.input), slices.Clone(call.followUps), slices.Clone(call.toolReads)
		call.input[0], call.followUps[0], call.toolReads[0] = 'X', "changed", toolRead{}
		return nil
	}
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.triggerMessageID, h.chatCtx.triggerText = uuid.New(), "please"
	h.chatCtx.steerNotes = []string{"and quickly"}
	h.chatCtx.toolReads = []toolRead{{tool: "fetch_url", text: "a page"}}
	h.chatCtx.connection = &ConnectionEndpoint{}
	input := []byte(`{"a":1}`)
	_, err := h.a.runApprovalGated(context.Background(), h.chatCtx, "x", func(context.Context, []byte) (*pendingApproval, error) {
		return &pendingApproval{preApproved: true, execute: func(context.Context, approvalRecord) (string, error) { return "ran", nil }}, nil
	}, input)
	require.NoError(t, err)

	assert.Equal(t, approvalWatch{
		tool: "x", input: []byte(`{"a":1}`), preApproved: true,
		userID: h.chatCtx.userID, chatID: h.chatCtx.chat.ID,
		messageID: h.chatCtx.triggerMessageID, request: "please", followUps: []string{"and quickly"},
		canAsk: true, ownConnection: true,
		toolReads: []toolRead{{tool: "fetch_url", text: "a page"}},
	}, got)
	assert.Equal(t, `{"a":1}`, string(input))
	assert.Equal(t, []string{"and quickly"}, h.chatCtx.steerNotes)
	assert.Equal(t, []toolRead{{tool: "fetch_url", text: "a page"}}, h.chatCtx.toolReads)
}

// The turn's context leads to the running turn, so the watcher gets one that only keeps the trace.
func TestApprovalWatch_ContextIsNotTheTurns(t *testing.T) {
	installBuildGatedTool(t)
	installApprovalWatch(t)
	var got context.Context
	watchToolApproval = func(ctx context.Context, _ approvalWatchTools, _ approvalWatch) func(approvalEnd) {
		got = ctx
		return nil
	}
	h := newApprovalHarness(t, time.Minute)
	span := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	ctx, cancel := context.WithCancel(trace.ContextWithSpanContext(context.Background(), span))
	done := h.call(t, ctx, buildGatedToolName, map[string]any{})
	nextPrompt(t, h.prompts)
	cancel()
	require.ErrorIs(t, wait(t, done).err, context.Canceled)

	assert.Nil(t, turnChatContextFrom(got))
	assert.Empty(t, toolUseIDFrom(got))
	assert.Equal(t, span, trace.SpanContextFromContext(got))
	assert.NoError(t, got.Err(), "it outlives the turn")
}

func TestApprovalWatchTools(t *testing.T) {
	bare := (&Agent{logger: zap.NewNop()}).approvalWatchTools(uuid.New(), uuid.New())
	assert.NotNil(t, bare.logger)
	assert.Nil(t, bare.askOpenAI, "no OpenAI provider")
	assert.Nil(t, bare.recentMessages, "no store")

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: &provider.OpenAIProvider{}}
	assert.NotNil(t, a.approvalWatchTools(uuid.New(), uuid.New()).askOpenAI)
	a.mockLLM = true
	assert.Nil(t, a.approvalWatchTools(uuid.New(), uuid.New()).askOpenAI, "a mock deployment sends nothing out")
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
	for name, watch := range map[string]func(context.Context, approvalWatchTools, approvalWatch) func(approvalEnd){
		"at the start": func(context.Context, approvalWatchTools, approvalWatch) func(approvalEnd) { panic("boom") },
		"at the end": func(context.Context, approvalWatchTools, approvalWatch) func(approvalEnd) {
			return func(approvalEnd) { panic("boom") }
		},
		"no end": func(context.Context, approvalWatchTools, approvalWatch) func(approvalEnd) { return nil },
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
