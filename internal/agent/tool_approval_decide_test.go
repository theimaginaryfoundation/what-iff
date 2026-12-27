package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const plainToolName = "build_plain_lookup"

// installPlainTool registers a tool that needs no approval and counts its runs.
func installPlainTool(t *testing.T) *atomic.Int32 {
	t.Helper()
	var runs atomic.Int32
	prev := extraToolHandlersForChat
	t.Cleanup(func() { extraToolHandlersForChat = prev })
	extraToolHandlersForChat = func(*Agent, *models.Chat) map[string]ExtraToolHandler {
		return map[string]ExtraToolHandler{plainToolName: func(context.Context, []byte) (string, []*models.FileAttachment, error) {
			runs.Add(1)
			return "looked up", nil, nil
		}}
	}
	return &runs
}

// decideWith makes the build answer every call with decision, and records the calls.
func decideWith(t *testing.T, decision approvalDecision) *[]approvalWatch {
	t.Helper()
	calls := &[]approvalWatch{}
	setDecider(t, func(_ context.Context, _ approvalWatchTools, call approvalWatch) approvalDecision {
		*calls = append(*calls, call)
		return decision
	})
	return calls
}

func setDecider(t *testing.T, f func(context.Context, approvalWatchTools, approvalWatch) approvalDecision) {
	t.Helper()
	prev := decideToolApproval
	t.Cleanup(func() { decideToolApproval = prev })
	decideToolApproval = f
}

func askedNobody(t *testing.T, s *memPromptStore) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	assert.Empty(t, s.prompts, "nobody was asked")
}

func TestDecideApproval_DontAskSkipsTheCard(t *testing.T) {
	runs := installBuildGatedTool(t)
	calls := decideWith(t, approvalDontAsk)
	watched, ends := installApprovalWatch(t)
	h := newApprovalHarness(t, time.Minute)
	o := wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{"listing": "x"}))
	require.NoError(t, o.err)
	assert.Equal(t, "installed", decode(t, o.out)["status"])
	assert.EqualValues(t, 1, runs.Load())
	askedNobody(t, h.prompts)

	require.Len(t, *calls, 1)
	assert.Equal(t, "Install “Thing”", (*calls)[0].title)
	assert.False(t, (*calls)[0].preApproved, "the tool's own rule asks")
	require.Len(t, *watched, 1)
	assert.True(t, (*watched)[0].preApproved, "a watcher sees what was decided")
	assert.Equal(t, []approvalEnd{approvalEndPreApproved}, *ends)
}

// Where nobody can answer, a build can't let through what the tool's own rule would ask about.
func TestDecideApproval_DontAskGivesAnUnattendedRunNothing(t *testing.T) {
	runs := installBuildGatedTool(t)
	decideWith(t, approvalDontAsk)
	h := newApprovalHarness(t, time.Minute)
	h.chatCtx.promptJob = nil
	require.ErrorIs(t, wait(t, h.call(t, context.Background(), buildGatedToolName, map[string]any{})).err, errApprovalUnavailable)
	assert.Zero(t, runs.Load())

	// Also for a tool that may run unattended when the person allowed it in their settings.
	for _, allowed := range []bool{false, true} {
		ran := false
		_, err := h.a.runApprovalGated(context.Background(), h.chatCtx, agenttools.EnableConnectorsToolSpec.Name, func(context.Context, []byte) (*pendingApproval, error) {
			return &pendingApproval{preApproved: allowed, execute: func(context.Context, approvalRecord) (string, error) {
				ran = true
				return "", nil
			}}, nil
		}, nil)
		assert.Equal(t, allowed, err == nil)
		assert.Equal(t, allowed, ran)
	}
}

func TestDecideApproval_AskOverridesAPreApprovedCall(t *testing.T) {
	decideWith(t, approvalAsk)
	h := newApprovalHarness(t, time.Minute)
	var got approvalRecord
	prepare := func(context.Context, []byte) (*pendingApproval, error) {
		return &pendingApproval{title: "Add to it", preApproved: true, execute: func(_ context.Context, r approvalRecord) (string, error) {
			got = r
			return "ran", nil
		}}, nil
	}
	name := agenttools.EnableConnectorsToolSpec.Name
	done := make(chan toolOutcome, 1)
	go func() {
		out, err := h.a.runApprovalGated(context.Background(), h.chatCtx, name, prepare, nil)
		done <- toolOutcome{out, err}
	}()
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
	require.NoError(t, wait(t, done).err)
	assert.True(t, got.asked())

	h.chatCtx.promptJob = nil
	_, err := h.a.runApprovalGated(context.Background(), h.chatCtx, name, prepare, nil)
	require.ErrorIs(t, err, errApprovalUnavailable)
}

func TestDecideApproval_AskBeforeAPlainTool(t *testing.T) {
	runs := installPlainTool(t)
	calls := decideWith(t, approvalAsk)
	h := newApprovalHarness(t, time.Minute)
	args := map[string]any{"q": "tea"}

	done := h.call(t, context.Background(), plainToolName, args)
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, models.AgentPromptSourceToolApproval, p.Source)
	assert.Equal(t, models.AgentPromptPayload{
		Kind: models.AgentPromptKindApproval, Title: "Use “" + plainToolName + "”", ToolName: plainToolName,
		Changes: []models.AgentPromptChange{{Field: "input", Label: "Input", After: "{\n  \"q\": \"tea\"\n}", Long: true}},
	}, p.Payload)
	assert.Zero(t, runs.Load(), "it waits for the answer")
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept, Note: "only green"})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, "looked up\n\nThe user approved this call with a note, so take it into account: \"only green\"", o.out)
	assert.EqualValues(t, 1, runs.Load())
	require.Len(t, *calls, 1, "decided once")
	assert.True(t, (*calls)[0].preApproved, "the tool's own rule doesn't ask")

	h = newApprovalHarness(t, time.Minute)
	done = h.call(t, context.Background(), plainToolName, args)
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptDecline})
	o = wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "declined", res["status"])
	assert.Contains(t, res["instruction"], "the tool did not run")

	h = newApprovalHarness(t, time.Minute)
	h.chatCtx.promptJob = nil
	require.ErrorIs(t, wait(t, h.call(t, context.Background(), plainToolName, args)).err, errAskFirstUnavailable)
	assert.EqualValues(t, 1, runs.Load())
}

func TestDecideApproval_ToolsRuleChangesNothing(t *testing.T) {
	gated, plain := installBuildGatedTool(t), installPlainTool(t)
	calls := decideWith(t, approvalToolsRule)
	h := newApprovalHarness(t, time.Minute)
	require.NoError(t, wait(t, h.call(t, context.Background(), plainToolName, map[string]any{})).err)
	assert.EqualValues(t, 1, plain.Load())
	askedNobody(t, h.prompts)

	done := h.call(t, context.Background(), buildGatedToolName, map[string]any{})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
	require.NoError(t, wait(t, done).err)
	assert.EqualValues(t, 1, gated.Load())
	assert.Len(t, *calls, 2)
}

func TestDecideApproval_ABrokenRuleAsks(t *testing.T) {
	installPlainTool(t)
	installBuildGatedTool(t)
	for name, f := range map[string]func(context.Context, approvalWatchTools, approvalWatch) approvalDecision{
		"panics":  func(context.Context, approvalWatchTools, approvalWatch) approvalDecision { panic("boom") },
		"unknown": func(context.Context, approvalWatchTools, approvalWatch) approvalDecision { return "whatever" },
	} {
		for _, tool := range []string{plainToolName, buildGatedToolName} {
			t.Run(name+" "+tool, func(t *testing.T) {
				setDecider(t, f)
				h := newApprovalHarness(t, time.Minute)
				done := h.call(t, context.Background(), tool, map[string]any{})
				h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
				require.NoError(t, wait(t, done).err)
			})
		}
	}
}

func TestDecideApproval_NotAskedAboutCardsOrNoOps(t *testing.T) {
	calls := decideWith(t, approvalAsk)
	h := newApprovalHarness(t, time.Minute)
	_, err := h.a.runApprovalGated(context.Background(), h.chatCtx, "x", func(context.Context, []byte) (*pendingApproval, error) {
		return &pendingApproval{preApproved: true, nothingToDo: true, execute: func(context.Context, approvalRecord) (string, error) { return "", nil }}, nil
	}, nil)
	require.NoError(t, err)

	done := h.call(t, context.Background(), agenttools.AskUserToolSpec.Name, map[string]any{"questions": []map[string]any{{"question": "Which?"}}})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, models.AgentPromptSourceAgent, p.Source)
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptDecline})
	require.NoError(t, wait(t, done).err)
	assert.Empty(t, *calls)
}

// Stopping the turn ends a slow decision, whose context doesn't lead to the turn.
func TestDecideApproval_StopEndsASlowDecision(t *testing.T) {
	runs := installPlainTool(t)
	ctx, stop := context.WithCancel(context.Background())
	setDecider(t, func(ctx context.Context, _ approvalWatchTools, _ approvalWatch) approvalDecision {
		assert.Nil(t, turnChatContextFrom(ctx))
		stop()
		<-ctx.Done()
		return approvalAsk
	})
	h := newApprovalHarness(t, time.Minute)
	require.ErrorIs(t, wait(t, h.call(t, ctx, plainToolName, map[string]any{})).err, context.Canceled)
	assert.Zero(t, runs.Load())
}

func TestDecideApproval_ConnectorTool(t *testing.T) {
	var called atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := map[string]any{}
		switch req["method"] {
		case "tools/list":
			result["tools"] = []map[string]any{{"name": "send_mail", "inputSchema": map[string]any{"type": "object"}}}
		case "tools/call":
			called.Add(1)
			result["content"] = []map[string]any{{"type": "text", "text": "sent"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": result})
	}))
	defer srv.Close()

	decideWith(t, approvalAsk)
	h := newApprovalHarness(t, time.Minute)
	h.a.mcpClient = mcpclient.New(loopbackMCPHTTPClient(), nil)
	server := &models.MCPServer{ID: uuid.New(), Name: "Gmail", ServerURL: srv.URL, Status: models.MCPServerStatusActive}
	tool := "mcp__" + strings.ReplaceAll(server.ID.String(), "-", "")[:8] + "__send_mail"
	h.chatCtx.mcpServers = []*models.MCPServer{server}

	require.ErrorContains(t, wait(t, h.call(t, context.Background(), tool, map[string]any{})).err, "is not loaded")
	askedNobody(t, h.prompts)

	h.chatCtx.loadedMCPTools = map[uuid.UUID]map[string]struct{}{server.ID: {tool: {}}}
	done := h.call(t, context.Background(), tool, map[string]any{"to": "ada"})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, "Use “send_mail” from Gmail", p.Payload.Title)
	assert.Zero(t, called.Load())
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, "sent", o.out)
	assert.EqualValues(t, 1, called.Load())
}

// A tool that saved without a card doesn't claim the user approved it.
func TestDecideApproval_AnUnaskedChangeIsNotCalledApproved(t *testing.T) {
	decideWith(t, approvalDontAsk)
	h := newApprovalHarness(t, time.Minute)
	for tool, args := range map[string]map[string]any{
		agenttools.CreatePersonalityToolSpec.Name: {"name": "Bea", "system_prompt": "You are Bea."},
		agenttools.UpdatePersonalityToolSpec.Name: {"name": "Ada B."},
	} {
		o := wait(t, h.call(t, context.Background(), tool, args))
		require.NoError(t, o.err, tool)
		assert.NotContains(t, decode(t, o.out), "approved", tool)
	}
	askedNobody(t, h.prompts)
}

// A change the tool's own rule asks about, saved without a card, says so; an add that a build asked
// about says the user approved.
func TestDecideApproval_ModeAndSkillResultsSayWhetherTheUserWasAsked(t *testing.T) {
	for tool, args := range map[string][2]map[string]any{ // the change, the add
		agenttools.UpdateModeToolSpec.Name:  {{"description": "All about food."}, {"context_append": "Likes spicy food."}},
		agenttools.UpdateSkillToolSpec.Name: {{"skill": "shopping-list", "description": "Lists for shopping."}, {"skill": "shopping-list", "content_append": "Quantities first."}},
	} {
		h := newConfigurationHarness(t)
		decideWith(t, approvalDontAsk)
		o := wait(t, h.call(t, context.Background(), tool, args[0]))
		require.NoError(t, o.err, tool)
		noPrompt(t, h)
		res := decode(t, o.out)
		assert.NotContains(t, res, "approved", tool)
		assert.Equal(t, false, res["approval_required"], tool)
		assert.Contains(t, res["instruction"], "Saved without asking. ", tool)

		decideWith(t, approvalAsk)
		done := h.call(t, context.Background(), tool, args[1])
		h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
		o = wait(t, done)
		require.NoError(t, o.err, tool)
		res = decode(t, o.out)
		assert.Equal(t, true, res["approved"], tool)
		assert.NotContains(t, res["instruction"], "without asking", tool)
	}
}
