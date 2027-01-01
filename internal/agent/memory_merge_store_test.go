package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
)

// groupingModel makes the fixture's model answer every grouping call with groups, and returns the
// candidate lists it was sent.
func (f *pagesFixture) groupingModel(t *testing.T, groups ...models.MemoryMergeGroupProposal) *[]string {
	t.Helper()
	answer, err := json.Marshal(models.MemoryMergeGroupingResponse{Groups: groups})
	require.NoError(t, err)
	escaped, err := json.Marshal(string(answer))
	require.NoError(t, err)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		asked = append(asked, string(raw))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(responseTextJSONBody("resp_groups", strings.Trim(string(escaped), `"`))))
	}))
	t.Cleanup(srv.Close)
	f.a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	return &asked
}

// embeddingsFailFor makes the fixture's embedder refuse any text containing marker.
func (f *pagesFixture) embeddingsFailFor(t *testing.T, marker string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(raw), marker) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[]}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
	}))
	t.Cleanup(srv.Close)
	oai := openai.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
	f.a.memoryTool = tools.NewVectorStoreMemoryTool(f.ds, &oai, zap.NewNop())
}

func (f *pagesFixture) activeMemories(t *testing.T) []string {
	t.Helper()
	rows, err := f.client.Memory.Query().Where(entmemory.StatusEQ(entmemory.StatusActive)).All(context.Background())
	require.NoError(t, err)
	out := []string{}
	for _, m := range rows {
		out = append(out, m.Content)
	}
	return out
}

func mergeGroup(relation models.MemoryMergeRelation, text string, members ...int) models.MemoryMergeGroupProposal {
	return models.MemoryMergeGroupProposal{MemberIndices: members, Relation: relation, CanonicalContent: text, Scope: "User", Confidence: "high"}
}

// The context a turn was built with still names a memory that was archived or edited since. The merge
// step must not fold a new fact into the archived one, and must judge the edited one by its new text
// and confidence.
func TestCompactMemoriesFromCheckpoint_ReadsStoredMemoriesAgain(t *testing.T) {
	ctx := withTestUtilityModels(context.Background())
	for _, archived := range []bool{true, false} {
		f := newPagesFixture(t, "", nil)
		stored := seedExtractionMemory(t, f.client, f.userID, "Lives in Berlin")
		if archived {
			require.NoError(t, f.client.Memory.UpdateOneID(stored.ID).SetStatus(entmemory.StatusInactive).Exec(ctx))
		} else {
			require.NoError(t, f.client.Memory.UpdateOneID(stored.ID).SetContent("Lives in Hamburg").
				SetConfidence(models.MemoryConfidenceLow.Float()).Exec(ctx))
		}
		asked := f.groupingModel(t, mergeGroup(models.MemoryMergeRelationMerge, "Lives in Munich", 0, 1))
		built := &provider.ModelContext{MemoryRefs: []provider.ContextMemoryRef{{MemoryID: stored.ID.String(), Content: "Lives in Berlin", Scope: "User"}}}

		_, err := f.a.compactMemoriesFromCheckpoint(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, built, &chatContext{chat: f.chat},
			[]models.ExtractedMemory{{Content: "Lives in Munich", Scope: "User", Confidence: "high"}}, nil)
		require.NoError(t, err)

		if archived {
			require.Equal(t, []string{"Lives in Munich"}, f.activeMemories(t))
			require.Empty(t, *asked, "with the archived memory gone there is nothing to group")
			continue
		}
		require.Len(t, *asked, 1)
		require.Contains(t, (*asked)[0], "Lives in Hamburg")
		require.NotContains(t, (*asked)[0], "Lives in Berlin")
		require.Regexp(t, `Lives in Hamburg[^\n]*\[confidence=low\]`, strings.ReplaceAll((*asked)[0], `\n`, "\n"))
	}
}

// If the memory to fold into is archived in the moment before the write, the new facts are stored on
// their own, in their own words and with their own subjects.
func TestApplyMemoryCompactionPlan_StoresNewFactsWhenTheSurvivorIsGone(t *testing.T) {
	f := newPagesFixture(t, "", nil)
	ctx := context.Background()
	stored := seedExtractionMemory(t, f.client, f.userID, "Lives in Berlin")
	plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{
		mergeGroup(models.MemoryMergeRelationMerge, "Moved from Berlin to Munich, where Dana works", 0, 1, 2),
	}, []memoryMergeCandidate{
		{Content: "Lives in Berlin", Scope: "User", Confidence: "high", MemoryID: &stored.ID},
		{Content: "Lives in Munich", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Munich"}},
		{Content: "Dana works in Munich", Scope: "User", Confidence: "high", IsNew: true, About: []string{"Dana"}},
	})
	require.NoError(t, f.client.Memory.UpdateOneID(stored.ID).SetStatus(entmemory.StatusInactive).Exec(ctx))

	facts, err := f.a.applyMemoryCompactionPlan(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, plan, nil, false)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"Lives in Munich", "Dana works in Munich"}, f.activeMemories(t))
	require.Len(t, facts, 2)
	require.Equal(t, []string{"Munich"}, facts[0].about)
	require.Equal(t, []string{"Dana"}, facts[1].about)
}

// Whatever a sandboxed chat's plan says, its folds and links leave the account's memories alone and
// what it stores stays in the chat. An ordinary chat's same plan reaches them.
func TestApplyMemoryCompactionPlan_ConfinesASandboxedChat(t *testing.T) {
	ctx := context.Background()
	heard := models.MemoryOrigin{Provenance: models.MemoryProvenanceExternal, Speaker: "alice"}
	for _, sandboxed := range []bool{true, false} {
		f := newPagesFixture(t, "", nil)
		folded := seedExtractionMemory(t, f.client, f.userID, "Lives in Berlin")
		linked := seedExtractionMemory(t, f.client, f.userID, "Likes tea")
		plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{
			mergeGroup(models.MemoryMergeRelationMerge, "Lives in Berlin", 0, 1),
			mergeGroup(models.MemoryMergeRelationLink, "tastes", 2, 3),
			mergeGroup(models.MemoryMergeRelationMerge, "Has a cat", 4),
		}, []memoryMergeCandidate{
			{Content: "Lives in Berlin", Scope: "User", Confidence: "high", MemoryID: &folded.ID},
			{Content: "lives in berlin", Scope: "User", Confidence: "high", IsNew: true, Origin: heard},
			{Content: "Likes tea", Scope: "User", Confidence: "high", MemoryID: &linked.ID},
			{Content: "Likes cake", Scope: "User", Confidence: "high", IsNew: true, Origin: heard},
			{Content: "Has a cat", Scope: "User", Confidence: "high", IsNew: true, Origin: heard},
		})

		_, err := f.a.applyMemoryCompactionPlan(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, plan, nil, sandboxed)

		foldedNow, linkedNow := f.client.Memory.GetX(ctx, folded.ID), f.client.Memory.GetX(ctx, linked.ID)
		created := f.client.Memory.Query().Where(entmemory.Content("Has a cat")).OnlyX(ctx)
		require.EqualValues(t, models.MemoryProvenanceExternal, created.Provenance, "a new memory keeps where it came from")
		if sandboxed {
			require.ErrorIs(t, err, datastore.ErrMemoryOutsideChat)
			require.Equal(t, entmemory.ScopeChat, created.Scope)
			require.Nil(t, foldedNow.ChainMetadata)
			require.Nil(t, linkedNow.LinkGroupID)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, entmemory.ScopeUser, created.Scope)
		require.NotNil(t, foldedNow.ChainMetadata)
		require.EqualValues(t, models.MemoryProvenanceExternal, foldedNow.Provenance)
		require.NotNil(t, linkedNow.LinkGroupID)
	}
}

// The grouping model is asked to put each candidate in exactly one group. When it does not, every new
// fact is still stored once and nothing else is.
func TestInferMemoryMergeGroups_StoresEveryFactOnceWhateverTheGrouping(t *testing.T) {
	merge, link := models.MemoryMergeRelationMerge, models.MemoryMergeRelationLink
	cases := map[string]struct {
		groups []models.MemoryMergeGroupProposal
		want   []string
	}{
		"a fact in two groups": {
			[]models.MemoryMergeGroupProposal{mergeGroup(merge, "Tea and cake", 0, 1), mergeGroup(merge, "Cake and jazz", 1, 2)},
			[]string{"Tea and cake", "Likes jazz"},
		},
		"a fact twice in one link": {
			[]models.MemoryMergeGroupProposal{mergeGroup(link, "tastes", 0, 0, 1), mergeGroup(merge, "", 2)},
			[]string{"Likes tea", "Likes cake", "Likes jazz"},
		},
		"a link of one": {
			[]models.MemoryMergeGroupProposal{mergeGroup(link, "tastes", 0), mergeGroup(merge, "", 1), mergeGroup(merge, "", 2)},
			[]string{"Likes tea", "Likes cake", "Likes jazz"},
		},
		"a group of nothing": {
			[]models.MemoryMergeGroupProposal{mergeGroup(merge, "Invented"), mergeGroup(merge, "", 0), mergeGroup(merge, "", 1), mergeGroup(merge, "", 2)},
			[]string{"Likes tea", "Likes cake", "Likes jazz"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newPagesFixture(t, "", nil)
			f.groupingModel(t, tc.groups...)
			_, err := f.a.compactMemoriesFromCheckpoint(withTestUtilityModels(context.Background()), f.userID, f.chat.ID, f.chat.PersonalityID, nil, &chatContext{chat: f.chat},
				[]models.ExtractedMemory{{Content: "Likes tea", Scope: "User"}, {Content: "Likes cake", Scope: "User"}, {Content: "Likes jazz", Scope: "User"}}, nil)
			require.NoError(t, err)
			require.ElementsMatch(t, tc.want, f.activeMemories(t))
		})
	}
}

// Facts that could not be stored are reported, and don't take their group's other facts with them.
func TestCompactMemoriesFromCheckpoint_ReportsWhatItCouldNotStore(t *testing.T) {
	f := newPagesFixture(t, "", nil)
	f.groupingModel(t, mergeGroup(models.MemoryMergeRelationLink, "tastes", 0, 1))
	f.embeddingsFailFor(t, "cake")
	_, err := f.a.compactMemoriesFromCheckpoint(withTestUtilityModels(context.Background()), f.userID, f.chat.ID, f.chat.PersonalityID, nil, &chatContext{chat: f.chat},
		[]models.ExtractedMemory{{Content: "Likes tea", Scope: "User"}, {Content: "Likes cake", Scope: "User"}}, nil)
	require.ErrorIs(t, err, errMemoriesNotStored)
	require.Equal(t, []string{"Likes tea"}, f.activeMemories(t))
}

// A new fact folded into a stored memory is lost too when the new wording can't be embedded, because the
// stored memory keeps its old text. One that adds nothing to that text isn't.
func TestCompactMemoriesFromCheckpoint_ReportsAFactItsSurvivorCouldNotTakeIn(t *testing.T) {
	for canonical, lost := range map[string]bool{"Lives in Munich, moved from Berlin": true, "Lives in Berlin": false} {
		f := newPagesFixture(t, "", nil)
		stored := seedExtractionMemory(t, f.client, f.userID, "Lives in Berlin")
		f.groupingModel(t, mergeGroup(models.MemoryMergeRelationMerge, canonical, 0, 1))
		f.embeddingsFailFor(t, "Lives in")
		built := &provider.ModelContext{MemoryRefs: []provider.ContextMemoryRef{{MemoryID: stored.ID.String(), Content: "Lives in Berlin", Scope: "User"}}}
		_, err := f.a.compactMemoriesFromCheckpoint(withTestUtilityModels(context.Background()), f.userID, f.chat.ID, f.chat.PersonalityID, built, &chatContext{chat: f.chat},
			[]models.ExtractedMemory{{Content: "Lives in Munich", Scope: "User"}}, nil)
		require.Equal(t, lost, errors.Is(err, errMemoriesNotStored), "%s: %v", canonical, err)
		require.Equal(t, []string{"Lives in Berlin"}, f.activeMemories(t))
	}
}

// A checkpoint that is itself cut short saves no summary, so its messages come round again and no
// memory is lost.
func TestCompactMemoriesFromCheckpoint_ACutShortCheckpointLosesNothing(t *testing.T) {
	f := newPagesFixture(t, "", nil)
	ctx, cancel := context.WithCancel(withTestUtilityModels(context.Background()))
	cancel()
	_, err := f.a.compactMemoriesFromCheckpoint(ctx, f.userID, f.chat.ID, f.chat.PersonalityID, nil, &chatContext{chat: f.chat},
		[]models.ExtractedMemory{{Content: "Likes tea", Scope: "User"}}, nil)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, errMemoriesNotStored)
}

// A single call that timed out while the checkpoint went on lost its memories like any other failure.
func TestBackgroundRun_NoticesMemoriesLostToACallTimeout(t *testing.T) {
	t.Parallel()
	_, run := withBackgroundRun(context.Background())
	run.step(models.BackgroundStepMemory, fmt.Errorf("%w: %w", errMemoriesNotStored, &provider.CallTimeoutError{}))
	out := run.outcome()
	require.Len(t, out.Failed, 1)
	require.Equal(t, models.BackgroundNoticeMemoriesNotSaved, out.Failed[0].Code)
}

// A checkpoint whose memories could not be stored tells the account so, and the notice clears once a
// later one stores them.
func TestCheckpoint_NoticesMemoriesThatWereNotStored(t *testing.T) {
	f := newPagesFixture(t, `{"memories":[{"content":"Likes tea","scope":"User","confidence":"high"}]}`, nil)
	working := f.a.memoryTool
	f.embeddingsFailFor(t, "tea")
	ctx := context.Background()
	run := func() []models.BackgroundNotice {
		reply, err := f.ds.CreateChatMessage(ctx, f.userID, models.ChatMessage{ChatID: f.chat.ID, Message: "noted", Origin: models.MessageOriginAssistant})
		require.NoError(t, err)
		user := &models.ChatMessage{ChatID: f.chat.ID, Message: "news", Origin: models.MessageOriginUser}
		f.a.withBackgroundNotices(withTestUtilityModels(ctx), f.userID, f.chat.ID, func(ctx context.Context) {
			f.a.runCheckpointClaude(ctx, f.userID, user, reply, &chatContext{chat: f.chat}, 1, &provider.ModelContext{}, "test")
		})
		notices, err := f.ds.ListBackgroundNotices(ctx, f.userID, f.chat.ID)
		require.NoError(t, err)
		return notices
	}

	notices := run()
	require.Len(t, notices, 1)
	require.Equal(t, models.BackgroundStepMemory, notices[0].Step)
	require.Equal(t, models.BackgroundNoticeMemoriesNotSaved, notices[0].Code)

	f.a.memoryTool = working
	require.Empty(t, run())
}

// Memories lost for want of a key name the provider, which the account can act on.
func TestBackgroundNoticeFor_UnsavedMemoriesNameAMissingKey(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("%w: %w", errMemoriesNotStored, &providerkeys.NotConfiguredError{Provider: models.ModelProviderOpenAI})
	n, ok := backgroundNoticeFor(models.BackgroundStepMemory, err)
	require.True(t, ok)
	require.Equal(t, models.BackgroundNoticeProviderNotConfigured, n.Code)
}
