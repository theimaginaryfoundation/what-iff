package memoryutil

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestCollapseExtractedMemories_DedupesByContentAndScope(t *testing.T) {
	collapsed := CollapseExtractedMemories([]models.ExtractedMemory{
		{Content: "  Likes tea ", Scope: "User", Confidence: models.MemoryConfidenceHigh},
		{Content: "likes tea", Scope: "User", Confidence: models.MemoryConfidenceLow},
		{Content: "likes tea", Scope: "Chat", Confidence: models.MemoryConfidenceMedium},
		{Content: "Other fact", Scope: "Chat", Confidence: models.MemoryConfidenceMedium},
	})

	require.Len(t, collapsed, 3)

	byContent := map[string]CollapsedExtractedMemory{}
	for _, item := range collapsed {
		byContent[item.Content+"|"+item.Scope] = item
	}

	userTea := byContent["Likes tea|User"]
	require.Equal(t, 2, userTea.BatchDuplicateCount)
	require.Equal(t, models.MemoryConfidenceHigh, userTea.Confidence, "a repeat never lowers confidence")

	chatTea := byContent["likes tea|Chat"]
	require.Equal(t, 1, chatTea.BatchDuplicateCount)
}

func TestCollapseExtractedMemories_EmptyInput(t *testing.T) {
	require.Nil(t, CollapseExtractedMemories(nil))
	require.Nil(t, CollapseExtractedMemories([]models.ExtractedMemory{{Content: "   "}}))
}

func TestCollapseExtractedMemories_KeepsEveryDuplicatesSubjects(t *testing.T) {
	in := []models.ExtractedMemory{
		{Content: "Dana and Alex met", Scope: "User", About: []string{"Dana"}},
		{Content: "dana and alex met", Scope: "User", About: []string{"Alex"}},
	}
	collapsed := CollapseExtractedMemories(in)
	require.Len(t, collapsed, 1)
	require.Equal(t, []string{"Dana", "Alex"}, collapsed[0].About)
	require.Equal(t, []string{"Dana"}, in[0].About, "the input is not changed")
}
