package datastore

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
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
	row, err := inTxResult(ctx, d, func(tx *ent.Tx) (*ent.Job, error) {
		if err := lockUserScopeTx(ctx, tx, dialectName, "personality_media_job", userID); err != nil {
			return nil, fmt.Errorf("lock the user's personality media slot: %w", err)
		}
		running, err := activePersonalityMediaJob(ctx, tx.Job, userID)
		if err != nil {
			return nil, fmt.Errorf("find active personality media job: %w", err)
		}
		if running != nil {
			active = running
			return nil, nil
		}
		return d.insertJobTx(ctx, tx, userID, jobModel)
	})
	if err != nil {
		return nil, nil, err
	}
	if active != nil {
		return nil, active, nil
	}
	d.metrics.Add(ctx, telemetry.JobsEnqueued, 1, telemetry.AttrJobType.String(row.JobType))
	return toJobModel(row), nil, nil
}
