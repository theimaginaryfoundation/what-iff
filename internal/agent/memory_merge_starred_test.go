package agent

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A starred member is the survivor wherever it sits in the group, and any other starred member is
// left out of the fold altogether.
func TestPlanMemoryCompaction_NeverAbsorbsAStarredMemory(t *testing.T) {
	plain, starred, otherStarred := uuid.New(), uuid.New(), uuid.New()
	live := []*models.Memory{
		{ID: plain, Content: "Has a cat named Biscuit", Scope: "User", Confidence: 0.6},
		{ID: starred, Content: "My cat is called Biscuit", Scope: "User", Confidence: 0.6, Starred: true},
		{ID: otherStarred, Content: "Biscuit is my cat", Scope: "User", Confidence: 0.6, Starred: true},
	}
	extracted := []memoryutil.CollapsedExtractedMemory{{Content: "Owns a cat, Biscuit", Scope: "User", BatchDuplicateCount: 1}}

	cases := []struct {
		name        string
		live        []*models.Memory
		extracted   []memoryutil.CollapsedExtractedMemory
		wantFold    bool
		wantAbsorb  []uuid.UUID
		wantMembers int
	}{
		{name: "the starred one survives", live: live[:2], wantFold: true, wantAbsorb: []uuid.UUID{plain}, wantMembers: 2},
		{name: "a second starred one is left out", live: live, extracted: extracted, wantFold: true, wantAbsorb: []uuid.UUID{plain}, wantMembers: 3},
		{name: "a new fact folds into the first starred one", live: live[1:], extracted: extracted, wantFold: true, wantMembers: 2},
		{name: "only starred ones is nothing to fold", live: live[1:]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidates := buildMemoryMergeCandidates(nil, tc.live, tc.extracted)
			group := models.MemoryMergeGroupProposal{
				Relation:         models.MemoryMergeRelationMerge,
				CanonicalContent: "Has a cat named Biscuit",
				Scope:            "User",
			}
			for i := range candidates {
				group.MemberIndices = append(group.MemberIndices, i)
			}

			plan := planMemoryCompaction([]models.MemoryMergeGroupProposal{group}, candidates)
			require.Len(t, group.MemberIndices, len(candidates), "the shared proposal is not changed")
			if !tc.wantFold {
				require.Empty(t, plan.Folds)
				return
			}
			require.Len(t, plan.Folds, 1)
			fold := plan.Folds[0]
			require.Equal(t, starred, *fold.SurvivorID)
			require.ElementsMatch(t, tc.wantAbsorb, fold.AbsorbIDs)
			require.Equal(t, tc.wantMembers, fold.DuplicatesFolded)
			require.Len(t, fold.SourceMembers, tc.wantMembers)
			for _, member := range fold.SourceMembers {
				require.False(t, member.MemoryID != nil && *member.MemoryID == otherStarred, "merge history does not list what was not folded")
			}
		})
	}
}
