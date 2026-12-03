package datastore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
)

// ClaimAgentJobRun takes (or renews) the run claim on an agent job, the guard that keeps one job
// from running twice at once across API instances (ADR 0x053). It is one conditional UPDATE: it
// succeeds when the job has no claim, its claim lapsed at or before now (a run whose instance
// died), or the claim is claimID's own (a renewal). It reports whether this caller now holds the
// claim, until `until`. ErrAgentJobNotFound when the user has no such job.
func (d *Datastore) ClaimAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID, now, until time.Time) (bool, error) {
	affected, err := d.dbClient.AgentJob.Update().
		Where(
			agentjob.ID(id),
			agentjob.HasOwnerWith(user.ID(userID)),
			agentjob.Or(
				agentjob.RunClaimIDIsNil(),
				agentjob.RunClaimedUntilIsNil(),
				agentjob.RunClaimedUntilLTE(now),
				agentjob.RunClaimID(claimID),
			),
		).
		SetRunClaimID(claimID).
		SetRunClaimedUntil(until).
		Save(ctx)
	if err != nil {
		d.logger.Error("failed to claim agent job run", zap.Error(err))
		return false, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if affected > 0 {
		return true, nil
	}
	exists, err := d.dbClient.AgentJob.Query().
		Where(agentjob.ID(id), agentjob.HasOwnerWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		return false, normalizeAgentJobDatastoreUnexpectedError(err)
	}
	if !exists {
		return false, ErrAgentJobNotFound
	}
	return false, nil
}

// ReleaseAgentJobRun drops the run claim if claimID still holds it; a claim another run has since
// taken over (after this one lapsed) is left alone. Releasing a job that no longer exists is not
// an error.
func (d *Datastore) ReleaseAgentJobRun(ctx context.Context, userID, id, claimID uuid.UUID) error {
	_, err := d.dbClient.AgentJob.Update().
		Where(
			agentjob.ID(id),
			agentjob.HasOwnerWith(user.ID(userID)),
			agentjob.RunClaimID(claimID),
		).
		ClearRunClaimID().
		ClearRunClaimedUntil().
		Save(ctx)
	if err != nil {
		return normalizeAgentJobDatastoreUnexpectedError(err)
	}
	return nil
}
