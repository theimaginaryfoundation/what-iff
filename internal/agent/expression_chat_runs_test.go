package agent

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestChatExpressionRuns_ListsWhatACardCanShow(t *testing.T) {
	pid, chatID, img := uuid.New(), uuid.New(), uuid.New()
	job := func(status models.JobStatus, p ExpressionCandidatesProgress) *models.Job {
		p.Mode = ExpressionCandidatesMode
		b, err := json.Marshal(p)
		require.NoError(t, err)
		return &models.Job{ID: uuid.New(), Reference: pid.String(), Status: status, Progress: string(b), CreatedAt: time.Now()}
	}
	agentRun := ExpressionCandidatesProgress{Origin: ExpressionCandidatesOriginAgent, ChatID: &chatID, PersonalityName: "Vix"}
	withCandidates := agentRun
	withCandidates.Candidates = []ExpressionCandidate{{ExpressionKey: "smug", ImageID: img}}
	swept := withCandidates
	now := time.Now()
	swept.SweptAt = &now
	modal := withCandidates
	modal.Origin = ExpressionCandidatesOriginModal

	complete := job(models.JobStatusComplete, withCandidates)
	running := job(models.JobStatusProcessing, agentRun)
	runs := ChatExpressionRuns([]*models.Job{
		complete,
		running,
		job(models.JobStatusFailed, agentRun),
		job(models.JobStatusCancelled, agentRun),
		job(models.JobStatusComplete, agentRun), // finished without candidates
		job(models.JobStatusComplete, swept),
		job(models.JobStatusComplete, modal),
		{ID: uuid.New(), Status: models.JobStatusComplete, Progress: "not json"},
		nil,
	})
	require.Len(t, runs, 2)
	require.Equal(t, complete.ID.String(), runs[0].JobID)
	require.Equal(t, "Vix", runs[0].PersonalityName)
	require.Equal(t, []models.ChatExpressionRunCandidate{{CandidateID: img.String(), Expression: "smug"}}, runs[0].Candidates)
	require.Equal(t, running.ID.String(), runs[1].JobID)
	require.Equal(t, "processing", runs[1].Status)
	require.NotNil(t, runs[1].Candidates, "an empty list, not null")
	require.Empty(t, runs[1].Candidates)
}
