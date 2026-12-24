package agent

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// EnqueueExpressionGridJob starts a background expression_grid job when no other personality media job is active.
func (a *Agent) EnqueueExpressionGridJob(ctx context.Context, userID, personalityID uuid.UUID) (*models.Job, error) {
	if a == nil || a.ds == nil {
		return nil, fmt.Errorf("expression grid job: agent not configured")
	}

	job := models.Job{JobType: JobTypeExpressionGrid, Reference: personalityID.String()}
	return a.enqueuePersonalityMediaJob(ctx, userID, job, func(runCtx context.Context, _ uuid.UUID) (uuid.UUID, error) {
		if _, err := a.GenerateDefaultExpressionGrid(runCtx, userID, personalityID); err != nil {
			return uuid.Nil, err
		}
		return personalityID, nil
	})
}
