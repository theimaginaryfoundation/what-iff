package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestRetrievedLoadedContextMapsTypes(t *testing.T) {
	got := retrievedLoadedContext([]models.AdditionalContextItem{
		{Type: models.AdditionalContextTypeEntity, Ref: "entity:alex", Content: "- entity \"Alex\""},
		{Type: models.AdditionalContextTypeSummary, Ref: "summary:c1", Content: "- earlier conversation"},
		{Type: models.AdditionalContextTypeFilePointer, Ref: "file:f1", Content: "- your file a.md"},
		{Type: models.AdditionalContextTypeMemory, Content: "a memory is not here"},
		{Type: models.AdditionalContextTypeEntity, Ref: "entity:blank", Content: "  "},
	})
	require.Equal(t, []models.CompactionLoadedContext{
		{Type: "entity", Ref: "entity:alex", Via: "retrieved", Content: "- entity \"Alex\""},
		{Type: "summary", Ref: "summary:c1", Via: "retrieved", Content: "- earlier conversation"},
		{Type: "file", Ref: "file:f1", Via: "retrieved", Content: "- your file a.md"},
	}, got)
}

func TestToolLoadedContextReadsEachTool(t *testing.T) {
	calls := []*models.ToolCall{
		{ToolName: "entity_get", ToolOutput: `{"entities":[{"name":"Alex Rivera","found":true,"body":"Runs the book club."},{"name":"Nobody","found":false,"note":"No entity with this name."}]}`},
		{ToolName: "agent_file_read", ToolOutput: `{"file":{"id":"f1","path":"notes/journal.md"},"content":"Tuesday: rain"}`},
		{ToolName: "find_context", ToolOutput: `{"mode":"search","memories":["a memory"],"chunks":[` +
			`{"source_type":"file","name":"plan.md","attachment_id":"a1","text":"step one"},` +
			`{"source_type":"summary","name":"Trip","conversation_id":"c9","text":"went to Rome"},` +
			`{"source_type":"conversation","name":"Old chat","text":"user said hi"},` +
			`{"source_type":"conversation","name":"bookmark","conversation_id":"c7","text":"pinned reply"}]}`},
		{ToolName: "find_context", ToolOutput: `{"mode":"conversation","conversations":[{"conversation_id":"c2","conversation_name":"Garden","summary":"planted beans","messages":[{"origin":"user","text":"when?"}]}]}`},
		{ToolName: "find_context", ToolError: "boom", ToolOutput: `{"chunks":[{"source_type":"file","name":"x","text":"nope"}]}`},
		{ToolName: "entity_get", ToolOutput: ``},
		{ToolName: "web_search", ToolOutput: `{"chunks":[]}`},
		nil,
	}
	got := toolLoadedContext(calls)
	require.Len(t, got, 8)

	require.Equal(t, models.CompactionLoadedContext{Type: "entity", Ref: "entity:alex rivera", Name: "Alex Rivera", Via: "entity_get", Content: "Runs the book club."}, got[0])
	require.Equal(t, models.CompactionLoadedContext{Type: "file", Ref: "file:f1", Name: "notes/journal.md", Via: "agent_file_read", Content: "Tuesday: rain"}, got[1])
	require.Equal(t, models.CompactionLoadedContext{Type: "file", Ref: "file:a1", Name: "plan.md", Via: "find_context", Content: "step one"}, got[2])
	require.Equal(t, models.CompactionLoadedContext{Type: "summary", Ref: "summary:c9", Name: "Trip", Via: "find_context", Content: "went to Rome"}, got[3])
	require.Equal(t, models.CompactionLoadedContext{Type: "thread", Name: "Old chat", Via: "find_context", Content: "user said hi"}, got[4])
	// A bookmark chunk keeps its conversation, so bookmarks from two conversations stay apart.
	require.Equal(t, models.CompactionLoadedContext{Type: "thread", Ref: "conversation:c7", Name: "bookmark", Via: "find_context", Content: "pinned reply"}, got[5])
	// A conversation's summary and its messages are separate items, so each lands in its own section.
	require.Equal(t, models.CompactionLoadedContext{Type: "summary", Ref: "summary:c2", Name: "Garden", Via: "find_context", Content: "planted beans"}, got[6])
	require.Equal(t, models.CompactionLoadedContext{Type: "thread", Ref: "conversation:c2", Name: "Garden", Via: "find_context", Content: "user: when?"}, got[7])
}

func TestFindContextConversationWithoutMessagesIsOnlyASummary(t *testing.T) {
	got := toolLoadedContext([]*models.ToolCall{
		{ToolName: "find_context", ToolOutput: `{"mode":"conversation","conversations":[{"conversation_id":"c3","conversation_name":"Recipes","summary":"soup ideas"}]}`},
	})
	require.Equal(t, []models.CompactionLoadedContext{
		{Type: "summary", Ref: "summary:c3", Name: "Recipes", Via: "find_context", Content: "soup ideas"},
	}, got)
}

// A digest's rows are conversations too, so a checkpoint records the excerpts it showed.
func TestFindContextDigestIsConversationExcerpts(t *testing.T) {
	got := toolLoadedContext([]*models.ToolCall{
		{ToolName: "find_context", ToolOutput: `{"mode":"digest","conversations":[{"conversation_id":"c4","conversation_name":"Garden","activity":{"message_count":9},"messages":[{"origin":"User","text":"when?"},{"origin":"Assistant","text":"May"}]}]}`},
	})
	require.Equal(t, []models.CompactionLoadedContext{
		{Type: "thread", Ref: "conversation:c4", Name: "Garden", Via: "find_context", Content: "User: when?\nAssistant: May"},
	}, got)
}

func TestToolLoadedContextIgnoresUnparseableOutput(t *testing.T) {
	require.Empty(t, toolLoadedContext([]*models.ToolCall{
		{ToolName: "entity_get", ToolOutput: `{"entities":[{"name":"Al`}, // cut off when persisted
		{ToolName: "find_context", ToolOutput: `not json`},
	}))
}

func TestMergeLoadedContextDedupesAndExcerpts(t *testing.T) {
	long := strings.Repeat("x", 2*models.CompactionContextExcerptRunes)
	got := mergeLoadedContext(
		[]models.CompactionLoadedContext{
			{Type: "entity", Ref: "entity:alex", Via: "retrieved", Content: "snippet"},
			{Type: "file", Ref: "file:f1", Via: "find_context", Content: "chunk one"},
			{Type: "thread", Name: "Old chat", Via: "find_context", Content: long},
		},
		[]models.CompactionLoadedContext{
			// the same entity read in full later folds into the retrieved row
			{Type: "entity", Ref: "entity:alex", Via: "entity_get", Content: "the whole page"},
			{Type: "file", Ref: "file:f1", Via: "find_context", Content: "chunk two"},
			{Type: "file", Ref: "file:f1", Via: "find_context", Content: "chunk one"},
			{Type: "file", Ref: "file:f2", Via: "agent_file_read"},
			{Type: "thread", Name: "  old CHAT ", Via: "find_context", Content: "more"},
			{Type: "thread"}, // nothing to show
		},
	)
	require.Len(t, got, 4)
	require.Equal(t, "retrieved", got[0].Via, "the first sighting stays the row's source")
	require.Equal(t, "snippet … the whole page", got[0].Content)
	require.Equal(t, "chunk one … chunk two", got[1].Content)
	require.Equal(t, "Old chat", got[2].Name)
	require.LessOrEqual(t, len([]rune(got[2].Content)), models.CompactionContextExcerptRunes)
	require.True(t, strings.HasSuffix(got[2].Content, "…"))
	require.Equal(t, "file:f2", got[3].Ref)
}

// An item seen as a snippet and then in full is one text, not the same opening twice.
func TestMergeLoadedContextDoesNotRepeatASharedStart(t *testing.T) {
	page := strings.Repeat("Alex is moving to Lisbon. ", 5) + "The lease starts in March."
	merge := func(first, second string) string {
		got := mergeLoadedContext(
			[]models.CompactionLoadedContext{{Type: "entity", Ref: "entity:alex", Content: first}},
			[]models.CompactionLoadedContext{{Type: "entity", Ref: "entity:alex", Content: second}},
		)
		require.Len(t, got, 1)
		return got[0].Content
	}
	require.Equal(t, page, merge(excerptRunes(page, 60), page), "the full text replaces its snippet")
	require.Equal(t, page, merge(page, excerptRunes(page, 60)), "a snippet of what is there adds nothing")
}

func TestMergeLoadedContextCapsItems(t *testing.T) {
	var in []models.CompactionLoadedContext
	for i := 0; i < models.CompactionContextMaxItems+25; i++ {
		in = append(in, models.CompactionLoadedContext{Type: "file", Ref: "file:" + strings.Repeat("a", i+1)})
	}
	require.Len(t, mergeLoadedContext(in), models.CompactionContextMaxItems)
}

func TestCompactionLoadedContextCombinesHeldAndTurnCalls(t *testing.T) {
	mc := &provider.ModelContext{LoadedContext: []models.CompactionLoadedContext{
		{Type: "entity", Ref: "entity:alex", Via: "retrieved", Content: "snippet"},
	}}
	got := compactionLoadedContext(mc, []*models.ToolCall{
		{ToolName: "agent_file_read", ToolOutput: `{"file":{"id":"f1","path":"a.md"},"content":"hi"}`},
	})
	require.Len(t, got, 2)
	require.Equal(t, "entity", got[0].Type)
	require.Equal(t, "file", got[1].Type)

	require.Empty(t, compactionLoadedContext(nil, nil))
}

// The context keeps its loaded context through the clone the checkpoint steps run on.
func TestModelContextCloneKeepsLoadedContext(t *testing.T) {
	mc := &provider.ModelContext{LoadedContext: []models.CompactionLoadedContext{{Type: "file", Ref: "file:f1"}}}
	cl := mc.Clone()
	cl.LoadedContext[0].Ref = "changed"
	require.Equal(t, "file:f1", mc.LoadedContext[0].Ref)
}

// The merge of additional context keeps the retrieved items structured, so a checkpoint can log
// them next to the memories.
func TestAppendMergedAdditionalContextKeepsRetrievedForAudit(t *testing.T) {
	mc := &provider.ModelContext{}
	appendMergedAdditionalContext(mc, []models.AdditionalContextItem{
		{Type: models.AdditionalContextTypeMemory, Content: "a memory", Scope: "User"},
		{Type: models.AdditionalContextTypeEntity, Ref: "entity:alex", Content: "- entity \"Alex\""},
	})
	require.Equal(t, []models.CompactionLoadedContext{
		{Type: "entity", Ref: "entity:alex", Via: "retrieved", Content: "- entity \"Alex\""},
	}, mc.LoadedContext)
}

// What the window's earlier turns read with entity_get, agent_file_read and find_context rides on
// the built context, for the compaction log.
func TestBuildHistoryContextKeepsToolReadsForAudit(t *testing.T) {
	t.Parallel()

	history := []*models.ChatMessage{
		{Origin: models.MessageOriginUser, Message: "what do you know about Alex?"},
		{Origin: models.MessageOriginAssistant, Message: "Let me check.", ToolCalls: []*models.ToolCall{
			{ToolName: "entity_get", ToolOutput: `{"entities":[{"name":"Alex","found":true,"body":"Runs the book club."}]}`},
			{ToolName: "create_memory", ToolOutput: `{"ok":true}`},
		}},
	}
	b := testMessageContextBuilder(t)
	b.loadHistoryOverride = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, *time.Time, string) []*models.ChatMessage {
		return history
	}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()}

	modelCtx, _, _, _, err := b.buildHistoryContext(t.Context(), chat.UserID, chat, resolveContextBudget(chat), nil, false, true, "", "")
	require.NoError(t, err)
	require.Equal(t, []models.CompactionLoadedContext{
		{Type: "entity", Ref: "entity:alex", Name: "Alex", Via: "entity_get", Content: "Runs the book club."},
	}, modelCtx.LoadedContext)
}
