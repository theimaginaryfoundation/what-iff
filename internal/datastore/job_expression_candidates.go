package datastore

import (
	"context"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// expressionGridJobType mirrors agent.JobTypeExpressionGrid (the datastore can't import agent).
const expressionGridJobType = "expression_grid"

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
