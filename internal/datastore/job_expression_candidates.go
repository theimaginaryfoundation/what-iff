package datastore

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// expressionGridJobType is models.JobTypeExpressionGrid, which agent.JobTypeExpressionGrid also is.
const expressionGridJobType = models.JobTypeExpressionGrid

// ListChatExpressionCandidateJobs lists the user's newest (up to limit) agent-started candidate runs
// from chatID, newest first. The marker is the progress JSON's "chat_id"
// (agent.ExpressionCandidatesProgress), written without spaces by encoding/json.
func (d *Datastore) ListChatExpressionCandidateJobs(ctx context.Context, userID, chatID uuid.UUID, limit int) ([]*models.Job, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.dbClient.Job.Query().
		Where(
			job.HasOwnerWith(user.ID(userID)),
			job.JobTypeEQ(expressionGridJobType),
			job.ProgressContains(models.ExpressionRunOriginMarker(models.ExpressionRunOriginAgent)),
			job.ProgressContains(models.ExpressionRunChatMarker(chatID)),
		).
		Order(job.ByCreatedAt(sql.OrderDesc())).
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

// ListSweepableExpressionCandidateJobs lists up to limit completed candidate runs (any user) last
// updated before cutoff that have not been swept yet: runs tagged with an origin, agent or modal.
// Older untagged modal runs are left alone, so candidates from before tagging began are never swept.
// The markers are the progress JSON's "origin" and "swept_at" (agent.ExpressionCandidatesProgress),
// written without spaces by encoding/json.
func (d *Datastore) ListSweepableExpressionCandidateJobs(ctx context.Context, cutoff time.Time, limit int) ([]*models.Job, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.dbClient.Job.Query().
		Where(
			job.JobTypeEQ(expressionGridJobType),
			job.StatusEQ(job.StatusComplete),
			job.UpdatedAtLT(cutoff),
			job.Or(
				job.ProgressContains(models.ExpressionRunOriginMarker(models.ExpressionRunOriginAgent)),
				job.ProgressContains(models.ExpressionRunOriginMarker(models.ExpressionRunOriginModal)),
			),
			job.Not(job.ProgressContains(models.ExpressionRunSweptMarker)),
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
