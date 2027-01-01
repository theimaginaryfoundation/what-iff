package datastore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"entgo.io/ent/dialect"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjobrun"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The run log (agent_job_runs, ADR 0x064) has one row per agent-job run that started. The per-user
// limit on runs in a rolling window counts these rows and nothing else, so it does not depend on
// billing data. How many jobs are running right now is a separate number (CountActiveAgentJobs).

const (
	// agentJobRunRetention is how long a run stays in the log. The limit needs only its window (30
	// minutes); a day lets someone look into a run that was skipped.
	agentJobRunRetention = 24 * time.Hour
	// agentJobRunPruneEvery spaces out the deletes of old runs, per instance.
	agentJobRunPruneEvery = 10 * time.Minute
)

// errNoAgentJobRunLeft ends ReserveAgentJobRun's transaction when the user's window is full.
var errNoAgentJobRunLeft = errors.New("no agent job run left in the window")

// ReserveAgentJobRun logs a run and returns its id, unless the user already started limit runs in
// the window that ends at the run's start; then nothing is logged and the id is uuid.Nil. used is
// that window without this run.
//
// The check and the insert are one step: on Postgres the transaction holds an advisory lock per
// user, so runs starting at the same moment, on any instance, cannot share the last slot.
func (d *Datastore) ReserveAgentJobRun(ctx context.Context, run models.AgentJobRunStart, limit int, window time.Duration) (id uuid.UUID, used models.AgentJobRunWindow, err error) {
	dialectName, err := d.sqlDialect(ctx)
	if err != nil {
		return uuid.Nil, used, fmt.Errorf("reserve agent job run: %w", err)
	}
	id, err = inTxResult(ctx, d, func(tx *ent.Tx) (uuid.UUID, error) {
		if err := lockUserScopeTx(ctx, tx, dialectName, "agent_job_runs", run.UserID); err != nil {
			return uuid.Nil, fmt.Errorf("lock the user's agent job runs: %w", err)
		}
		var err error
		used, err = agentJobRunsSince(ctx, tx.AgentJobRun, run.UserID, run.StartedAt.Add(-window))
		if err != nil {
			return uuid.Nil, err
		}
		if used.Count() >= limit {
			return uuid.Nil, errNoAgentJobRunLeft
		}
		row, err := createAgentJobRun(ctx, tx.AgentJobRun, run)
		if err != nil {
			return uuid.Nil, err
		}
		return row.ID, nil
	})
	if errors.Is(err, errNoAgentJobRunLeft) {
		return uuid.Nil, used, nil
	}
	if err != nil {
		return uuid.Nil, used, fmt.Errorf("reserve agent job run: %w", err)
	}
	d.pruneAgentJobRuns(ctx, run.StartedAt)
	return id, used, nil
}

// lockUserScopeTx holds, until tx ends, a lock on scope for one user, so that a check and the insert
// it allows are one step across instances. SQLite (tests) lets one writer in at a time, and has no
// advisory locks. dialectName comes from sqlDialect, called before tx begins.
func lockUserScopeTx(ctx context.Context, tx *ent.Tx, dialectName, scope string, userID uuid.UUID) error {
	if dialectName != dialect.Postgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", scope+":"+userID.String())
	return err
}

// LogAgentJobRun logs a run the limit counts but does not hold back (a webhook's background run).
func (d *Datastore) LogAgentJobRun(ctx context.Context, run models.AgentJobRunStart) (uuid.UUID, error) {
	row, err := createAgentJobRun(ctx, d.dbClient.AgentJobRun, run)
	if err != nil {
		return uuid.Nil, err
	}
	d.pruneAgentJobRuns(ctx, run.StartedAt)
	return row.ID, nil
}

// DiscardAgentJobRun takes a run back out of the log: one the account's plan or credits refused
// before it did anything. A run already gone is not an error.
func (d *Datastore) DiscardAgentJobRun(ctx context.Context, userID, id uuid.UUID) error {
	if _, err := d.dbClient.AgentJobRun.Delete().
		Where(agentjobrun.ID(id), agentjobrun.UserID(userID)).
		Exec(ctx); err != nil {
		return fmt.Errorf("discard agent job run: %w", err)
	}
	return nil
}

// AgentJobRunsSince returns the runs the user started after since.
func (d *Datastore) AgentJobRunsSince(ctx context.Context, userID uuid.UUID, since time.Time) (models.AgentJobRunWindow, error) {
	return agentJobRunsSince(ctx, d.dbClient.AgentJobRun, userID, since)
}

// CountActiveAgentJobs is how many of the user's agent jobs are running at now, on any instance:
// those whose run claim is live (ClaimAgentJobRun). A run whose instance died stops counting when
// its claim lapses. Webhook background runs claim no job and are not included.
func (d *Datastore) CountActiveAgentJobs(ctx context.Context, userID uuid.UUID, now time.Time) (int, error) {
	n, err := d.dbClient.AgentJob.Query().
		Where(
			agentjob.HasOwnerWith(user.ID(userID)),
			agentjob.RunClaimIDNotNil(),
			agentjob.RunClaimedUntilGT(now),
		).
		Count(ctx)
	if err != nil {
		return 0, fmt.Errorf("count active agent jobs: %w", err)
	}
	return n, nil
}

func createAgentJobRun(ctx context.Context, c *ent.AgentJobRunClient, run models.AgentJobRunStart) (*ent.AgentJobRun, error) {
	row, err := c.Create().
		SetUserID(run.UserID).
		SetNillableAgentJobID(run.AgentJobID).
		SetSource(agentjobrun.Source(run.Source)).
		SetStartedAt(run.StartedAt.UTC()).
		Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("log agent job run: %w", err)
	}
	return row, nil
}

// agentJobRunsSince reads the window. A run leaves it exactly one window length after it started
// (since itself is outside), so a retry at the reported reset time is allowed.
func agentJobRunsSince(ctx context.Context, c *ent.AgentJobRunClient, userID uuid.UUID, since time.Time) (models.AgentJobRunWindow, error) {
	since = since.UTC()
	out := models.AgentJobRunWindow{Since: since, BySource: map[models.AgentJobRunSource]int{}}
	rows, err := c.Query().
		Where(agentjobrun.UserID(userID), agentjobrun.StartedAtGT(since)).
		Order(ent.Asc(agentjobrun.FieldStartedAt)).
		Select(agentjobrun.FieldSource, agentjobrun.FieldStartedAt).
		All(ctx)
	if err != nil {
		return out, fmt.Errorf("read recent agent job runs: %w", err)
	}
	for _, r := range rows {
		out.StartedAt = append(out.StartedAt, r.StartedAt)
		out.BySource[models.AgentJobRunSource(r.Source)]++
	}
	return out, nil
}

// pruneAgentJobRuns deletes every account's runs older than agentJobRunRetention, at most once per
// agentJobRunPruneEvery on this instance, by whichever logged run claims the turn. Old rows only
// take room, so a failure is logged and the next turn tries again.
func (d *Datastore) pruneAgentJobRuns(ctx context.Context, now time.Time) {
	last := d.lastAgentJobRunPrune.Load()
	if now.UnixNano()-last < int64(agentJobRunPruneEvery) || !d.lastAgentJobRunPrune.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	if _, err := d.dbClient.AgentJobRun.Delete().
		Where(agentjobrun.StartedAtLT(now.UTC().Add(-agentJobRunRetention))).
		Exec(ctx); err != nil {
		d.logger.Warn("failed to delete old agent job runs", zap.Error(err))
	}
}
