package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// EnqueuePersonalityPortraitJob generates a wizard portrait for the given flow in the background.
// imageStyle is the style hint from the wizard (e.g. "auto", "anime"). Must not be "none" — callers guard.
func (a *Agent) EnqueuePersonalityPortraitJob(ctx context.Context, userID, flowID uuid.UUID, systemPrompt, imageStyle string) (*models.Job, error) {
	if a == nil || a.ds == nil {
		return nil, fmt.Errorf("personality portrait job: agent not configured")
	}
	if strings.TrimSpace(systemPrompt) == "" {
		return nil, fmt.Errorf("personality portrait job: system prompt is required")
	}

	job := models.Job{JobType: JobTypePersonalityPortrait, Reference: flowID.String()}
	return a.enqueuePersonalityMediaJob(ctx, userID, job, func(runCtx context.Context, _ uuid.UUID) (uuid.UUID, error) {
		att, err := a.GeneratePersonalityPortraitImage(runCtx, userID, systemPrompt, imageStyle)
		if err != nil {
			return uuid.Nil, err
		}
		return att.ID, nil
	})
}
