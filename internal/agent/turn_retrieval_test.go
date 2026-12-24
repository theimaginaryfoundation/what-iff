package agent

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// fakeRetrievalStore serves fixed rows; block, when set, delays a source past any deadline. A
// blocked source whose context ends first fails with the context's error, as a real query does:
// returning rows at the deadline instead would race wait(), which keeps what lands that instant.
type fakeRetrievalStore struct {
	entities  []*models.AgentEntity
	summaries []*models.Memory
	files     []*models.FileAttachment
	memories  []*models.Memory
	block     map[string]time.Duration
	// windowRefs are the refs earlier turns since the checkpoint saved; windowSince records the
	// checkpoint the lookup was bounded by.
	windowRefs  []string
	windowSince *time.Time

	summaryPersonality uuid.UUID
	summaryExclude     uuid.UUID
}

func (f *fakeRetrievalStore) wait(ctx context.Context, source string) error {
	if d := f.block[source]; d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (f *fakeRetrievalStore) ListVisibleAgentEntities(ctx context.Context, _, _ uuid.UUID, _ string, _ int) ([]*models.AgentEntity, int, error) {
	if err := f.wait(ctx, "entities"); err != nil {
		return nil, 0, err
	}
	return f.entities, len(f.entities), nil
}

func (f *fakeRetrievalStore) GetVisibleAgentEntitiesByKeys(_ context.Context, _, _ uuid.UUID, keys []string) ([]*models.AgentEntity, error) {
	var out []*models.AgentEntity
	for _, k := range keys {
		n, _ := models.NormalizeEntityKey(k)
		for _, e := range f.entities {
			if e.Key == n {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

func (f *fakeRetrievalStore) GetRelatedPersonalitySummaries(ctx context.Context, _, personalityID, excludeChatID uuid.UUID, _ []float32, limit int) ([]*models.Memory, error) {
	if err := f.wait(ctx, "summaries"); err != nil {
		return nil, err
	}
	f.summaryPersonality, f.summaryExclude = personalityID, excludeChatID
	return f.summaries[:min(limit, len(f.summaries))], nil
}

func (f *fakeRetrievalStore) ListPersonalityAgentFiles(ctx context.Context, _, _, _ uuid.UUID, _ int) ([]*models.FileAttachment, error) {
	if err := f.wait(ctx, "files"); err != nil {
		return nil, err
	}
	return f.files, nil
}

func (f *fakeRetrievalStore) GetRelatedMemories(_ context.Context, _, _ uuid.UUID, _ []float32, _ uuid.UUID, _ bool, _ models.RelatedMemoryFilter) ([]*models.Memory, error) {
	return f.memories, nil
}

func (f *fakeRetrievalStore) ListChatRetrievedRefs(ctx context.Context, _, _ uuid.UUID, since *time.Time, _ int, _ uuid.UUID) ([]string, error) {
	if err := f.wait(ctx, "window"); err != nil {
		return nil, err
	}
	f.windowSince = since
	return f.windowRefs, nil
}

func depthPtr(d models.ContextDepth) *models.ContextDepth { return &d }

func retrievalTestStore() *fakeRetrievalStore {
	day := time.Now().Add(-72 * time.Hour)
	return &fakeRetrievalStore{
		entities: []*models.AgentEntity{
			{Key: "alex", Title: "Alex", Body: "Runs the bakery on 5th.\nNut allergy. Partner is [[Sam]]."},
			{Key: "project orchard", Title: "Project Orchard", Body: "The community orchard plan."},
		},
		summaries: []*models.Memory{
			{ChatID: uuid.New(), ChatName: "Garden plan", Content: "Decided raised beds, tomatoes on the south side.", UpdatedAt: day},
		},
		files: []*models.FileAttachment{
			{ID: uuid.New(), Name: "garden-log.md", Folder: "notes", CreatedAt: day},
			{ID: uuid.New(), Name: "journal.md", Folder: "notes", CreatedAt: day},
			{ID: uuid.New(), Name: "recipes.md", CreatedAt: day},
		},
	}
}

func TestTurnRetrievalBudget(t *testing.T) {
	prev := contextBudgetForChat
	t.Cleanup(func() { contextBudgetForChat = prev })
	contextBudgetForChat = nil

	app := metering.WithTurnSource(context.Background(), metering.TurnSourceApp)
	standard := &models.Chat{ID: uuid.New()}
	extended := &models.Chat{ID: uuid.New(), PersonalityContextDepth: depthPtr(models.ContextDepthExtended)}

	assert.Equal(t, defaultContextBudget().Retrieval, turnRetrievalBudget(app, standard))
	assert.True(t, turnRetrievalBudget(app, extended).Plan)
	assert.True(t, turnRetrievalBudget(context.Background(), extended).Plan, "an entry point that did not say counts as the app")

	// Relays, webhooks and job runs retrieve at standard depth whatever the setting.
	for name, ctx := range map[string]context.Context{
		"webhook": metering.WithTurnSource(context.Background(), metering.TurnSourceWebhook),
		"relay":   metering.WithTurnSource(context.Background(), "discord"),
		"job":     withStandardRetrieval(app),
	} {
		assert.Equal(t, defaultContextBudget().Retrieval, turnRetrievalBudget(ctx, extended), name)
	}

	// A sandbox retrieves nothing besides its memories.
	sandbox := &models.Chat{ID: uuid.New(), ContextScope: models.ContextScopeSandbox, ContextDepth: depthPtr(models.ContextDepthExtended)}
	assert.Equal(t, retrievalBudget{}, turnRetrievalBudget(app, sandbox))
}

func TestEffectiveContextDepth(t *testing.T) {
	ext, std := depthPtr(models.ContextDepthExtended), depthPtr(models.ContextDepthStandard)
	assert.Equal(t, models.ContextDepthStandard, (*models.Chat)(nil).EffectiveContextDepth())
	assert.Equal(t, models.ContextDepthStandard, (&models.Chat{}).EffectiveContextDepth())
	assert.Equal(t, models.ContextDepthExtended, (&models.Chat{PersonalityContextDepth: ext}).EffectiveContextDepth())
	assert.Equal(t, models.ContextDepthStandard, (&models.Chat{PersonalityContextDepth: ext, ContextDepth: std}).EffectiveContextDepth(), "the thread overrides its personality")
	// A sandbox follows only its own setting.
	assert.Equal(t, models.ContextDepthStandard, (&models.Chat{ContextScope: models.ContextScopeSandbox, PersonalityContextDepth: ext}).EffectiveContextDepth())
	assert.Equal(t, models.ContextDepthExtended, (&models.Chat{ContextScope: models.ContextScopeSandbox, ContextDepth: ext}).EffectiveContextDepth())
}

func TestResolveTurnContextBudget_ExtendedWindowAndAdvanced(t *testing.T) {
	prev := contextBudgetForChat
	t.Cleanup(func() { contextBudgetForChat = prev })
	contextBudgetForChat = nil

	chat := &models.Chat{ID: uuid.New(), ContextDepth: depthPtr(models.ContextDepthExtended)}
	b := resolveTurnContextBudget(&chatContext{chat: chat})
	assert.Equal(t, 75_000, b.MaxLastInputTokens)
	assert.Equal(t, 16, b.CarryOverMaxTurns)
	assert.True(t, b.Retrieval.Plan)

	// Advanced keeps today's window but the extended retrieval.
	adv := &chatContext{chat: chat, turnSettings: models.TurnSettings{AgentLoop: models.AgentLoopAdvanced}}
	b = resolveTurnContextBudget(adv)
	assert.Equal(t, checkpointMaxLastInputTokens, b.MaxLastInputTokens)
	assert.Equal(t, carryOverMaxTurns, b.CarryOverMaxTurns)
	assert.Equal(t, carryOverMaxTokens, b.CarryOverMaxTokens, "the standard bridge, uncapped")
	assert.Zero(t, b.CarryOverMaxTurnTokens)
	assert.True(t, b.Retrieval.Plan)
	assert.Equal(t, models.ContextDepthExtended, chat.EffectiveContextDepth(), "the chat itself is not changed")
}

func TestLoadTurnRecall_StandardAddsEntityHints(t *testing.T) {
	store := retrievalTestStore()
	a := &Agent{logger: zap.NewNop()}
	a.testHooks.RetrievalStore = store
	a.testHooks.GetMemoriesOverride = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) ([]string, error) {
		return []string{"a memory"}, nil
	}
	chat := &models.Chat{PersonalityID: uuid.New()}
	msg := &models.ChatMessage{Message: "Should I bring Alex's cake to the orchard?"}

	r := a.loadTurnRecall(context.Background(), nil, uuid.New(), msg, chat)
	assert.Equal(t, []string{"a memory"}, r.memories)
	require.Len(t, r.retrieved, 1, "only the exact name; 'orchard' alone is not 'project orchard'")
	it := r.retrieved[0]
	assert.Equal(t, models.AdditionalContextTypeEntity, it.Type)
	assert.Equal(t, "entity:alex", it.Ref)
	assert.Contains(t, it.Content, `entity "Alex"`)
	assert.Contains(t, it.Content, `[read: entity_get "Alex"]`)
	assert.LessOrEqual(t, len([]rune(it.Content)), standardRetrievalEntitySnippetRunes+60)

	// Recall off retrieves nothing.
	off := false
	msg.TurnOptions = &models.TurnOptions{MemoryRecall: &off}
	r = a.loadTurnRecall(context.Background(), nil, uuid.New(), msg, chat)
	assert.Empty(t, r.retrieved)
}

func extendedTestAgent(store *fakeRetrievalStore, plan models.RetrievalPlan) *Agent {
	a := &Agent{logger: zap.NewNop()}
	a.testHooks.RetrievalStore = store
	a.testHooks.RetrievalPlan = func(context.Context, string) (models.RetrievalPlan, error) { return plan, nil }
	a.testHooks.RetrievalEmbed = func(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil }
	return a
}

func TestLoadTurnRecall_ExtendedFetchesAllSources(t *testing.T) {
	store := retrievalTestStore()
	store.memories = []*models.Memory{{ID: uuid.New(), Content: "Likes tomatoes", Scope: "User"}}
	a := extendedTestAgent(store, models.RetrievalPlan{ShouldEnrich: true, Query: "garden", Names: []string{"Project Orchard", "garden log"}})
	personality := uuid.New()
	chat := &models.Chat{PersonalityID: personality, ContextDepth: depthPtr(models.ContextDepthExtended)}
	msg := &models.ChatMessage{Message: "How is the garden coming along? Ask Alex."}

	r := a.loadTurnRecall(context.Background(), nil, uuid.New(), msg, chat)
	assert.False(t, r.failed)
	require.Len(t, r.liveMemories, 1)
	assert.Contains(t, r.memories, memoryStalenessNote)

	refs := map[string]string{}
	for _, it := range r.retrieved {
		refs[it.Ref] = it.Type
	}
	assert.Equal(t, models.AdditionalContextTypeEntity, refs["entity:alex"], "named in the message")
	assert.Equal(t, models.AdditionalContextTypeEntity, refs["entity:project orchard"], "named by the plan")
	assert.Equal(t, models.AdditionalContextTypeSummary, refs["summary:"+store.summaries[0].ChatID.String()])
	assert.Equal(t, models.AdditionalContextTypeFilePointer, refs["file:"+store.files[0].ID.String()], "garden-log matches 'garden log'")
	assert.Equal(t, personality, store.summaryPersonality, "summaries are scoped to the personality")

	// Entities come first (source priority), file pointers last.
	assert.Equal(t, models.AdditionalContextTypeEntity, r.retrieved[0].Type)
	assert.Equal(t, models.AdditionalContextTypeFilePointer, r.retrieved[len(r.retrieved)-1].Type)
}

// The display row is "Load Context" only on a turn whose retrieval ran extended; every other turn
// keeps "Load Memory", and the persisted row follows the same name as the live one.
func TestLoadTurnRecall_ExtendedNamesTheRowLoadContext(t *testing.T) {
	store := retrievalTestStore()
	a := extendedTestAgent(store, models.RetrievalPlan{ShouldEnrich: true, Query: "garden"})
	msg := &models.ChatMessage{Message: "How is the garden? Ask Alex."}

	extended := a.loadTurnRecall(context.Background(), nil, uuid.New(), msg, &models.Chat{PersonalityID: uuid.New(), ContextDepth: depthPtr(models.ContextDepthExtended)})
	require.True(t, extended.extended)
	calls := memoryToolCallsForChatContext(&chatContext{memories: []string{"Likes tomatoes"}, extendedRecall: extended.extended})
	require.Len(t, calls, 1)
	assert.Equal(t, "Load Context", calls[0].ToolName)
	failed := memoryToolCallsForChatContext(&chatContext{memoryEnrichmentFailed: true, extendedRecall: true})
	require.Len(t, failed, 1)
	assert.Equal(t, "Load Context", failed[0].ToolName)

	std := memoryToolCallsForChatContext(&chatContext{memories: []string{"Likes tomatoes"}})
	require.Len(t, std, 1)
	assert.Equal(t, "Load Memory", std[0].ToolName)
}

func TestLoadTurnRecall_ExtendedDropsLateSources(t *testing.T) {
	prev := contextBudgetForChat
	t.Cleanup(func() { contextBudgetForChat = prev })
	contextBudgetForChat = func(*models.Chat) contextBudget {
		b := extendedContextBudget()
		b.Retrieval.Deadline = 50 * time.Millisecond
		return b
	}
	store := retrievalTestStore()
	store.block = map[string]time.Duration{"summaries": 2 * time.Second}
	a := extendedTestAgent(store, models.RetrievalPlan{ShouldEnrich: true, Query: "garden"})
	chat := &models.Chat{PersonalityID: uuid.New()}

	start := time.Now()
	r := a.loadTurnRecall(context.Background(), nil, uuid.New(), &models.ChatMessage{Message: "Alex said hi"}, chat)
	assert.Less(t, time.Since(start), time.Second, "a late source is never awaited")
	for _, it := range r.retrieved {
		assert.NotEqual(t, models.AdditionalContextTypeSummary, it.Type)
	}
	assert.NotEmpty(t, r.retrieved, "sources that made it are kept")
}

func TestFitRetrievalBudget(t *testing.T) {
	big := models.AdditionalContextItem{Type: models.AdditionalContextTypeEntity, Ref: "entity:a", Content: strings.Repeat("x", 400)}
	small := models.AdditionalContextItem{Type: models.AdditionalContextTypeEntity, Ref: "entity:b", Content: "short"}
	dup := models.AdditionalContextItem{Type: models.AdditionalContextTypeEntity, Ref: "entity:b", Content: "short again"}

	got := fitRetrievalBudget([]models.AdditionalContextItem{big, small, dup}, retrievalBudget{Tokens: 50}, nil)
	require.Len(t, got, 1, "the item that does not fit is skipped; the duplicate ref is dropped")
	assert.Equal(t, "entity:b", got[0].Ref)
	assert.Nil(t, fitRetrievalBudget([]models.AdditionalContextItem{small}, retrievalBudget{}, nil))

	// An item already in the window spends nothing, so a new one fits in its place.
	other := models.AdditionalContextItem{Type: models.AdditionalContextTypeEntity, Ref: "entity:c", Content: strings.Repeat("y", 150)}
	got = fitRetrievalBudget([]models.AdditionalContextItem{small, other}, retrievalBudget{Tokens: 40}, map[string]bool{"entity:b": true})
	require.Len(t, got, 1)
	assert.Equal(t, "entity:c", got[0].Ref)
}

func TestSelectFilePointers(t *testing.T) {
	store := retrievalTestStore()
	now := time.Now()
	got := selectFilePointers(store.files, models.RetrievalPlan{}, "check my journal", 4, now)
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Content, `agent_file_read "notes/journal.md"`)

	// A recalling turn adds the most recent ones, up to recentFilePointers, without repeats.
	got = selectFilePointers(store.files, models.RetrievalPlan{ShouldEnrich: true}, "check my journal", 4, now)
	assert.Len(t, got, 1+recentFilePointers)
	seen := map[string]bool{}
	for _, it := range got {
		assert.False(t, seen[it.Ref])
		seen[it.Ref] = true
	}
}

func TestMergeAdditionalContextItems_RetrievedDedupeByRef(t *testing.T) {
	old := models.AdditionalContextItem{Type: models.AdditionalContextTypeEntity, Ref: "entity:alex", Content: `- entity "Alex": old body`}
	fresh := models.AdditionalContextItem{Type: models.AdditionalContextTypeEntity, Ref: "entity:alex", Content: `- entity "Alex": new body`}
	other := models.AdditionalContextItem{Type: models.AdditionalContextTypeSummary, Ref: "summary:x", Content: "- earlier conversation"}
	history := []*models.ChatMessage{{AdditionalContext: []models.AdditionalContextItem{old, other}}}

	got := mergeAdditionalContextItems(nil, history, nil, []string{"a memory"}, "", nil, nil, fresh)
	var entities []models.AdditionalContextItem
	for _, it := range got {
		if it.Type == models.AdditionalContextTypeEntity {
			entities = append(entities, it)
		}
	}
	require.Len(t, entities, 1)
	assert.Equal(t, fresh.Content, entities[0].Content, "the fresher rendering wins")

	// Recall off drops replayed retrieved items like memories.
	keep := withoutRecalledMemories(nil)
	assert.False(t, keep(old))
}

func TestAppendMergedAdditionalContext_RetrievedSegment(t *testing.T) {
	mc := &provider.ModelContext{}
	appendMergedAdditionalContext(mc, []models.AdditionalContextItem{
		{Type: models.AdditionalContextTypeMemory, Content: "a memory", Scope: "User"},
		{Type: models.AdditionalContextTypeEntity, Ref: "entity:alex", Content: `- entity "Alex": bakery`},
		{Type: models.AdditionalContextTypeFilePointer, Ref: "file:1", Content: "- your file notes.md"},
	})
	var kinds []provider.ModelContextSegmentKind
	var retrieved string
	for _, seg := range mc.Segments {
		kinds = append(kinds, seg.Kind)
		if seg.Kind == provider.SegmentKindRetrievedContext {
			retrieved = seg.Content
			assert.False(t, seg.Cacheable, "retrieval changes every turn: never in the cached prefix")
		}
	}
	assert.Equal(t, []provider.ModelContextSegmentKind{provider.SegmentKindMemoryContext, provider.SegmentKindRetrievedContext}, kinds)
	assert.True(t, strings.HasPrefix(retrieved, retrievedContextHeader))
	assert.Contains(t, retrieved, `- entity "Alex": bakery`+"\n- your file notes.md")
}

func TestSnippet(t *testing.T) {
	assert.Equal(t, "a b c", snippet("a\n b   c", 10))
	got := snippet("one two three four five six", 12)
	assert.True(t, strings.HasSuffix(got, "…"))
	assert.LessOrEqual(t, len([]rune(got)), 13)
}

func TestMemoryToolCall_RetrievedContextHeader(t *testing.T) {
	items := []models.AdditionalContextItem{{Type: models.AdditionalContextTypeEntity, Content: `- entity "Orchard": a garden app`}}

	alone := memoryToolCall(retrievedDisplayLines(items)).ToolOutput
	assert.True(t, strings.HasPrefix(alone, "Retrieved context:"), alone)
	assert.NotContains(t, alone, "Retrieved memories:")
	assert.NotContains(t, alone, retrievedDisplayHeader)

	both := memoryToolCall(append([]string{"User likes tea"}, retrievedDisplayLines(items)...)).ToolOutput
	assert.True(t, strings.HasPrefix(both, "Retrieved memories:"), both)
	assert.Contains(t, both, retrievedDisplayHeader)
}

// The live "Load Memory" row is capped, but only the memories are cut: the retrieved section
// always shows whole (Gori saw "Also retrieved: - earlier conv…" when long memories came first).
func TestMemoryProgressPreview_NeverClipsRetrievedSection(t *testing.T) {
	memories := []string{strings.Repeat("a long memory ", 200), strings.Repeat("another one ", 200)}
	items := []models.AdditionalContextItem{
		{Type: models.AdditionalContextTypeEntity, Content: `- entity "Orchard": a garden app [read: entity_get "Orchard"]`},
		{Type: models.AdditionalContextTypeSummary, Content: `- earlier conversation "Garden plan" (3 days ago): raised beds [read: find_context fetch summary:abc]`},
	}
	out := memoryProgressPreview(append(append([]string{}, memories...), retrievedDisplayLines(items)...))
	assert.LessOrEqual(t, utf8.RuneCountInString(out), memoryProgressPreviewRunes+10)
	assert.True(t, strings.HasPrefix(out, "Retrieved memories:"), out[:40])
	assert.Contains(t, out, "…", "the memories were cut")
	for _, it := range items {
		assert.Contains(t, out, it.Content, "retrieved items are never clipped")
	}
	assert.True(t, strings.HasSuffix(out, items[1].Content))

	// Short output is unchanged; memories alone are cut as before.
	short := []string{"User likes tea"}
	assert.Equal(t, memoryToolCall(short).ToolOutput, memoryProgressPreview(short))
	assert.Equal(t, tools.TruncateRunes(memoryToolCall(memories).ToolOutput, memoryProgressPreviewRunes), memoryProgressPreview(memories))
}

// The retrieval budget is for new material each turn (Gori's intent: the budget on top of what the
// conversation loaded since its checkpoint, which replays). An item an earlier turn since the
// checkpoint brought in is not fetched again; a late window lookup excludes nothing.
func TestLoadTurnRecall_SkipsItemsAlreadyInTheWindow(t *testing.T) {
	checkpoint := time.Now().Add(-time.Hour)
	chat := &models.Chat{PersonalityID: uuid.New(), ContextDepth: depthPtr(models.ContextDepthExtended), LastCheckpointAt: &checkpoint}
	msg := &models.ChatMessage{Message: "How is the garden coming along? Ask Alex."}
	plan := models.RetrievalPlan{ShouldEnrich: true, Query: "garden", Names: []string{"Project Orchard"}}

	store := retrievalTestStore()
	r := extendedTestAgent(store, plan).loadTurnRecall(context.Background(), nil, uuid.New(), msg, chat)
	before := map[string]bool{}
	for _, it := range r.retrieved {
		before[it.Ref] = true
	}
	require.True(t, before["entity:alex"], "fetched when not yet in the window")

	store = retrievalTestStore()
	store.windowRefs = []string{"entity:alex"}
	r = extendedTestAgent(store, plan).loadTurnRecall(context.Background(), nil, uuid.New(), msg, chat)
	for _, it := range r.retrieved {
		assert.NotEqual(t, "entity:alex", it.Ref, "already in the window: not fetched again")
	}
	assert.NotEmpty(t, r.retrieved, "the rest still comes in")
	require.NotNil(t, store.windowSince)
	assert.True(t, store.windowSince.Equal(checkpoint), "the window is bounded by the last checkpoint")

	// Standard mode excludes the same way.
	std := &models.Chat{PersonalityID: chat.PersonalityID}
	store = retrievalTestStore()
	store.windowRefs = []string{"entity:alex"}
	a := &Agent{logger: zap.NewNop()}
	a.testHooks.RetrievalStore = store
	a.testHooks.GetMemoriesOverride = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) ([]string, error) { return nil, nil }
	r = a.loadTurnRecall(context.Background(), nil, uuid.New(), &models.ChatMessage{Message: "Ask Alex."}, std)
	assert.Empty(t, r.retrieved)

	// A window lookup that misses the deadline excludes nothing.
	store = retrievalTestStore()
	store.windowRefs = []string{"entity:alex"}
	store.block = map[string]time.Duration{"window": time.Second}
	a = &Agent{logger: zap.NewNop()}
	a.testHooks.RetrievalStore = store
	a.testHooks.GetMemoriesOverride = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) ([]string, error) { return nil, nil }
	r = a.loadTurnRecall(context.Background(), nil, uuid.New(), &models.ChatMessage{Message: "Ask Alex."}, std)
	require.Len(t, r.retrieved, 1)
	assert.Equal(t, "entity:alex", r.retrieved[0].Ref)
}
