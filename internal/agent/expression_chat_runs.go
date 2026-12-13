package agent

import (
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ChatExpressionRuns turns a chat's agent candidate jobs (newest first, from
// datastore.ListChatExpressionCandidateJobs) into what the chat shows a card for. A standard turn
// saves its tool calls with its reply, so a turn stopped while generate_expressions waited, or
// before its reply was saved, leaves no tool result to draw the card from; the chat finds the run
// here instead. Runs that failed, were cancelled or have been swept are left out: there is nothing
// to keep.
func ChatExpressionRuns(jobs []*models.Job) []models.ChatExpressionRun {
	out := make([]models.ChatExpressionRun, 0, len(jobs))
	for _, j := range jobs {
		if j == nil {
			continue
		}
		switch j.Status {
		case models.JobStatusPending, models.JobStatusProcessing, models.JobStatusComplete:
		default:
			continue
		}
		p, ok := ParseExpressionCandidatesProgress(j.Progress)
		if !ok || p.Origin != ExpressionCandidatesOriginAgent || p.SweptAt != nil {
			continue
		}
		run := models.ChatExpressionRun{
			JobID:           j.ID.String(),
			Status:          string(j.Status),
			PersonalityID:   j.Reference,
			PersonalityName: p.PersonalityName,
			Candidates:      []models.ChatExpressionRunCandidate{},
			CreatedAt:       j.CreatedAt,
		}
		if j.Status == models.JobStatusComplete {
			if len(p.Candidates) == 0 {
				continue
			}
			for _, c := range p.Candidates {
				run.Candidates = append(run.Candidates, models.ChatExpressionRunCandidate{CandidateID: c.ImageID.String(), Expression: c.ExpressionKey})
			}
		}
		out = append(out, run)
	}
	return out
}
