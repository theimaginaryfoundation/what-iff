package datastore

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// expressionGridJobType mirrors agent.JobTypeExpressionGrid (the datastore can't import agent).
const expressionGridJobType = "expression_grid"

// FindExpressionCandidateJob returns the user's completed expression_grid job for personalityID
// whose progress lists imageID as a candidate, or nil when there is none. Candidate runs record
// their image ids in Job.Progress (agent.ExpressionCandidatesProgress), so the id is matched as a
// substring and the caller confirms it by decoding the progress.
func (d *Datastore) FindExpressionCandidateJob(ctx context.Context, userID, personalityID, imageID uuid.UUID) (*models.Job, error) {
	j, err := d.dbClient.Job.Query().
		Where(
			job.HasOwnerWith(user.ID(userID)),
			job.JobTypeEQ(expressionGridJobType),
			job.ReferenceEQ(personalityID.String()),
			job.StatusEQ(job.StatusComplete),
			job.ProgressContains(imageID.String()),
		).
		Order(job.ByCreatedAt(sql.OrderDesc())).
		WithOwner().
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toJobModel(j), nil
}

// ListSweepableExpressionCandidateJobs lists up to limit completed agent-started candidate runs
// (any user) last updated before cutoff that have not been swept yet. The markers are the progress
// JSON's "origin":"agent" and "swept_at" (agent.ExpressionCandidatesProgress), written without
// spaces by encoding/json.
func (d *Datastore) ListSweepableExpressionCandidateJobs(ctx context.Context, cutoff time.Time, limit int) ([]*models.Job, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.dbClient.Job.Query().
		Where(
			job.JobTypeEQ(expressionGridJobType),
			job.StatusEQ(job.StatusComplete),
			job.UpdatedAtLT(cutoff),
			job.ProgressContains(`"origin":"agent"`),
			job.Not(job.ProgressContains(`"swept_at"`)),
		).
		Order(job.ByUpdatedAt()).
		Limit(limit).
		WithOwner().
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*models.Job, 0, len(rows))
	for _, r := range rows {
		out = append(out, toJobModel(r))
	}
	return out, nil
}
