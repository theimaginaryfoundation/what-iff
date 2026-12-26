package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// TestSalvageMemoryMergeGroups_Truncated pins the truncation safety net: a grouping response cut off
// mid-array (as happens when the merger blows MaxOutputTokens) still yields every complete group
// object, dropping only the incomplete tail.
func TestSalvageMemoryMergeGroups_Truncated(t *testing.T) {
	// Two complete groups, then a third object cut off mid-string — exactly what a token-limit
	// truncation produces.
	raw := `{"groups":[` +
		`{"member_indices":[0],"relation":"merge","canonical_content":"","scope":"User","confidence":"medium"},` +
		`{"member_indices":[1,2],"relation":"merge","canonical_content":"Folded fact","scope":"User","confidence":"high"},` +
		`{"member_indices":[3],"relation":"merge","canonical_content":"never fini`

	groups := salvageMemoryMergeGroups(raw)
	require.Len(t, groups, 2, "the two complete groups survive; the truncated third is dropped")
	require.Equal(t, []int{0}, groups[0].MemberIndices)
	require.Equal(t, []int{1, 2}, groups[1].MemberIndices)
	require.Equal(t, "Folded fact", groups[1].CanonicalContent)
}

func TestSalvageMemoryMergeGroups_NotJSON(t *testing.T) {
	require.Nil(t, salvageMemoryMergeGroups("totally not json"))
	require.Nil(t, salvageMemoryMergeGroups(""))
}

// TestBackfillCanonicalContent fills singleton canonical_content (now emitted empty to shrink
// output) from the member, since persistence drops empty-content groups.
func TestBackfillCanonicalContent(t *testing.T) {
	id := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Prefers dark mode", Scope: "User", MemoryID: &id},
		{Content: "Drinks tea", Scope: "User", IsNew: true},
	}
	groups := []models.MemoryMergeGroupProposal{
		{MemberIndices: []int{0}, Relation: models.MemoryMergeRelationMerge, CanonicalContent: "", Scope: "User"},
		{MemberIndices: []int{1}, Relation: models.MemoryMergeRelationMerge, CanonicalContent: "Explicit canonical", Scope: "User"},
	}
	backfillCanonicalContent(groups, candidates)
	require.Equal(t, "Prefers dark mode", groups[0].CanonicalContent, "empty singleton canonical is filled from its member")
	require.Equal(t, "Explicit canonical", groups[1].CanonicalContent, "non-empty canonical is left untouched")
}

// TestEnsureAllCandidatesCovered guarantees a candidate the inference omitted (e.g. dropped by a
// salvaged truncation) is still processed — critical for a freshly extracted memory that must be
// created rather than silently lost.
func TestEnsureAllCandidatesCovered(t *testing.T) {
	existingID := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Existing covered", Scope: "User", MemoryID: &existingID},
		{Content: "New dropped by truncation", Scope: "User", IsNew: true},
	}
	// The inference only returned a group for index 0; index 1 (a new memory) was dropped.
	groups := []models.MemoryMergeGroupProposal{
		{MemberIndices: []int{0}, Relation: models.MemoryMergeRelationMerge, CanonicalContent: "Existing covered", Scope: "User"},
	}
	covered := ensureAllCandidatesCovered(groups, candidates)
	require.Len(t, covered, 2, "a group is added for the uncovered new candidate")

	var sawNew bool
	for _, g := range covered {
		for _, idx := range g.MemberIndices {
			if idx == 1 {
				sawNew = true
				require.Equal(t, "New dropped by truncation", g.CanonicalContent)
			}
		}
	}
	require.True(t, sawNew, "the dropped new memory is now covered so it will still be created")
}

// TestEnsureAllCandidatesCovered_NoGaps is a no-op when everything is already covered.
func TestEnsureAllCandidatesCovered_NoGaps(t *testing.T) {
	candidates := []memoryMergeCandidate{{Content: "a", Scope: "User"}, {Content: "b", Scope: "User"}}
	groups := []models.MemoryMergeGroupProposal{
		{MemberIndices: []int{0, 1}, Relation: models.MemoryMergeRelationMerge, CanonicalContent: "a", Scope: "User"},
	}
	require.Len(t, ensureAllCandidatesCovered(groups, candidates), 1)
}

// TestSalvageScalesToManyGroups is a light guard that salvage handles a large complete array.
func TestSalvageScalesToManyGroups(t *testing.T) {
	raw := `{"groups":[`
	for i := 0; i < 100; i++ {
		if i > 0 {
			raw += ","
		}
		raw += fmt.Sprintf(`{"member_indices":[%d],"relation":"merge","canonical_content":"","scope":"User","confidence":"medium"}`, i)
	}
	raw += `]}`
	require.Len(t, salvageMemoryMergeGroups(raw), 100)
}

func TestSourceMembersForGroup(t *testing.T) {
	liveID := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Prefers dark mode", Scope: "User", Confidence: models.MemoryConfidenceHigh, MemoryID: &liveID},
		{Content: "User likes dark mode", Scope: "User", Confidence: models.MemoryConfidenceMedium, IsNew: true},
	}
	group := models.MemoryMergeGroupProposal{
		MemberIndices:    []int{0, 1},
		CanonicalContent: "Prefers dark mode",
		Scope:            "User",
		Confidence:       models.MemoryConfidenceMedium,
	}

	members := sourceMembersForGroup(group, candidates)
	require.Len(t, members, 2)
	require.Equal(t, liveID, *members[0].MemoryID)
	require.False(t, members[0].IsNew)
	require.True(t, members[1].IsNew)
	require.Equal(t, "User likes dark mode", members[1].Content)
}

func TestPlanMemoryCompaction_PartitionsMergeAndLink(t *testing.T) {
	liveA := uuid.New()
	liveB := uuid.New()
	liveC := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Prefers dark mode", Scope: "User", Confidence: models.MemoryConfidenceHigh, MemoryID: &liveA},
		{Content: "Likes dark UI", Scope: "User", Confidence: models.MemoryConfidenceMedium, IsNew: true},
		{Content: "Incident: pager woke me", Scope: "User", Confidence: models.MemoryConfidenceHigh, MemoryID: &liveB},
		{Content: "Felt exhausted after the page", Scope: "User", Confidence: models.MemoryConfidenceMedium, MemoryID: &liveC},
		{Content: "Already stored singleton", Scope: "Chat", Confidence: models.MemoryConfidenceMedium, MemoryID: &liveA},
	}

	groups := []models.MemoryMergeGroupProposal{
		{
			MemberIndices:    []int{0, 1},
			Relation:         models.MemoryMergeRelationMerge,
			CanonicalContent: "Prefers dark mode",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		},
		{
			MemberIndices:    []int{2, 3},
			Relation:         models.MemoryMergeRelationLink,
			CanonicalContent: "on-call incident",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		},
		{
			MemberIndices:    []int{4},
			Relation:         models.MemoryMergeRelationMerge,
			CanonicalContent: "Already stored singleton",
			Scope:            "Chat",
			Confidence:       models.MemoryConfidenceMedium,
		},
	}

	plan := planMemoryCompaction(groups, candidates)

	require.Len(t, plan.Folds, 1, "singleton already-stored merge should be filtered as no-op")
	require.Equal(t, "Prefers dark mode", plan.Folds[0].Group.CanonicalContent)
	require.NotNil(t, plan.Folds[0].SurvivorID)
	require.Equal(t, liveA, *plan.Folds[0].SurvivorID)
	require.Empty(t, plan.Folds[0].AbsorbIDs)
	require.False(t, plan.Folds[0].NeedsEmbedding)
	require.Equal(t, 2, plan.Folds[0].DuplicatesFolded)

	require.Len(t, plan.Links, 1)
	require.Equal(t, "on-call incident", plan.Links[0].Group.CanonicalContent)
	require.ElementsMatch(t, []uuid.UUID{liveB, liveC}, plan.Links[0].ExistingIDs)
	require.Empty(t, plan.Links[0].NewMembers)
}

func TestPlanMemoryCompaction_LinkWithNewMembers(t *testing.T) {
	liveID := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Technical: retry with backoff", Scope: "User", Confidence: models.MemoryConfidenceHigh, MemoryID: &liveID},
		{Content: "Emotional: felt stuck debugging", Scope: "User", Confidence: models.MemoryConfidenceMedium, IsNew: true},
	}
	groups := []models.MemoryMergeGroupProposal{
		{
			MemberIndices:    []int{0, 1},
			Relation:         models.MemoryMergeRelationLink,
			CanonicalContent: "debug stubbornness",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		},
	}

	plan := planMemoryCompaction(groups, candidates)
	require.Empty(t, plan.Folds)
	require.Len(t, plan.Links, 1)
	require.Equal(t, []uuid.UUID{liveID}, plan.Links[0].ExistingIDs)
	require.Len(t, plan.Links[0].NewMembers, 1)
	require.Equal(t, "Emotional: felt stuck debugging", plan.Links[0].NewMembers[0].Content)
}

func TestPlanMemoryCompaction_CreateNeedsEmbedding(t *testing.T) {
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User", Confidence: models.MemoryConfidenceMedium, IsNew: true},
		{Content: "Prefers tea over coffee", Scope: "User", Confidence: models.MemoryConfidenceHigh, IsNew: true},
	}
	groups := []models.MemoryMergeGroupProposal{
		{
			MemberIndices:    []int{0, 1},
			Relation:         models.MemoryMergeRelationMerge,
			CanonicalContent: "Prefers tea over coffee",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		},
	}

	plan := planMemoryCompaction(groups, candidates)
	require.Len(t, plan.Folds, 1)
	require.Nil(t, plan.Folds[0].SurvivorID)
	require.True(t, plan.Folds[0].NeedsEmbedding)
	require.Empty(t, plan.Links)
}

// A fold whose canonical phrasing differs from the survivor's content needs an embedding of the
// canonical content so the datastore can rewrite and re-embed the survivor (#249). A difference in
// case or whitespace alone does not.
func TestPlanMemoryCompaction_SurvivorRewriteNeedsEmbedding(t *testing.T) {
	survivorID := uuid.New()
	absorbedID := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User", Confidence: models.MemoryConfidenceMedium, MemoryID: &survivorID},
		{Content: "Drinks oolong most mornings", Scope: "User", Confidence: models.MemoryConfidenceHigh, MemoryID: &absorbedID},
	}
	cases := []struct {
		canonical string
		want      bool
	}{
		{canonical: "Likes tea, especially oolong in the morning", want: true},
		{canonical: "  likes   TEA ", want: false},
	}
	for _, tc := range cases {
		plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{{
			MemberIndices:    []int{0, 1},
			Relation:         models.MemoryMergeRelationMerge,
			CanonicalContent: tc.canonical,
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		}}, candidates)
		require.Len(t, plan.Folds, 1)
		require.Equal(t, survivorID, *plan.Folds[0].SurvivorID)
		require.Equal(t, tc.want, plan.Folds[0].NeedsEmbedding, tc.canonical)
	}
}

// The datastore never rewords a starred survivor, so the planner does not pay for an embedding of
// the canonical content when it can see the survivor is starred.
func TestPlanMemoryCompaction_StarredSurvivorSkipsEmbedding(t *testing.T) {
	survivorID := uuid.New()
	absorbedID := uuid.New()
	live := []*models.Memory{
		{ID: survivorID, Content: "Likes tea", Scope: "User", Confidence: 0.6, Starred: true},
		{ID: absorbedID, Content: "Drinks oolong most mornings", Scope: "User", Confidence: 0.6},
	}
	candidates := buildMemoryMergeCandidates(nil, live, nil)
	require.Len(t, candidates, 2)
	require.True(t, candidates[0].Starred)

	plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{{
		MemberIndices:    []int{0, 1},
		Relation:         models.MemoryMergeRelationMerge,
		CanonicalContent: "Likes tea, especially oolong in the morning",
		Scope:            "User",
		Confidence:       models.MemoryConfidenceHigh,
	}}, candidates)
	require.Len(t, plan.Folds, 1)
	require.Equal(t, survivorID, *plan.Folds[0].SurvivorID)
	require.False(t, plan.Folds[0].NeedsEmbedding)
}

// Singleton new extractions still plan as folds so PersistMemoryMergeGroup can create the row and
// attach it to compaction.created_memories (no merge event).
func TestStandaloneNewExtractionStillPlansAsFold(t *testing.T) {
	plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{
		{
			MemberIndices:    []int{0},
			Relation:         models.MemoryMergeRelationMerge,
			CanonicalContent: "Prefers tea",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceMedium,
		},
	}, []memoryMergeCandidate{
		{Content: "Prefers tea", Scope: "User", Confidence: models.MemoryConfidenceMedium, IsNew: true},
	})

	require.Len(t, plan.Folds, 1)
	require.Nil(t, plan.Folds[0].SurvivorID)
	require.Empty(t, plan.Folds[0].AbsorbIDs)
	require.Len(t, plan.Folds[0].SourceMembers, 1)
	require.True(t, plan.Folds[0].SourceMembers[0].IsNew)
	require.Equal(t, 1, plan.Folds[0].DuplicatesFolded)
}

func TestPlanMemoryCompaction_LinkDropsCrossScopeAndOutOfRange(t *testing.T) {
	liveID := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "User fact", Scope: "User", Confidence: models.MemoryConfidenceHigh, MemoryID: &liveID},
		{Content: "Chat fact", Scope: "Chat", Confidence: models.MemoryConfidenceMedium, IsNew: true},
	}
	groups := []models.MemoryMergeGroupProposal{
		{
			MemberIndices:    []int{0, 1},
			Relation:         models.MemoryMergeRelationLink,
			CanonicalContent: "mixed scopes",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		},
		{
			MemberIndices:    []int{99, 100},
			Relation:         models.MemoryMergeRelationLink,
			CanonicalContent: "all invalid",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceMedium,
		},
	}

	plan := planMemoryCompaction(groups, candidates)
	require.Empty(t, plan.Folds)
	require.Empty(t, plan.Links, "cross-scope and out-of-range link groups should be dropped")
}

func TestPlanMemoryCompaction_LinkAllNewMembers(t *testing.T) {
	candidates := []memoryMergeCandidate{
		{Content: "Technical angle", Scope: "User", Confidence: models.MemoryConfidenceHigh, IsNew: true},
		{Content: "Emotional angle", Scope: "User", Confidence: models.MemoryConfidenceMedium, IsNew: true},
	}
	groups := []models.MemoryMergeGroupProposal{
		{
			MemberIndices:    []int{0, 1},
			Relation:         models.MemoryMergeRelationLink,
			CanonicalContent: "same event two angles",
			Scope:            "User",
			Confidence:       models.MemoryConfidenceHigh,
		},
	}

	plan := planMemoryCompaction(groups, candidates)
	require.Empty(t, plan.Folds)
	require.Len(t, plan.Links, 1)
	require.Empty(t, plan.Links[0].ExistingIDs)
	require.Len(t, plan.Links[0].NewMembers, 2)
}

// --- formatMemoryMergeCandidateList ---

func TestFormatMemoryMergeCandidateList(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	candidates := []memoryMergeCandidate{
		{Content: "Prefers dark mode", Scope: "User", MemoryID: &id},
		{Content: "Drinks tea", Scope: "Chat", IsNew: true},
	}
	out := formatMemoryMergeCandidateList(candidates)
	require.Contains(t, out, "0. Prefers dark mode [memory_id="+id.String()+"] [scope=User]")
	require.Contains(t, out, "1. Drinks tea [new] [scope=Chat]")
}

func TestFormatMemoryMergeCandidateList_Empty(t *testing.T) {
	t.Parallel()
	require.Equal(t, "", formatMemoryMergeCandidateList(nil))
}

// --- fallbackExactMergeGroups ---

func TestFallbackExactMergeGroups_Empty(t *testing.T) {
	t.Parallel()
	require.Nil(t, fallbackExactMergeGroups(nil))
}

func TestFallbackExactMergeGroups_GroupsExactDuplicates(t *testing.T) {
	t.Parallel()
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User", Confidence: models.MemoryConfidenceMedium},
		{Content: "likes tea", Scope: "User", Confidence: models.MemoryConfidenceLow},
		{Content: "Different fact", Scope: "User", Confidence: models.MemoryConfidenceHigh},
	}
	groups := fallbackExactMergeGroups(candidates)
	require.Len(t, groups, 2, "case-insensitive duplicate content collapses to one group")
	for _, g := range groups {
		if len(g.MemberIndices) == 2 {
			require.Equal(t, models.MemoryConfidenceMedium, g.Confidence, "the highest confidence is kept")
		}
	}
}

// --- inferMemoryMergeGroupsOnModel ---

// Merging runs on its role's model, whichever provider that is: without one chosen, the call
// fails as not set rather than for want of an OpenAI client.
func TestInferMemoryMergeGroupsOnModel_NotSetReturnsError(t *testing.T) {
	t.Parallel()
	a := &Agent{logger: zap.NewNop()}
	_, err := a.inferMemoryMergeGroupsOnModel(context.Background(), uuid.New(), "", []memoryMergeCandidate{{Content: "a"}, {Content: "b"}})
	require.ErrorIs(t, err, ErrUtilityRoleNotSet)
}

func TestInferMemoryMergeGroupsOnModel_ProviderErrorIsReturned(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{{Content: "Likes tea", Scope: "User"}}
	_, err := a.inferMemoryMergeGroupsOnModel(context.Background(), uuid.New(), "persona", candidates)
	require.Error(t, err)
}

func TestInferMemoryMergeGroupsOnModel_TruncatedJSONIsSalvaged(t *testing.T) {
	t.Parallel()
	raw := `{\"groups\":[{\"member_indices\":[0],\"relation\":\"merge\",\"canonical_content\":\"\",\"scope\":\"User\",\"confidence\":\"medium\"},{\"member_indices\":[1],\"relation\":\"merge\",\"canonical_content\":\"never fini`
	srv := jsonResponsesServer(t, responseTextJSONBody("resp_1", raw))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User"},
		{Content: "Likes coffee", Scope: "User"},
	}
	groups, err := a.inferMemoryMergeGroupsOnModel(withTestUtilityModels(context.Background()), uuid.New(), "", candidates)
	require.NoError(t, err)
	require.Len(t, groups, 1, "only the complete group survives salvage")
}

func TestInferMemoryMergeGroupsOnModel_UnparsableNonJSONReturnsError(t *testing.T) {
	t.Parallel()
	srv := jsonResponsesServer(t, responseTextJSONBody("resp_1", "not valid json at all"))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{{Content: "Likes tea", Scope: "User"}, {Content: "Enjoys tea", Scope: "User"}}
	_, err := a.inferMemoryMergeGroupsOnModel(withTestUtilityModels(context.Background()), uuid.New(), "persona", candidates)
	require.ErrorContains(t, err, "parse memory merge grouping")
}

func TestInferMemoryMergeGroupsOnModel_SuccessParsesGroups(t *testing.T) {
	t.Parallel()
	raw := `{\"groups\":[{\"member_indices\":[0,1],\"relation\":\"merge\",\"canonical_content\":\"Likes tea\",\"scope\":\"User\",\"confidence\":\"medium\"}]}`
	srv := jsonResponsesServer(t, responseTextJSONBody("resp_1", raw))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User"},
		{Content: "Likes tea a lot", Scope: "User"},
	}
	groups, err := a.inferMemoryMergeGroupsOnModel(withTestUtilityModels(context.Background()), uuid.New(), "", candidates)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Equal(t, []int{0, 1}, groups[0].MemberIndices)
}

// --- inferMemoryMergeGroups ---

func TestInferMemoryMergeGroups_ZeroOrOneCandidateUsesFallback(t *testing.T) {
	t.Parallel()
	a := &Agent{logger: zap.NewNop()}
	require.Nil(t, a.inferMemoryMergeGroups(context.Background(), uuid.New(), "", nil))

	candidates := []memoryMergeCandidate{{Content: "Solo fact", Scope: "User"}}
	groups := a.inferMemoryMergeGroups(context.Background(), uuid.New(), "", candidates)
	require.Len(t, groups, 1)
	require.Equal(t, "Solo fact", groups[0].CanonicalContent)
}

func TestInferMemoryMergeGroups_ProviderErrorFallsBackToExact(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User"},
		{Content: "likes tea", Scope: "User"},
	}
	groups := a.inferMemoryMergeGroups(context.Background(), uuid.New(), "", candidates)
	require.Len(t, groups, 1, "exact-content fallback collapses the duplicate pair")
}

func TestInferMemoryMergeGroups_EmptyGroupsFallsBackToExact(t *testing.T) {
	t.Parallel()
	srv := jsonResponsesServer(t, responseTextJSONBody("resp_1", `{\"groups\":[]}`))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User"},
		{Content: "Likes coffee", Scope: "User"},
	}
	groups := a.inferMemoryMergeGroups(context.Background(), uuid.New(), "", candidates)
	require.Len(t, groups, 2, "distinct facts fall back to two singleton exact-merge groups")
}

func TestInferMemoryMergeGroups_SuccessFiltersAndBackfillsAndCovers(t *testing.T) {
	t.Parallel()
	// Group covers only index 0 with an empty canonical_content singleton; index 1 (a distinct
	// candidate) is left uncovered by the model and must be picked up by the completeness net.
	raw := `{\"groups\":[{\"member_indices\":[0],\"relation\":\"merge\",\"canonical_content\":\"\",\"scope\":\"User\",\"confidence\":\"medium\"}]}`
	srv := jsonResponsesServer(t, responseTextJSONBody("resp_1", raw))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User"},
		{Content: "Likes coffee", Scope: "User"},
	}
	groups := a.inferMemoryMergeGroups(context.Background(), uuid.New(), "", candidates)
	require.Len(t, groups, 2)
	require.Equal(t, "Likes tea", groups[0].CanonicalContent, "empty singleton canonical is backfilled from its member")
	require.Equal(t, "Likes coffee", groups[1].CanonicalContent, "the model-omitted candidate is covered by the completeness net")
}

// --- group confidence ---

func TestResolveGroupConfidence(t *testing.T) {
	t.Parallel()
	const low, medium, high = models.MemoryConfidenceLow, models.MemoryConfidenceMedium, models.MemoryConfidenceHigh
	cases := []struct {
		name        string
		members     []models.MemoryConfidence
		answer      models.MemoryConfidence
		want        models.MemoryConfidence
		wantLowered bool
	}{
		{name: "corroboration keeps the highest", members: []models.MemoryConfidence{medium, high}, answer: high, want: high},
		{name: "the model cannot raise above the highest", members: []models.MemoryConfidence{low, medium}, answer: high, want: medium},
		{name: "an answer below the highest is a downgrade", members: []models.MemoryConfidence{high, medium}, answer: low, want: low, wantLowered: true},
		{name: "a memory on its own keeps its confidence", members: []models.MemoryConfidence{high}, answer: medium, want: high},
		{name: "no answer keeps the highest", members: []models.MemoryConfidence{low, medium}, answer: "", want: medium},
		{name: "an unknown member does not count", members: []models.MemoryConfidence{"", low}, answer: medium, want: low},
		{name: "nothing known stays unknown", members: []models.MemoryConfidence{"", ""}, answer: low, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var candidates []memoryMergeCandidate
			group := models.MemoryMergeGroupProposal{Relation: models.MemoryMergeRelationMerge, Confidence: tc.answer}
			for i, c := range tc.members {
				candidates = append(candidates, memoryMergeCandidate{Content: "fact", Scope: "User", Confidence: c})
				group.MemberIndices = append(group.MemberIndices, i)
			}
			groups := []models.MemoryMergeGroupProposal{group}
			resolveGroupConfidence(groups, candidates)
			require.Equal(t, tc.want, groups[0].Confidence)
			require.Equal(t, tc.wantLowered, groups[0].ConfidenceLowered)
		})
	}
}

// The model sees each candidate's confidence, which is what makes a lower answer a judgment, and
// its answer goes through resolveGroupConfidence.
func TestInferMemoryMergeGroups_ConfidenceComesFromTheMembers(t *testing.T) {
	t.Parallel()
	raw := `{\"groups\":[{\"member_indices\":[0,1],\"relation\":\"merge\",\"canonical_content\":\"Likes tea\",\"scope\":\"User\",\"confidence\":\"high\"}]}`
	srv := jsonResponsesServer(t, responseTextJSONBody("resp_1", raw))
	defer srv.Close()

	a := &Agent{logger: zap.NewNop(), OpenAIProvider: newHTTPTestOpenAIProvider(srv.URL)}
	candidates := []memoryMergeCandidate{
		{Content: "Likes tea", Scope: "User", Confidence: models.MemoryConfidenceLow},
		{Content: "Enjoys tea", Scope: "User", Confidence: models.MemoryConfidenceMedium},
	}
	require.Contains(t, formatMemoryMergeCandidateList(candidates), "0. Likes tea [scope=User] [confidence=low]")
	groups := a.inferMemoryMergeGroups(withTestUtilityModels(context.Background()), uuid.New(), "", candidates)
	require.Len(t, groups, 1)
	require.Equal(t, models.MemoryConfidenceMedium, groups[0].Confidence)

	schema, err := json.Marshal(memoryMergeGroupingSchema)
	require.NoError(t, err)
	require.NotContains(t, string(schema), "owered", "the downgrade flag is ours, not the model's")
}

// A memory in the MemoryRefs snapshot takes its confidence from the loaded row, and stays unknown
// without one rather than being assumed medium.
func TestBuildMemoryMergeCandidates_SnapshotConfidence(t *testing.T) {
	t.Parallel()
	loaded, unloaded := uuid.New(), uuid.New()
	mc := &provider.ModelContext{MemoryRefs: []provider.ContextMemoryRef{
		{Content: "Likes tea", Scope: "User", MemoryID: loaded.String()},
		{Content: "Has a cat", Scope: "User", MemoryID: unloaded.String()},
	}}
	live := []*models.Memory{{ID: loaded, Content: "Likes tea", Scope: "User", Confidence: 0.9}}

	candidates := buildMemoryMergeCandidates(mc, live, nil)
	require.Len(t, candidates, 2)
	require.Equal(t, models.MemoryConfidenceHigh, candidates[0].Confidence)
	require.Empty(t, candidates[1].Confidence)
	require.NotContains(t, formatMemoryMergeCandidateList(candidates[1:]), "confidence")
}

// The model's answer is read as a bucket; anything else is no answer rather than a downgrade.
func TestResolveGroupConfidence_NormalizesTheAnswer(t *testing.T) {
	t.Parallel()
	for answer, want := range map[models.MemoryConfidence]struct {
		confidence models.MemoryConfidence
		lowered    bool
	}{
		"HIGH":      {models.MemoryConfidenceHigh, false},
		"very_high": {models.MemoryConfidenceHigh, false},
		" Low ":     {models.MemoryConfidenceLow, true},
	} {
		candidates := []memoryMergeCandidate{
			{Content: "fact", Scope: "User", Confidence: models.MemoryConfidenceMedium},
			{Content: "fact", Scope: "User", Confidence: models.MemoryConfidenceHigh},
		}
		groups := []models.MemoryMergeGroupProposal{{Relation: models.MemoryMergeRelationMerge, MemberIndices: []int{0, 1}, Confidence: answer}}
		resolveGroupConfidence(groups, candidates)
		require.Equal(t, want.confidence, groups[0].Confidence, string(answer))
		require.Equal(t, want.lowered, groups[0].ConfidenceLowered, string(answer))
	}
}

// A starred memory the fold leaves alone takes no part in its confidence: it neither raises the
// survivor nor makes the model's answer read as a downgrade. With a survivor only the new members'
// confidence is passed on; the datastore reads the stored ones from their locked rows.
func TestPlanFoldGroup_ConfidenceLeavesOutStarredMembersItKeeps(t *testing.T) {
	t.Parallel()
	const low, medium, high = models.MemoryConfidenceLow, models.MemoryConfidenceMedium, models.MemoryConfidenceHigh
	stored := func(c models.MemoryConfidence, starred bool) memoryMergeCandidate {
		id := uuid.New()
		return memoryMergeCandidate{Content: "Likes tea", Scope: "User", Confidence: c, MemoryID: &id, Starred: starred}
	}
	fresh := func(c models.MemoryConfidence) memoryMergeCandidate {
		return memoryMergeCandidate{Content: "Likes tea", Scope: "User", Confidence: c, IsNew: true}
	}
	cases := []struct {
		name        string
		candidates  []memoryMergeCandidate
		answer      models.MemoryConfidence
		want        models.MemoryConfidence
		wantLowered bool
	}{
		{name: "a kept star does not raise it", candidates: []memoryMergeCandidate{stored(low, true), stored(high, true), fresh(low)}, answer: high, want: low},
		{name: "a kept star does not make the answer a downgrade", candidates: []memoryMergeCandidate{stored(medium, true), stored(high, true), fresh(medium)}, answer: medium, want: medium},
		{name: "no new member passes nothing", candidates: []memoryMergeCandidate{stored(low, false), stored(high, false)}, answer: high, want: ""},
		{name: "a real downgrade stands", candidates: []memoryMergeCandidate{stored(high, false), fresh(medium)}, answer: low, want: low, wantLowered: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			group := models.MemoryMergeGroupProposal{Relation: models.MemoryMergeRelationMerge, CanonicalContent: "Likes tea", Scope: "User", Confidence: tc.answer}
			for i := range tc.candidates {
				group.MemberIndices = append(group.MemberIndices, i)
			}
			groups := []models.MemoryMergeGroupProposal{group}
			resolveGroupConfidence(groups, tc.candidates)

			fold, ok := planFoldGroup(groups[0], tc.candidates)
			require.True(t, ok)
			require.Equal(t, tc.want, fold.Group.Confidence)
			require.Equal(t, tc.wantLowered, fold.Group.ConfidenceLowered)
		})
	}
}
