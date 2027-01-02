package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// evalComparable is a Responses body without what differs between an eval and a live call by design:
// the account's safety id, the model and the deployment's reasoning setting.
func evalComparable(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	for _, k := range []string{"safety_identifier", "model", "reasoning"} {
		delete(m, k)
	}
	return m
}

func evalRequestBody(t *testing.T, req provider.UtilityRequest, specs []tools.FunctionToolSpec) map[string]any {
	t.Helper()
	params := provider.UtilityResponsesParams("eval", req)
	if specs != nil {
		params = UtilityToolEvalParams("eval", req, specs)
	}
	b, err := json.Marshal(params)
	require.NoError(t, err)
	return evalComparable(t, b)
}

func evalTestInput(chained bool) ExtractionEvalInput {
	now := time.Now().UTC().Truncate(time.Second)
	return ExtractionEvalInput{
		ScratchpadEvalInput: ScratchpadEvalInput{EvalConversation: EvalConversation{
			PersonalityPrompt: "You are Ada.",
			ExistingSummary:   "They met last week.",
			Scratchpad:        "# User\n- drinks tea",
			History: []EvalTurn{
				{Role: "user", Text: "I moved to Lisbon.", SentAt: now.Add(-2 * time.Hour)},
				{Role: "assistant", Text: "How is it?"},
				{Role: "user", Text: "Sunny.", SentAt: now.Add(-time.Hour)},
				{Role: "assistant", Text: "Lovely."},
			},
			Memories: []*models.Memory{{
				ID: uuid.New(), Content: "Lives in Berlin", Scope: "User", Status: models.MemoryStatusActive,
				Type: models.MemoryTypeContext, Confidence: models.DefaultMemoryConfidence, CreatedAt: now.Add(-50 * 24 * time.Hour),
			}},
			Now:     now,
			Chained: chained,
		}},
		NewScratchpad: "CHECKPOINT-TEXT", // what extractionLoopServer answers a scratchpad call with
	}
}

// runEvalCheckpoint runs a live checkpoint for in and returns the bodies it sent, in order.
func runEvalCheckpoint(t *testing.T, in ExtractionEvalInput) []map[string]any {
	t.Helper()
	a, ds, client, userID, chat := newSkillsAgentFixture(t)
	require.NoError(t, client.UserPreference.Create().SetUserID(userID).Exec(context.Background()))
	ctx := withTestUtilityModels(context.Background())
	withPersonality(t, ds, client, userID, chat)
	require.NoError(t, client.Personality.UpdateOneID(chat.PersonalityID).SetScratchpad(in.Scratchpad).Exec(ctx))
	chat.SystemPrompt, chat.Scratchpad = in.PersonalityPrompt, in.Scratchpad

	srv := &extractionLoopServer{}
	a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.start(t, func(int) (int, string) {
		return http.StatusOK, responseTextJSONBody("resp_loop", "Nothing to change.")
	}).URL)

	mc, reply := in.modelContext()
	userMsg, err := ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: "Sunny.", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	stored := "resp_turn"
	agentMsg, err := ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: reply, Origin: models.MessageOriginAssistant, ResponseID: &stored})
	require.NoError(t, err)
	agentMsg.ResponseID = &stored

	chatCtx := &chatContext{chat: chat, memories: in.memoryLines(), liveMemories: in.Memories}
	chat.CheckpointSummary = in.ExistingSummary
	if in.Chained {
		a.runCheckpointOpenAI(ctx, userID, userMsg, agentMsg, chatCtx, 1, mc, "test")
	} else {
		a.runCheckpointClaude(ctx, userID, userMsg, agentMsg, chatCtx, 1, mc, "test")
	}
	var bodies []map[string]any
	for _, b := range srv.bodies {
		bodies = append(bodies, evalComparable(t, []byte(b)))
	}
	return bodies
}

// The eval's checkpoint requests are byte for byte what a live checkpoint on the context-rebuild
// path sends for the same chat.
func TestPromptEvalRequests_MatchARebuiltCheckpoint(t *testing.T) {
	withExtractionLoopConfig(t, extractionLoopConfig{maxRounds: 10})
	in := evalTestInput(false)
	bodies := runEvalCheckpoint(t, in)
	require.Len(t, bodies, 3)

	scratchpad, err := NewScratchpadUpdateEvalRequest(in.ScratchpadEvalInput)
	require.NoError(t, err)
	assert.Equal(t, bodies[0], evalRequestBody(t, scratchpad, nil), "scratchpad")
	extraction, err := NewMemoryExtractionEvalRequest(in)
	require.NoError(t, err)
	assert.Equal(t, bodies[1], evalRequestBody(t, extraction, nil), "memory extraction")
	summary, err := NewCheckpointSummaryEvalRequest(SummaryEvalInput{EvalConversation: in.EvalConversation})
	require.NoError(t, err)
	assert.Equal(t, bodies[2], evalRequestBody(t, summary, nil), "checkpoint summary")
}

// The extraction loop's first call and its tools are the live loop's.
func TestPromptEvalRequests_MatchTheExtractionLoop(t *testing.T) {
	withExtractionLoop(t, 10)
	in := evalTestInput(false)
	bodies := runEvalCheckpoint(t, in)
	req, specs, err := NewExtractionLoopEvalRequest(in)
	require.NoError(t, err)
	want := evalRequestBody(t, req, specs)
	require.GreaterOrEqual(t, len(bodies), 2)
	assert.Equal(t, bodies[1], want)
}

// On the chained path the live call continues a stored response the eval replaces with the
// conversation itself; everything the call adds to it is the same.
func TestPromptEvalRequests_MatchAChainedCheckpoint(t *testing.T) {
	withExtractionLoopConfig(t, extractionLoopConfig{maxRounds: 10})
	in := evalTestInput(true)
	bodies := runEvalCheckpoint(t, in)
	require.Len(t, bodies, 3)

	scratchpad, err := NewScratchpadUpdateEvalRequest(in.ScratchpadEvalInput)
	require.NoError(t, err)
	extraction, err := NewMemoryExtractionEvalRequest(in)
	require.NoError(t, err)
	for i, req := range []provider.UtilityRequest{scratchpad, extraction} {
		live, eval := bodies[i], evalRequestBody(t, req, nil)
		assert.NotEmpty(t, live["previous_response_id"])
		added := live["input"].([]any)
		all := eval["input"].([]any)
		require.Greater(t, len(all), len(added))
		assert.Equal(t, added, all[len(all)-len(added):])
		assert.Equal(t, "You are Ada.", eval["instructions"])
		delete(live, "previous_response_id")
		delete(live, "input")
		delete(eval, "input")
		assert.Equal(t, live, eval)
	}
	// What the scratchpad step leaves in the stored conversation, the extraction sees.
	b, err := json.Marshal(evalRequestBody(t, extraction, nil)["input"])
	require.NoError(t, err)
	assert.Contains(t, string(b), "CHECKPOINT-TEXT")
}

func TestPromptEvalRequests_ChainedNeedsAPersonality(t *testing.T) {
	in := evalTestInput(true)
	in.PersonalityPrompt = ""
	_, err := NewScratchpadUpdateEvalRequest(in.ScratchpadEvalInput)
	assert.ErrorIs(t, err, errChainedEvalPersonality)
	_, err = NewMemoryExtractionEvalRequest(in)
	assert.ErrorIs(t, err, errChainedEvalPersonality)
	_, _, err = NewExtractionLoopEvalRequest(in)
	assert.ErrorIs(t, err, errChainedEvalPersonality)
}

// A relay thread's extraction carries the external-speakers note and schema.
func TestPromptEvalRequests_RelayThread(t *testing.T) {
	in := evalTestInput(false)
	in.RelayPlatform = "Discord"
	req, err := NewMemoryExtractionEvalRequest(in)
	require.NoError(t, err)
	b, err := json.Marshal(evalRequestBody(t, req, nil))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"speaker"`)
	assert.Contains(t, string(b), "Discord")
}

// The rest are the live builders' own requests with no account.
func TestPromptEvalRequests_Standalone(t *testing.T) {
	stored := uuid.New()
	merge := NewMemoryMergeEvalRequest("You are Ada.", []MergeEvalCandidate{{Content: "Has a cat", Scope: "User"}, {Content: "Has a cat, Miso", Scope: "User", ID: stored}})
	assert.Equal(t, "You are Ada.", merge.Instructions)
	assert.Contains(t, merge.Input, stored.String())

	turns := []EvalTurn{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}}
	for name, req := range map[string]provider.UtilityRequest{
		"merge":      merge,
		"query":      NewMemoryQueryEvalRequest("what's my dog called?"),
		"plan":       NewRetrievalPlanEvalRequest("what's my dog called?"),
		"name":       NewChatNameEvalRequest("hello"),
		"distill":    NewRecallDistillEvalRequest("q", "m"),
		"expression": NewExpressionPickEvalRequest(EvalConversation{History: turns}, []models.PersonalityExpression{{ExpressionKey: "happy"}}),
		"chunk":      NewRehydrationChunkEvalRequest(turns),
		"import":     NewImportMemoryEvalRequest(turns),
		"compress":   NewScratchpadSummarizeEvalRequest(strings.Repeat("note\n", 50)),
	} {
		assert.NoError(t, req.Validate(), name)
		assert.Positive(t, req.MaxOutputTokens, name)
	}
}
