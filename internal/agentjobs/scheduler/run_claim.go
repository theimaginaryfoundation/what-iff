package scheduler

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
)

const (
	// runClaimLease is how long a run's claim on its job lasts without renewal. A run whose
	// instance dies holds the job for at most this long.
	runClaimLease = 5 * time.Minute
	// runClaimRenewInterval is how often a running run renews its claim, well inside the lease.
	runClaimRenewInterval = time.Minute
)

// claimLease is how long a run claim lasts without renewal.
func (m *Manager) claimLease() time.Duration {
	if m.runClaimLease > 0 {
		return m.runClaimLease
	}
	return runClaimLease
}

// claimAgentJobRun claims the agent job in the datastore for this run, so no other instance runs
// the same job at the same time (ADR 0x053). It reports false, after recording the outcome, when
// the job is already claimed by a run elsewhere (skipped_overlap), no longer exists
// (skipped_inactive), or the claim could not be read (load_failed: the run is skipped rather than
// risk running twice). On success it renews the claim in the background until the returned
// release is called, which stops renewing and drops the claim.
func (m *Manager) claimAgentJobRun(ctx context.Context, userID, agentJobID uuid.UUID) (release func(), claimed bool) {
	release, err := m.acquireAgentJobRunClaim(ctx, userID, agentJobID)
	return release, err == nil
}

// acquireAgentJobRunClaim is claimAgentJobRun with the reason it failed: ErrJobAlreadyRunning
// when another run holds the claim, datastore.ErrAgentJobNotFound, or the datastore error.
func (m *Manager) acquireAgentJobRunClaim(ctx context.Context, userID, agentJobID uuid.UUID) (func(), error) {
	lease, renewEvery := m.claimLease(), m.runClaimRenewInterval
	if renewEvery <= 0 {
		renewEvery = runClaimRenewInterval
	}

	claimID := uuid.New()
	now := time.Now().UTC()
	ok, err := m.ds.ClaimAgentJobRun(ctx, userID, agentJobID, claimID, now, now.Add(lease))
	switch {
	case errors.Is(err, datastore.ErrAgentJobNotFound):
		recordRun(ctx, runOutcomeSkippedInactive)
		return nil, err
	case err != nil:
		m.logger.Error("failed to claim agent job run",
			zap.String("agent_job_id", agentJobID.String()),
			zap.Error(err),
		)
		recordRun(ctx, runOutcomeLoadFailed)
		return nil, err
	case !ok:
		m.logger.Info("skipping agent job run: a run of this job is executing on another instance",
			zap.String("agent_job_id", agentJobID.String()))
		recordRun(ctx, runOutcomeSkippedOverlap)
		return nil, ErrJobAlreadyRunning
	}

	renewCtx, stopRenewing := context.WithCancel(context.WithoutCancel(ctx))
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		ticker := time.NewTicker(renewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				now := time.Now().UTC()
				ok, err := m.ds.ClaimAgentJobRun(renewCtx, userID, agentJobID, claimID, now, now.Add(lease))
				if err != nil || !ok {
					m.logger.Warn("failed to renew agent job run claim",
						zap.String("agent_job_id", agentJobID.String()),
						zap.Bool("claim_lost", err == nil && !ok),
						zap.Error(err),
					)
				}
			}
		}
	}()

	return func() {
		stopRenewing()
		<-renewed
		if err := m.ds.ReleaseAgentJobRun(context.WithoutCancel(ctx), userID, agentJobID, claimID); err != nil {
			m.logger.Warn("failed to release agent job run claim; it lapses on its own",
				zap.String("agent_job_id", agentJobID.String()),
				zap.Error(err),
			)
		}
	}, nil
}
