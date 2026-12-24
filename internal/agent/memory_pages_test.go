package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/memorysave"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// pagesFixture is an agent over sqlite with a personality ("Ada"), an embedder, and a fake memory
// model that answers the one-shot extraction with extraction and everything else with plain text
// (so the merge grouping falls back to exact groups).
type pagesFixture struct {
	a      *Agent
	ds     *datastore.Datastore
	client *ent.Client
	userID uuid.UUID
	chat   *models.Chat

	mu     sync.Mutex
	bodies []string
}

func newPagesFixture(t *testing.T, extraction string, loop func(round int) (int, string)) *pagesFixture {
	t.Helper()
	f := &pagesFixture{}
	f.a, f.ds, f.client, f.userID, f.chat = newSkillsAgentFixture(t)
	withPersonality(t, f.ds, f.client, f.userID, f.chat)
	rounds := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "embeddings") {
			// The fixture has no pgvector table, so the vector is empty and no embedding row is written.
			_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.bodies = append(f.bodies, body)
		switch {
		case strings.Contains(body, `"log_note"`):
			rounds++
			status, out := loop(rounds)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(out))
		case strings.Contains(body, `"MemoryExtraction"`):
			escaped, _ := json.Marshal(extraction)
			_, _ = w.Write([]byte(responseTextJSONBody("resp_x", strings.Trim(string(escaped), `"`))))
		default:
			_, _ = w.Write([]byte(responseTextJSONBody("resp_other", "CHECKPOINT-TEXT")))
		}
	}))
	t.Cleanup(srv.Close)
	oai := openai.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
	f.a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	f.a.memoryTool = tools.NewVectorStoreMemoryTool(f.ds, &oai, zap.NewNop())
	return f
}

// checkpoint runs one checkpoint of the chat and returns its compaction event.
func (f *pagesFixture) checkpoint(t *testing.T) *models.CompactionEvent {
	t.Helper()
	ctx := withTestUtilityModels(context.Background())
	userMsg, err := f.ds.CreateChatMessage(ctx, f.userID, models.ChatMessage{ChatID: f.chat.ID, Message: "news", Origin: models.MessageOriginUser})
	require.NoError(t, err)
	reply, err := f.ds.CreateChatMessage(ctx, f.userID, models.ChatMessage{ChatID: f.chat.ID, Message: "noted", Origin: models.MessageOriginAssistant})
	require.NoError(t, err)
	f.a.runCheckpointClaude(ctx, f.userID, userMsg, reply, &chatContext{chat: f.chat}, 1, &provider.ModelContext{}, "test")
	return onlyCompactionEvent(t, f.ds, f.userID, f.chat.ID)
}

func (f *pagesFixture) writer() models.AgentEntityWriter {
	return models.AgentEntityWriter{ActivePersonalityID: f.chat.PersonalityID, ChatID: f.chat.ID}
}

func (f *pagesFixture) seedPage(t *testing.T, name, body string) *models.AgentEntity {
	t.Helper()
	e, err := f.ds.CreateAgentEntity(context.Background(), f.userID, f.writer(), name, body)
	require.NoError(t, err)
	return e
}

// page is the body of the page called name, or "" when there is none.
func (f *pagesFixture) page(t *testing.T, name string) string {
	t.Helper()
	e, err := f.ds.GetAgentEntity(context.Background(), f.userID, f.chat.PersonalityID, name)
	if errors.Is(err, datastore.ErrAgentEntityNotFound) {
		return ""
	}
	require.NoError(t, err)
	return e.Body
}

type pageLine struct{ page, action, summary string }

func pageLines(entries []models.ExtractionLogEntry) []pageLine {
	var out []pageLine
	for _, e := range entries {
		if e.Kind == models.ExtractionEntryPage {
			out = append(out, pageLine{e.Page, e.PageAction, e.Summary})
		}
	}
	return out
}

// The one-shot extraction, which every account without the loop uses: each fact names its subjects,
// and once stored it goes on their pages (created or added to). The compaction log lists each page.
func TestCheckpointPages_OneShotCreatesAppendsAndLogs(t *testing.T) {
	withExtractionLoopConfig(t, extractionLoopConfig{mode: extractionLoopForcedOff})
	f := newPagesFixture(t, `{"memories":[`+
		`{"content":"Dana Lee moved to Lisbon","scope":"User","confidence":"high","about":["Dana Lee"]},`+
		`{"content":"Project Orchard ships in May","scope":"User","confidence":"high","about":["Project Orchard"]},`+
		`{"content":"The garden wall is made of brick","scope":"User","confidence":"high","about":["Garden"]},`+
		`{"content":"Prefers tea","scope":"User","confidence":"high","about":["user","Ada"]},`+
		`{"content":"This thread plans the picnic at Elm Park","scope":"Chat","confidence":"high","about":["Elm Park"]}]}`, nil)
	f.seedPage(t, "Project Orchard", "- A cider press")
	garden := f.seedPage(t, "Garden", "- Has a wall")
	_, err := f.ds.SetAgentEntityBody(context.Background(), f.userID, garden.ID, "My garden.")
	require.NoError(t, err)

	ev := f.checkpoint(t)

	asked := 0
	for _, b := range f.bodies {
		if strings.Contains(b, `"MemoryExtraction"`) && strings.Contains(b, `"about"`) {
			asked++
		}
	}
	assert.Equal(t, 1, asked, "extraction is asked for each fact's subjects")
	assert.Equal(t, "- Dana Lee moved to Lisbon", f.page(t, "Dana Lee"))
	assert.Equal(t, "- A cider press\n- Project Orchard ships in May", f.page(t, "Project Orchard"))
	assert.Equal(t, "My garden.", f.page(t, "Garden"), "a page the user edited is never changed")
	assert.Empty(t, f.page(t, "Elm Park"), "a thread-scoped memory touches no page")
	assert.Empty(t, f.page(t, "Ada"))
	assert.Empty(t, f.page(t, "user"))
	n, err := f.client.Memory.Query().Count(context.Background())
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 5, "every fact is a memory, whatever happened to its pages")

	require.NotNil(t, ev.ExtractionLog)
	assert.Equal(t, models.ExtractionModeSingle, ev.ExtractionLog.Mode)
	assert.Equal(t, models.ExtractionStatusDone, ev.ExtractionLog.Status)
	assert.ElementsMatch(t, []pageLine{
		{"Dana Lee", "created", "Dana Lee moved to Lisbon"},
		{"Project Orchard", "appended", "Project Orchard ships in May"},
		{"Garden", "skipped", memorysave.ReasonUserCurated},
	}, pageLines(ev.ExtractionLog.Entries))
	for _, e := range ev.ExtractionLog.Entries {
		assert.Len(t, e.MemoryIDs, 1, "each line links its memory")
	}
}

// The extraction loop's create_memory names the subjects; the page lines follow the loop's own.
func TestCheckpointPages_LoopFilesStagedMemories(t *testing.T) {
	withExtractionLoop(t, 10)
	f := newPagesFixture(t, "", func(round int) (int, string) {
		if round == 1 {
			return http.StatusOK, responsesFunctionCalls(t, "resp_1",
				[2]string{"create_memory", `{"content":"Dana Lee moved to Lisbon","scope":"User","confidence":"high","about":["Dana Lee"]}`})
		}
		return http.StatusOK, responseTextJSONBody("resp_2", "Saved one.")
	})
	ev := f.checkpoint(t)

	assert.Equal(t, "- Dana Lee moved to Lisbon", f.page(t, "Dana Lee"))
	require.NotNil(t, ev.ExtractionLog)
	assert.Equal(t, models.ExtractionModeLoop, ev.ExtractionLog.Mode)
	require.Len(t, ev.ExtractionLog.Entries, 2)
	assert.Equal(t, "create_memory", ev.ExtractionLog.Entries[0].Tool)
	assert.Equal(t, []pageLine{{"Dana Lee", "created", "Dana Lee moved to Lisbon"}}, pageLines(ev.ExtractionLog.Entries))
}

// When the loop falls back to the one-shot extraction, the page lines join the log saying so.
func TestCheckpointPages_FallbackKeepsItsReason(t *testing.T) {
	withExtractionLoop(t, 10)
	f := newPagesFixture(t, `{"memories":[{"content":"Dana Lee moved to Lisbon","scope":"User","confidence":"high","about":["Dana Lee"]}]}`,
		func(int) (int, string) {
			return http.StatusBadRequest, `{"error":{"message":"no tools","type":"invalid_request_error"}}`
		})
	ev := f.checkpoint(t)
	require.NotNil(t, ev.ExtractionLog)
	assert.Contains(t, ev.ExtractionLog.Error, "one-shot extraction ran instead")
	assert.Equal(t, []pageLine{{"Dana Lee", "created", "Dana Lee moved to Lisbon"}}, pageLines(ev.ExtractionLog.Entries))
}

// A page that cannot be written costs the page, never the memory or the checkpoint.
func TestCheckpointPages_PageFailureKeepsTheMemory(t *testing.T) {
	withExtractionLoopConfig(t, extractionLoopConfig{mode: extractionLoopForcedOff})
	f := newPagesFixture(t, `{"memories":[{"content":"Dana Lee moved to Lisbon","scope":"User","confidence":"high","about":["Dana Lee"]}]}`, nil)
	f.client.AgentEntity.Use(func(ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) { return nil, errors.New("db down") })
	})
	ev := f.checkpoint(t)
	require.Len(t, ev.CreatedMemories, 1)
	assert.Equal(t, "Dana Lee moved to Lisbon", ev.CreatedMemories[0].Content)
	assert.Empty(t, f.page(t, "Dana Lee"))
	require.NotNil(t, ev.ExtractionLog)
	assert.Equal(t, []pageLine{{"Dana Lee", "skipped", memorysave.ReasonWriteFailed}}, pageLines(ev.ExtractionLog.Entries))
}

func TestFileFactsUnderPages_SkipRules(t *testing.T) {
	external := models.MemoryOrigin{Provenance: models.MemoryProvenanceExternal, Speaker: "alice"}
	fact := storedFact{content: "Dana Lee moved to Lisbon", scope: "User", about: []string{"Dana Lee"}}
	tests := []struct {
		name      string
		sandboxed bool
		fact      storedFact
		want      []pageLine
	}{
		{name: "sandboxed chat", sandboxed: true, fact: fact},
		{name: "external memory", fact: storedFact{content: fact.content, scope: "User", about: fact.about, origin: external}},
		{name: "thread-scoped memory", fact: storedFact{content: fact.content, scope: "Chat", about: fact.about}},
		{name: "log entry", fact: storedFact{content: "Today Dana Lee moved", scope: "User", about: fact.about}},
		{name: "no subjects", fact: storedFact{content: fact.content, scope: "User"}},
		{name: "the assistant and the user", fact: storedFact{content: "Ada likes tea", scope: "User", about: []string{"Ada", "the user"}}},
		{name: "deleted by an agent", fact: storedFact{content: "Oslo is cold", scope: "User", about: []string{"Oslo"}},
			want: []pageLine{{"Oslo", "skipped", memorysave.ReasonDeleted}}},
		{name: "a fourth subject", fact: storedFact{content: "They met", scope: "User", about: []string{"A1", "B2", "C3", "D4"}},
			want: []pageLine{{"A1", "created", "They met"}, {"B2", "created", "They met"}, {"C3", "created", "They met"}, {"D4", "skipped", memorysave.ReasonTooMany}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPagesFixture(t, "", nil)
			ctx := context.Background()
			f.seedPage(t, "Oslo", "- A city")
			_, err := f.ds.ArchiveAgentEntity(ctx, f.userID, f.writer(), "Oslo")
			require.NoError(t, err)

			got := f.a.fileFactsUnderPages(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, tc.sandboxed, []storedFact{tc.fact})
			assert.Equal(t, tc.want, pageLines(got))
			created := 0
			for _, l := range tc.want {
				if l.action == "created" {
					created++
				}
			}
			_, total, err := f.ds.ListAgentEntities(ctx, f.userID, models.AgentEntityFilters{})
			require.NoError(t, err)
			assert.Equal(t, created, total)
		})
	}
}

// Only a new memory goes on pages: one folded into a stored memory is already known, and link
// members are each new.
func TestApplyMemoryCompactionPlan_ReturnsOnlyNewMemories(t *testing.T) {
	f := newPagesFixture(t, "", nil)
	stored := seedExtractionMemory(t, f.client, f.userID, "Dana lives in Lisbon")
	candidates := []memoryMergeCandidate{
		{Content: "Dana lives in Lisbon", Scope: "User", Confidence: "high", MemoryID: &stored.ID},
		{Content: "Dana now lives in Lisbon", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Dana"}},
		{Content: "Alex is a baker", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Alex"}},
		{Content: "Alex bakes", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Bakery"}},
		{Content: "Rex is a dog", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Rex"}},
		{Content: "Rex means home", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Home"}},
	}
	group := func(rel models.MemoryMergeRelation, text string, idx ...int) models.MemoryMergeGroupProposal {
		return models.MemoryMergeGroupProposal{MemberIndices: idx, Relation: rel, CanonicalContent: text, Scope: "User", Confidence: "high"}
	}
	plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{
		group(models.MemoryMergeRelationMerge, "Dana lives in Lisbon", 0, 1),
		group(models.MemoryMergeRelationMerge, "Alex is a baker", 2, 3),
		group(models.MemoryMergeRelationLink, "Rex", 4, 5),
	}, candidates)

	got, err := f.a.applyMemoryCompactionPlan(context.Background(), f.userID, f.chat.ID, f.chat.PersonalityID, plan, nil, false)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, "Alex is a baker", got[0].content)
	assert.Equal(t, []string{"Alex", "Bakery"}, got[0].about, "a merged fact keeps every member's subjects")
	assert.NotEqual(t, uuid.Nil, got[0].memoryID)
	assert.Equal(t, []string{"Rex"}, got[1].about)
	assert.Equal(t, []string{"Home"}, got[2].about)
}

// Two facts merged into one memory still reach every page they named between them, past the cap of
// three that one fact has.
func TestMergedFactsKeepAllTheirPages(t *testing.T) {
	f := newPagesFixture(t, "", nil)
	ctx := context.Background()
	plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{{
		MemberIndices: []int{0, 1}, Relation: models.MemoryMergeRelationMerge, CanonicalContent: "The choir met", Scope: "User", Confidence: "high",
	}}, []memoryMergeCandidate{
		{Content: "The choir met", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Dana", "Alex", "Rex"}},
		{Content: "The choir had a meeting", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Dana", "Oslo", "Kim"}},
	})
	facts, err := f.a.applyMemoryCompactionPlan(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, plan, nil, false)
	require.NoError(t, err)
	require.Len(t, facts, 1)

	got := pageLines(f.a.fileFactsUnderPages(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, false, facts))
	var want []pageLine
	for _, name := range []string{"Dana", "Alex", "Rex", "Oslo", "Kim"} {
		want = append(want, pageLine{name, "created", "The choir met"})
	}
	assert.Equal(t, want, got)
}

// Only a chat whose facts can reach pages is asked for subjects.
func TestExtractionAsksForSubjectsOnlyWherePagesApply(t *testing.T) {
	props := func(c *chatContext) map[string]interface{} {
		items := memoryExtractionSchemaFor(c)["properties"].(map[string]interface{})["memories"].(map[string]interface{})["items"].(map[string]interface{})
		return items["properties"].(map[string]interface{})
	}
	createProps := func(c *chatContext) map[string]interface{} {
		for _, s := range (&Agent{}).newExtractionToolbox(c).specs() {
			if s.Name == extractionCreateMemoryTool {
				return s.Properties
			}
		}
		return nil
	}
	external := extractionTestChat(false)
	external.memoryProvenance = models.MemoryProvenanceExternal
	for name, tc := range map[string]struct {
		c    *chatContext
		want bool
	}{"ordinary": {extractionTestChat(false), true}, "sandboxed": {extractionTestChat(true), false}, "relay": {external, false}} {
		_, schema := props(tc.c)["about"]
		_, tool := createProps(tc.c)["about"]
		assert.Equal(t, tc.want, schema, name+": one-shot schema")
		assert.Equal(t, tc.want, tool, name+": loop create_memory")
	}
	got, err := decodeExtractedMemories(extractionTestChat(false), []byte(`{"memories":[{"content":"x","scope":"User","confidence":"high","about":["Dana"]}]}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"Dana"}, got[0].About)
}

// Every way a memory is saved tells the model the same thing about naming subjects.
func TestAboutIsDescribedOnce(t *testing.T) {
	require.Equal(t, tools.CreateMemoryToolSpec.Properties["about"], extractionCreatePagedMemorySpec.Properties["about"])
	schema, err := json.Marshal(checkpointMemoryExtractionSchema)
	require.NoError(t, err)
	want, err := json.Marshal(tools.CreateMemoryAboutDescription)
	require.NoError(t, err)
	require.Contains(t, string(schema), strings.Trim(string(want), `"`))
	require.Contains(t, tools.CreateMemoryAboutDescription, "leave this out for Chat scope", "a Chat memory goes on no page")
}
