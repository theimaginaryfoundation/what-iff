package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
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

// extractionScriptAdapter is an AgentAdapter that plays back one step per Call: tool uses, a final answer,
// or an error. Past the script it keeps asking for a tool, like a model that never stops.
type extractionScriptAdapter struct {
	steps    []extractionScriptStep
	calls    int
	appended [][]provider.ToolResult
	forced   int
}

type extractionScriptStep struct {
	uses  []provider.ToolUse
	final string
	err   error
}

func (s *extractionScriptAdapter) Call(context.Context) (*provider.GenerateResponse, []provider.ToolUse, error) {
	s.calls++
	if s.calls > len(s.steps) {
		return nil, []provider.ToolUse{{ID: "loop", Name: "log_note", Input: json.RawMessage(`{"kind":"note","text":"again"}`)}}, nil
	}
	st := s.steps[s.calls-1]
	if st.err != nil {
		return nil, nil, st.err
	}
	if len(st.uses) > 0 {
		return nil, st.uses, nil
	}
	return &provider.GenerateResponse{Text: st.final}, nil, nil
}

func (s *extractionScriptAdapter) AppendToolResults(results []provider.ToolResult) {
	s.appended = append(s.appended, results)
}

func (s *extractionScriptAdapter) ForceFinalResponse(context.Context) (*provider.GenerateResponse, error) {
	s.forced++
	return &provider.GenerateResponse{Text: "forced"}, nil
}

func (s *extractionScriptAdapter) WebSearchCompletedCount() int           { return 0 }
func (s *extractionScriptAdapter) SetTextDeltaHandler(func(delta string)) {}

func extractionUse(id, name, input string) provider.ToolUse {
	return provider.ToolUse{ID: id, Name: name, Input: json.RawMessage(input)}
}

func TestExtractionLoopConfigFrom(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	tests := []struct {
		name string
		kv   map[string]string
		want extractionLoopConfig
	}{
		{"unset leaves it to each account, at the full cap", nil, extractionLoopConfig{mode: extractionLoopPerUser, maxRounds: 10}},
		{"on forces it on", map[string]string{extractionLoopEnv: "on"}, extractionLoopConfig{mode: extractionLoopForcedOn, maxRounds: 10}},
		{"true, any case", map[string]string{extractionLoopEnv: " TRUE "}, extractionLoopConfig{mode: extractionLoopForcedOn, maxRounds: 10}},
		{"off forces it off", map[string]string{extractionLoopEnv: "off"}, extractionLoopConfig{mode: extractionLoopForcedOff, maxRounds: 10}},
		{"0 forces it off", map[string]string{extractionLoopEnv: "0"}, extractionLoopConfig{mode: extractionLoopForcedOff, maxRounds: 10}},
		{"anything else leaves it to each account", map[string]string{extractionLoopEnv: "maybe"}, extractionLoopConfig{maxRounds: 10}},
		{"lower cap", map[string]string{extractionLoopEnv: "1", extractionLoopMaxRoundsEnv: "3"}, extractionLoopConfig{mode: extractionLoopForcedOn, maxRounds: 3}},
		{"cap above the ceiling is clamped", map[string]string{extractionLoopMaxRoundsEnv: "50"}, extractionLoopConfig{maxRounds: 10}},
		{"bad cap keeps the ceiling", map[string]string{extractionLoopMaxRoundsEnv: "-2"}, extractionLoopConfig{maxRounds: 10}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, extractionLoopConfigFrom(env(tc.kv)))
		})
	}
}

func TestRunExtractionRounds_EarlyExitWhenNoToolsRequested(t *testing.T) {
	ad := &extractionScriptAdapter{steps: []extractionScriptStep{
		{uses: []provider.ToolUse{extractionUse("a", "find_context", `{"mode":"search","query":"x"}`), extractionUse("b", "log_note", `{}`)}},
		{final: "  Saved one memory.  "},
	}}
	var executed []string
	var saved []int
	res, err := runExtractionRounds(context.Background(), ad, 10,
		func(_ context.Context, round int, use provider.ToolUse) provider.ToolResult {
			executed = append(executed, use.Name)
			assert.Equal(t, 1, round)
			return provider.ToolResult{Output: "ok"}
		},
		func(round int) { saved = append(saved, round) })

	require.NoError(t, err)
	assert.Equal(t, 2, res.rounds)
	assert.Equal(t, models.ExtractionStatusDone, res.status)
	assert.Equal(t, "Saved one memory.", res.final)
	assert.Equal(t, 2, ad.calls, "no call after the model stopped asking for tools")
	assert.Equal(t, []string{"find_context", "log_note"}, executed)
	require.Len(t, ad.appended, 1)
	assert.Equal(t, "a", ad.appended[0][0].ID, "results carry their tool call's id")
	assert.Equal(t, "b", ad.appended[0][1].ID)
	assert.Equal(t, []int{1}, saved, "the log is saved after each round with tools")
}

func TestRunExtractionRounds_NothingToDoIsOneRound(t *testing.T) {
	ad := &extractionScriptAdapter{steps: []extractionScriptStep{{final: "Nothing worth remembering."}}}
	res, err := runExtractionRounds(context.Background(), ad, 10, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.rounds)
	assert.Equal(t, models.ExtractionStatusDone, res.status)
}

func TestRunExtractionRounds_StopsAtTheCapWithoutForcingAReply(t *testing.T) {
	ad := &extractionScriptAdapter{} // asks for a tool forever
	execs := 0
	res, err := runExtractionRounds(context.Background(), ad, 4,
		func(context.Context, int, provider.ToolUse) provider.ToolResult {
			execs++
			return provider.ToolResult{}
		}, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, ad.calls)
	assert.Equal(t, 4, res.rounds)
	assert.Equal(t, 4, execs)
	assert.Equal(t, models.ExtractionStatusCapped, res.status)
	assert.Zero(t, ad.forced, "the loop never forces a final reply: there is nobody to answer")
}

func TestRunExtractionRounds_DefaultCapIsTen(t *testing.T) {
	ad := &extractionScriptAdapter{}
	res, err := runExtractionRounds(context.Background(), ad, 0,
		func(context.Context, int, provider.ToolUse) provider.ToolResult { return provider.ToolResult{} }, nil)
	require.NoError(t, err)
	assert.Equal(t, maxExtractionRounds, ad.calls)
	assert.Equal(t, models.ExtractionStatusCapped, res.status)
}

func TestRunExtractionRounds_FirstCallFailureIsNoStart(t *testing.T) {
	ad := &extractionScriptAdapter{steps: []extractionScriptStep{{err: errors.New("tools not supported")}}}
	res, err := runExtractionRounds(context.Background(), ad, 10, nil, nil)
	require.ErrorIs(t, err, errExtractionLoopNoStart)
	assert.Equal(t, 0, res.rounds)
}

func TestRunExtractionRounds_LaterFailureKeepsRounds(t *testing.T) {
	ad := &extractionScriptAdapter{steps: []extractionScriptStep{
		{uses: []provider.ToolUse{extractionUse("a", "log_note", `{}`)}},
		{err: errors.New("rate limited")},
	}}
	res, err := runExtractionRounds(context.Background(), ad, 10,
		func(context.Context, int, provider.ToolUse) provider.ToolResult { return provider.ToolResult{} }, nil)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errExtractionLoopNoStart)
	assert.Equal(t, 1, res.rounds)
	assert.Equal(t, models.ExtractionStatusFailed, res.status)
}

func TestRunExtractionRounds_CancelledContextStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ad := &extractionScriptAdapter{}
	_, err := runExtractionRounds(ctx, ad, 10, nil, nil)
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, ad.calls)
}

func extractionTestChat(sandboxed bool) *chatContext {
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}
	if sandboxed {
		chat.ContextScope = sandboxScope(true)
	}
	return &chatContext{chat: chat, userID: chat.UserID}
}

func extractionToolNames(specs []tools.FunctionToolSpec) []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.Name)
	}
	sort.Strings(out)
	return out
}

// TestExtractionToolsetIsNarrow pins the extraction loop's toolset (ADR 0x058). Adding a tool here
// is a design decision: it must stay maintenance-shaped, never the scratchpad (the loop's input),
// nothing user-facing, spending or social.
func TestExtractionToolsetIsNarrow(t *testing.T) {
	a := &Agent{}
	got := extractionToolNames(a.newExtractionToolbox(extractionTestChat(false)).specs())
	assert.Equal(t, []string{"archive_memory", "create_memory", "find_context", "log_note", "update_memory"}, got)

	forbidden := []string{
		tools.UpdateScratchpadToolSpec.Name, "update_scratchpad", "scratchpad",
		"create_agent_job", "generate_image", "web_search", "send_message",
		"create_personality", "update_personality", "write_file", "save_entity",
	}
	for _, name := range forbidden {
		assert.NotContains(t, got, name)
	}
}

func TestExtractionToolset_SandboxedChatCannotTouchOwnerMemories(t *testing.T) {
	a := &Agent{}
	got := extractionToolNames(a.newExtractionToolbox(extractionTestChat(true)).specs())
	assert.Equal(t, []string{"create_memory", "find_context", "log_note"}, got)
}

func TestExtractionToolbox_RefusesScratchpadWriteAndLogsIt(t *testing.T) {
	a := &Agent{}
	box := a.newExtractionToolbox(extractionTestChat(false))
	res := box.execute(context.Background(), 2, extractionUse("x", tools.UpdateScratchpadToolSpec.Name, `{"content":"overwrite"}`))
	assert.True(t, res.IsErr)
	assert.Contains(t, res.Output, "not available during memory extraction")
	require.Len(t, box.log.Entries, 1)
	e := box.log.Entries[0]
	assert.Equal(t, 2, e.Round)
	assert.Equal(t, tools.UpdateScratchpadToolSpec.Name, e.Tool)
	assert.NotEmpty(t, e.Error)
}

func TestExtractionToolbox_CreateMemoryIsStagedNotWritten(t *testing.T) {
	a := &Agent{} // no datastore: a direct write would panic
	box := a.newExtractionToolbox(extractionTestChat(false))
	res := box.execute(context.Background(), 1, extractionUse("c", "create_memory", `{"content":" Prefers tea over coffee ","scope":"User","confidence":"HIGH"}`))
	require.False(t, res.IsErr, res.Output)
	require.Len(t, box.staged, 1)
	assert.Equal(t, models.ExtractedMemory{Content: "Prefers tea over coffee", Scope: "User", Confidence: "high"}, box.staged[0])
	require.Len(t, box.log.Entries, 1)
	assert.Equal(t, "create_memory", box.log.Entries[0].Tool)
	assert.Equal(t, "Prefers tea over coffee", box.log.Entries[0].Summary)

	bad := box.execute(context.Background(), 1, extractionUse("d", "create_memory", `{"content":"x","scope":"Everyone","confidence":"high"}`))
	assert.True(t, bad.IsErr)
	assert.Len(t, box.staged, 1, "a refused memory is not staged")
	assert.NotEmpty(t, box.log.Entries[1].Error)

	unsure := box.execute(context.Background(), 1, extractionUse("e", "create_memory", `{"content":"y","scope":"Chat","confidence":"sorta"}`))
	require.False(t, unsure.IsErr)
	assert.Equal(t, models.MemoryConfidence("medium"), box.staged[1].Confidence, "an unknown confidence reads as medium")
}

func TestExtractionToolbox_RelayThreadKeepsSpeaker(t *testing.T) {
	a := &Agent{}
	chatCtx := extractionTestChat(false)
	chatCtx.memoryProvenance = models.MemoryProvenanceExternal
	box := a.newExtractionToolbox(chatCtx)

	var create tools.FunctionToolSpec
	for _, s := range box.specs() {
		if s.Name == "create_memory" {
			create = s
		}
	}
	assert.Contains(t, create.Required, "speaker")

	res := box.execute(context.Background(), 1, extractionUse("c", "create_memory", `{"content":"Likes chess","scope":"User","confidence":"medium","speaker":"alice"}`))
	require.False(t, res.IsErr)
	assert.Equal(t, "alice", box.staged[0].Speaker)
}

func TestExtractionToolbox_LogNoteKinds(t *testing.T) {
	a := &Agent{}
	box := a.newExtractionToolbox(extractionTestChat(false))
	id := uuid.New()
	for _, in := range []string{
		`{"kind":"intent","text":"Check whether the Lisbon move is stored."}`,
		`{"kind":"skip","text":"Already stored.","memory_ids":["memory:` + id.String() + `","not-an-id"]}`,
		`{"kind":"whatever","text":"Odd contradiction left alone."}`,
	} {
		res := box.execute(context.Background(), 3, extractionUse("n", "log_note", in))
		require.False(t, res.IsErr, res.Output)
	}
	empty := box.execute(context.Background(), 3, extractionUse("n", "log_note", `{"kind":"note","text":"  "}`))
	assert.True(t, empty.IsErr)

	require.Len(t, box.log.Entries, 3)
	assert.Equal(t, models.ExtractionEntryIntent, box.log.Entries[0].Kind)
	assert.Equal(t, models.ExtractionEntrySkip, box.log.Entries[1].Kind)
	assert.Equal(t, []uuid.UUID{id}, box.log.Entries[1].MemoryIDs, "only valid ids are kept")
	assert.Equal(t, models.ExtractionEntryNote, box.log.Entries[2].Kind)
	for _, e := range box.log.Entries {
		assert.Equal(t, 3, e.Round)
	}

	long := box.execute(context.Background(), 3, extractionUse("n", "log_note", `{"kind":"note","text":"`+strings.Repeat("a", 900)+`"}`))
	require.False(t, long.IsErr)
	assert.LessOrEqual(t, len([]rune(box.log.Entries[3].Summary)), maxExtractionNoteRunes+1)
}

func TestExtractionToolbox_ApplyToLoadedMemories(t *testing.T) {
	keep, gone, fixed := uuid.New(), uuid.New(), uuid.New()
	chatCtx := extractionTestChat(false)
	chatCtx.liveMemories = []*models.Memory{
		{ID: keep, Content: "keep"},
		{ID: gone, Content: "Lives in Berlin"},
		{ID: fixed, Content: "Junior dev"},
		nil,
	}
	original := chatCtx.liveMemories[2]
	box := (&Agent{}).newExtractionToolbox(chatCtx)
	box.archived[gone] = struct{}{}
	box.updated[fixed] = "Senior dev"

	box.applyToLoadedMemories()

	require.Len(t, chatCtx.liveMemories, 2)
	assert.Equal(t, keep, chatCtx.liveMemories[0].ID)
	assert.Equal(t, "Senior dev", chatCtx.liveMemories[1].Content)
	assert.Equal(t, "Junior dev", original.Content, "the loaded memory itself is not mutated")
}

func TestExtractionLoopDeveloperNote_ListsLoadedMemoriesWithIDs(t *testing.T) {
	chatCtx := extractionTestChat(false)
	id := uuid.New()
	chatCtx.liveMemories = []*models.Memory{{ID: id, Content: "Lives in Berlin", Scope: "User"}}
	note := extractionLoopDeveloperNote(chatCtx, time.Now())
	assert.Contains(t, note, "memory:"+id.String()+" (User) Lives in Berlin")

	empty := extractionLoopDeveloperNote(extractionTestChat(false), time.Now())
	assert.Contains(t, empty, "No stored memories were loaded")
}

func TestExtractionLoopPrompt_KeepsTheOneShotGuidance(t *testing.T) {
	p := (&Agent{}).extractionLoopPrompt(context.Background(), &models.Chat{})
	assert.Contains(t, p, memoryExtractionPrompt)
	assert.Contains(t, p, memoryExtractionPostamble)
	assert.Contains(t, p, "find_context")
	assert.Contains(t, p, "stop calling tools")
}
