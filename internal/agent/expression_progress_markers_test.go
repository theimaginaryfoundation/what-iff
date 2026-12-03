package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The datastore finds candidate runs by substrings of their progress JSON (ListChatExpressionCandidateJobs,
// ListSweepableExpressionCandidateJobs). These tests serialise real progress payloads, as the job
// writes them, and check the markers the queries use against them: renaming a field or a json tag,
// or changing how a run is tagged, fails here instead of silently emptying the queries.
func marshalProgress(t *testing.T, p ExpressionCandidatesProgress) string {
	t.Helper()
	b, err := json.Marshal(p)
	require.NoError(t, err)
	return string(b)
}

func TestExpressionProgressMarkers_MatchWhatRunsWrite(t *testing.T) {
	chatID := uuid.New()
	other := uuid.New()
	keys := []string{"happy", "sad"}
	cands := []ExpressionCandidate{{ExpressionKey: "happy", ImageID: uuid.New()}}

	agentRun := expressionCandidatesRun{origin: ExpressionCandidatesOriginAgent, chatID: &chatID, personalityName: "Vix", requested: 2}
	modalRun := expressionCandidatesRun{origin: ExpressionCandidatesOriginModal}
	untagged := expressionCandidatesRun{}

	for name, p := range map[string]ExpressionCandidatesProgress{
		"enqueued":  agentRun.progress(keys, nil, nil),
		"completed": agentRun.progress(keys, nil, cands),
	} {
		got := marshalProgress(t, p)
		require.Contains(t, got, models.ExpressionRunOriginMarker(models.ExpressionRunOriginAgent), name)
		require.Contains(t, got, models.ExpressionRunChatMarker(chatID), name)
		require.NotContains(t, got, models.ExpressionRunChatMarker(other), name)
		require.NotContains(t, got, models.ExpressionRunSweptMarker, name+": not swept yet")
	}

	modal := marshalProgress(t, modalRun.progress(keys, nil, cands))
	require.Contains(t, modal, models.ExpressionRunOriginMarker(models.ExpressionRunOriginModal))
	require.NotContains(t, modal, models.ExpressionRunOriginMarker(models.ExpressionRunOriginAgent))
	require.False(t, strings.Contains(modal, `"chat_id"`), "a modal run names no chat")

	old := marshalProgress(t, untagged.progress(keys, nil, cands))
	require.NotContains(t, old, `"origin"`, "an untagged run matches neither origin, so the sweeper leaves it")

	swept := agentRun.progress(keys, nil, cands)
	now := time.Now()
	swept.SweptAt = &now
	require.Contains(t, marshalProgress(t, swept), models.ExpressionRunSweptMarker)
}

func TestExpressionRunConstantsAreTheSharedOnes(t *testing.T) {
	require.Equal(t, models.JobTypeExpressionGrid, JobTypeExpressionGrid)
	require.Equal(t, models.ExpressionRunOriginAgent, ExpressionCandidatesOriginAgent)
	require.Equal(t, models.ExpressionRunOriginModal, ExpressionCandidatesOriginModal)
}
