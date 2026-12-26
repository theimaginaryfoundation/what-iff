package datastore

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// CreatePersonalityMediaJob creates a personality background job, unless the user has one running:
// then it creates nothing and returns that one as active. The check and the insert are one step under
// a per-user lock, so of two requests arriving together only one starts a run.
func (d *Datastore) CreatePersonalityMediaJob(ctx context.Context, userID uuid.UUID, jobModel models.Job) (created, active *models.Job, err error) {
	dialectName, err := d.sqlDialect(ctx)
	if err != nil {
		return nil, nil, err
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }() // a no-op once committed

	if err := lockUserScopeTx(ctx, tx, dialectName, "personality_media_job", userID); err != nil {
		return nil, nil, fmt.Errorf("lock the user's personality media slot: %w", err)
	}
	active, err = activePersonalityMediaJob(ctx, tx.Job, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("find active personality media job: %w", err)
	}
	if active != nil {
		return nil, active, nil
	}
	row, err := d.insertJobTx(ctx, tx, userID, jobModel)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	d.metrics.Add(ctx, telemetry.JobsEnqueued, 1, telemetry.AttrJobType.String(row.JobType))
	return toJobModel(row), nil, nil
}
