package agent

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestToolContextPolicyFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		toolName     string
		persist      bool
		ttlTurns     int
		staleWarning bool
	}{
		{"subagent persists forever", tools.RunSubagentToolSpec.Name, true, noTTL, false},
		{"image gen persists forever", tools.GenerateImageToolSpec.Name, true, noTTL, false},
		{"find_context persists forever", tools.RecallToolSpec.Name, true, noTTL, false},
		{"web search has TTL", tools.ToolNameWebSearch, true, webSearchTTLTurns, false},
		{"fetched page shares the web search TTL", tools.ToolNameFetchPage, true, webSearchTTLTurns, false},
		{"create_memory dropped", tools.CreateMemoryToolSpec.Name, false, 0, false},
		{"update_scratchpad dropped", tools.UpdateScratchpadToolSpec.Name, false, 0, false},
		{"agent_file_write ack persists", tools.AgentFileWriteToolSpec.Name, true, noTTL, false},
		{"diagram results expire like file reads", tools.DiagramToolSpec.Name, true, agentStoreReadTTLTurns, false},
		{"entity_write dropped", tools.EntityWriteToolSpec.Name, false, 0, false},
		{"load_skill dropped: the skills segment carries the body", tools.LoadSkillToolSpec.Name, false, 0, false},
		{"unload_skill dropped", tools.UnloadSkillToolSpec.Name, false, 0, false},
		{"auto memory enrichment dropped", memoryEnrichmentToolCallName, false, 0, false},
		{"auto context enrichment (extended) dropped", contextEnrichmentToolCallName, false, 0, false},
		{"mcp tickets short TTL + stale", "mcp__jira__get_ticket", true, mcpMessagesTTLTurns, true},
		{"mcp messages short TTL + stale", "mcp__slack__list_messages", true, mcpMessagesTTLTurns, true},
		{"mcp file read longer TTL", "mcp__github__read_file", true, mcpFileReadTTLTurns, false},
		{"mcp live metrics dropped", "mcp__datadog__get_metrics", false, 0, false},
		{"post_to_discord ack persists (replayed in the past tense)", discordPostToolName, true, noTTL, false},
		{"post_to_slack ack persists (replayed in the past tense)", slackPostToolName, true, noTTL, false},
		{"post_to_buzz ack persists (replayed in the past tense)", buzzPostToolName, true, noTTL, false},
		{"unknown tool persists forever", "some_future_tool", true, noTTL, false},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := toolContextPolicyFor(tc.toolName)
			require.Equal(t, tc.persist, got.persist, "persist")
			require.Equal(t, tc.ttlTurns, got.ttlTurns, "ttlTurns")
			require.Equal(t, tc.staleWarning, got.staleWarning, "staleWarning")
		})
	}
}

func assistantWithTools(calls ...*models.ToolCall) *models.ChatMessage {
	return &models.ChatMessage{
		ID:        uuid.New(),
		Origin:    models.MessageOriginAssistant,
		ToolCalls: calls,
	}
}

func TestSelectPersistedToolResults_TTLEviction(t *testing.T) {
	t.Parallel()

	// web_search has a 5-turn TTL. Oldest turn (age 7) must be evicted; newest kept.
	turns := make([]*models.ChatMessage, 0, 7)
	for i := 0; i < 7; i++ {
		turns = append(turns, assistantWithTools(&models.ToolCall{
			ToolName:   tools.ToolNameWebSearch,
			ToolOutput: "search result " + string(rune('A'+i)),
		}))
	}
	got := selectPersistedToolResults(turns)

	joined := strings.Join(got, "\n")
	// Newest 5 turns are ages 1-5 (kept); ages 6 and 7 (results A, B) evicted.
	require.NotContains(t, joined, "search result A")
	require.NotContains(t, joined, "search result B")
	require.Contains(t, joined, "search result C")
	require.Contains(t, joined, "search result G")
}

func TestSelectPersistedToolResults_SkipsEmptyAndErrors(t *testing.T) {
	t.Parallel()

	turns := []*models.ChatMessage{
		assistantWithTools(&models.ToolCall{ToolName: tools.RecallToolSpec.Name, ToolError: "boom"}),
		assistantWithTools(&models.ToolCall{ToolName: tools.RecallToolSpec.Name, ToolOutput: "   "}),
		assistantWithTools(&models.ToolCall{ToolName: tools.RecallToolSpec.Name, ToolOutput: "real content"}),
	}
	got := selectPersistedToolResults(turns)
	require.Len(t, got, 1)
	require.Contains(t, got[0], "real content")
}

func TestSelectPersistedToolResults_ExcludesAutoMemoryAndWrites(t *testing.T) {
	t.Parallel()

	turns := []*models.ChatMessage{
		assistantWithTools(&models.ToolCall{ToolName: memoryEnrichmentToolCallName, ToolOutput: "Retrieved memories: x"}),
		assistantWithTools(&models.ToolCall{ToolName: tools.CreateMemoryToolSpec.Name, ToolOutput: "memory created"}),
		assistantWithTools(&models.ToolCall{ToolName: tools.RunSubagentToolSpec.Name, ToolOutput: "subagent said hi"}),
	}
	got := selectPersistedToolResults(turns)
	require.Len(t, got, 1)
	require.Contains(t, got[0], "subagent said hi")
}

func TestSelectPersistedToolResults_StaleWarning(t *testing.T) {
	t.Parallel()

	turns := []*models.ChatMessage{
		assistantWithTools(&models.ToolCall{ToolName: "mcp__tracker__get_ticket", ToolOutput: "ISSUE-171 open"}),
	}
	got := selectPersistedToolResults(turns)
	require.Len(t, got, 1)
	require.Contains(t, got[0], "may be stale")
	require.Contains(t, got[0], "ISSUE-171 open")
}

func TestSelectPersistedToolResults_BudgetEvictsOldestFirst(t *testing.T) {
	t.Parallel()

	big := strings.Repeat("x", maxToolResultChars) // each result ~maxToolResultChars after truncation
	// Enough turns to blow past the total budget; subagent output persists with no TTL.
	n := (maxToolResultTotalChars / maxToolResultChars) + 3
	turns := make([]*models.ChatMessage, 0, n)
	for i := 0; i < n; i++ {
		turns = append(turns, assistantWithTools(&models.ToolCall{
			ToolName:   tools.RunSubagentToolSpec.Name,
			ToolOutput: string(rune('A'+i)) + big,
		}))
	}
	got := selectPersistedToolResults(turns)

	joined := strings.Join(got, "\n")
	// The newest result must survive; the oldest must be evicted by the budget.
	require.Contains(t, joined, string(rune('A'+n-1)))
	require.NotContains(t, joined, "A"+strings.Repeat("x", 8)) // oldest ("A"+big) dropped
	// Results are returned oldest→newest.
	require.Greater(t, len(got), 0)
}

func TestSelectPersistedToolResults_TruncatesLargeOutput(t *testing.T) {
	t.Parallel()

	turns := []*models.ChatMessage{
		assistantWithTools(&models.ToolCall{
			ToolName:   tools.RecallToolSpec.Name,
			ToolOutput: strings.Repeat("y", maxToolResultChars+500),
		}),
	}
	got := selectPersistedToolResults(turns)
	require.Len(t, got, 1)
	require.Contains(t, got[0], toolResultTruncatedNote)
}

func TestSelectPersistedToolResults_CutsBetweenCharacters(t *testing.T) {
	t.Parallel()
	got := selectPersistedToolResults([]*models.ChatMessage{assistantWithTools(&models.ToolCall{
		ToolName:   tools.RecallToolSpec.Name,
		ToolOutput: strings.Repeat("界", maxToolResultChars),
	})})
	require.Len(t, got, 1)
	require.Contains(t, got[0], toolResultTruncatedNote)
	require.True(t, utf8.ValidString(got[0]))
}

func TestBuildAttachmentContextHint_ImagesAndDocs(t *testing.T) {
	t.Parallel()

	desc := "quarterly numbers"
	atts := []*models.FileAttachment{
		{Name: "shot.png", FileType: "image/png"},
		{Name: "report.pdf", FileType: "application/pdf", Description: &desc},
	}
	hint := buildAttachmentContextHint(atts)

	require.Contains(t, hint, "shot.png")
	require.Contains(t, hint, "[image]")
	require.Contains(t, hint, "report.pdf")
	require.Contains(t, hint, "[document]")
	require.Contains(t, hint, "quarterly numbers")
	require.Contains(t, hint, "find_context")
	require.Contains(t, hint, "visible to you inline")
}

func TestBuildAttachmentContextHint_ImagesOnlyNoDocGuidance(t *testing.T) {
	t.Parallel()

	atts := []*models.FileAttachment{{Name: "a.png", FileType: "image/png"}}
	hint := buildAttachmentContextHint(atts)
	require.Contains(t, hint, "a.png")
	require.NotContains(t, hint, "find_context")
}

func TestBuildAttachmentContextHint_Empty(t *testing.T) {
	t.Parallel()
	require.Equal(t, "", buildAttachmentContextHint(nil))
	require.Equal(t, "", buildAttachmentContextHint([]*models.FileAttachment{nil}))
}

func TestSanitizePersistedWebSearchOutput_StripsEncryptedFields(t *testing.T) {
	t.Parallel()
	raw := "Queries: weather\n" +
		`{"encrypted_content":"enc_abc"}` + "\n" +
		"Results:\n- Weather (https://example.com/w)\n" +
		"Citations:\n- Weather (https://example.com/w)"
	got := sanitizePersistedWebSearchOutput(raw)
	require.NotContains(t, got, "enc_abc")
	require.Contains(t, got, "https://example.com/w")
}

func TestFormatPersistedToolResult_WebSearchSkipsEncryptedOnlyNoise(t *testing.T) {
	t.Parallel()
	tc := &models.ToolCall{
		ToolName: tools.ToolNameWebSearch,
		ToolOutput: "Queries: Mariners score today\n" +
			"Web search completed (1 result). Full page text is encrypted by Anthropic and is not shown here.",
	}
	got, ok := formatPersistedToolResult(tc, 1)
	require.False(t, ok)
	require.Empty(t, got)
}

func TestFormatPersistedToolResult_WebSearchKeepsPortableCitations(t *testing.T) {
	t.Parallel()
	tc := &models.ToolCall{
		ToolName: tools.ToolNameWebSearch,
		ToolOutput: "Queries: Mariners score today\n" +
			"Web search completed (1 result). Full page text is encrypted by Anthropic and is not shown here.\n\n" +
			"Citations:\n- Scores (https://example.com/scores)",
	}
	got, ok := formatPersistedToolResult(tc, 1)
	require.True(t, ok)
	require.Contains(t, got, "https://example.com/scores")
	require.NotContains(t, got, "encrypted by Anthropic")
	require.NotContains(t, got, "enc_")
}

// A relay post result replayed on a later turn must not read as applying to that turn's reply
// (#389). Rows stored before the rewording carry the old live-sounding text, so both the old and
// the current wording are replaced.
func TestSelectPersistedToolResults_RelayPostIsReplayedInThePastTense(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		tool, platform, stored string
	}{
		{discordPostToolName, "Discord", "Your reply will be posted to #general when you finish it. Write it now, as it should appear there."},
		{discordPostToolName, "Discord", relayPostResult(discordPostToolName, "#general")},
		{slackPostToolName, "Slack", "Your reply will be posted to #general on Slack when you finish it. Write it now, as it should appear there."},
		{slackPostToolName, "Slack", relayPostResult(slackPostToolName, "#general on Slack")},
		{buzzPostToolName, "Buzz", relayPostResult(buzzPostToolName, "#general on Buzz")},
	} {
		got := selectPersistedToolResults([]*models.ChatMessage{
			assistantWithTools(&models.ToolCall{ToolName: tc.tool, ToolInput: `{"channel":"#general"}`, ToolOutput: tc.stored}),
			assistantWithTools(),
		})
		require.Len(t, got, 1, tc.tool)
		require.Equal(t, "[Earlier tool result — "+tc.tool+" (2 turns ago)]\n"+
			"That call marked the reply of its own turn for posting to #general on "+tc.platform+". "+
			"It does not apply to this turn: the reply you are writing now is not posted by it. "+
			"Call "+tc.tool+" again if this reply should be posted too.", got[0])
		require.NotContains(t, got[0], "Write it now")
		require.NotContains(t, got[0], "will be posted")
	}
}

func TestSelectPersistedToolResults_RelayPostReplayWithoutChannel(t *testing.T) {
	t.Parallel()

	got := selectPersistedToolResults([]*models.ChatMessage{
		assistantWithTools(&models.ToolCall{ToolName: discordPostToolName, ToolInput: "not json", ToolOutput: "Your reply will be posted to #general when you finish it."}),
	})
	require.Len(t, got, 1)
	require.Contains(t, got[0], "for posting to Discord.")
	require.NotContains(t, got[0], "will be posted")
}

// A failed relay post (output empty, error set) is still not replayed at all.
func TestSelectPersistedToolResults_FailedRelayPostIsNotReplayed(t *testing.T) {
	t.Parallel()

	got := selectPersistedToolResults([]*models.ChatMessage{
		assistantWithTools(&models.ToolCall{ToolName: discordPostToolName, ToolInput: `{"channel":"#nope"}`, ToolError: "unknown channel"}),
	})
	require.Empty(t, got)
}

func TestToolContextPolicyFor_ConnectorNamesWithLiveInside(t *testing.T) {
	t.Parallel()
	for name, persist := range map[string]bool{
		"mcp__shop__get_delivery":       true,
		"mcp__shop__listdeliveries":     true,
		"mcp__mail__deliver_report":     true,
		"mcp__sports__get_live_scores":  false,
		"mcp__sports__getlivescore":     false,
		"mcp__sports__live":             false,
		"mcp__shop__live_delivery_feed": false,
	} {
		require.Equal(t, persist, toolContextPolicyFor(name).persist, name)
	}
}

// Calls of one turn are carried in the order they ran, however the rows were loaded, and when they
// do not all fit it is the first ones that go.
func TestSelectPersistedToolResults_OrderWithinATurn(t *testing.T) {
	t.Parallel()
	base := time.Now()
	call := func(step int, at time.Duration, output string) *models.ToolCall {
		return &models.ToolCall{ID: uuid.New(), Step: step, CreatedAt: base.Add(at), ToolName: tools.RunSubagentToolSpec.Name, ToolOutput: output}
	}
	turn := assistantWithTools(call(1, 2*time.Second, "second"), call(2, 0, "third"), call(1, time.Second, "first"))
	got := strings.Join(selectPersistedToolResults([]*models.ChatMessage{turn, assistantWithTools(call(0, 0, "newest"))}), "\n")
	last := -1
	for _, want := range []string{"first", "second", "third", "newest"} {
		i := strings.Index(got, want)
		require.Greater(t, i, last, want)
		last = i
	}

	n := maxToolResultTotalChars/maxToolResultChars + 2
	var calls []*models.ToolCall
	for i := range n {
		calls = append(calls, call(0, time.Duration(i)*time.Second, fmt.Sprintf("result-%d ", i)+strings.Repeat("x", maxToolResultChars)))
	}
	kept := strings.Join(selectPersistedToolResults([]*models.ChatMessage{assistantWithTools(calls...)}), "\n")
	require.Contains(t, kept, fmt.Sprintf("result-%d ", n-1), "the last result is kept")
	require.NotContains(t, kept, "result-0 ", "the first is dropped")
}
