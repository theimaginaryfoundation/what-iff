package accountdeletion

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

const (
	// DefaultRunInterval is how often an instance looks for due deletions.
	DefaultRunInterval = 10 * time.Minute
	// claimLease is how long a claim holds without renewal. The purge renews it between batches,
	// so only a pod that died (or hung) mid-purge lets it lapse.
	claimLease = 10 * time.Minute
	// maxPurgesPerTick bounds one tick's work, so a backlog drains over several ticks and
	// several instances rather than pinning one.
	maxPurgesPerTick = 10
	// maxRetryDelay caps the backoff after failed attempts.
	maxRetryDelay = 6 * time.Hour
)

// RunnerStore is the work-queue storage the runner needs (internal/datastore).
type RunnerStore interface {
	ClaimDueAccountDeletion(ctx context.Context, now time.Time, owner string, until time.Time) (*models.AccountDeletionRecord, error)
	ExtendAccountDeletionClaim(ctx context.Context, id uuid.UUID, owner string, until time.Time) error
	FinishAccountDeletionPurge(ctx context.Context, id uuid.UUID, owner string, purgedAt time.Time) error
	FailAccountDeletionPurge(ctx context.Context, id uuid.UUID, owner, reason string, retryAt time.Time) error
	DeleteExpiredAccountDeletionRequests(ctx context.Context, before time.Time) (int, error)
}

// Runner purges accounts whose grace period is over. Every instance runs one; claims on the
// account_deletions rows keep them from purging the same account twice.
type Runner struct {
	store    RunnerStore
	purger   *Purger
	logger   *zap.Logger
	interval time.Duration
	owner    string
	now      func() time.Time
}

// NewRunner builds a runner. interval <= 0 means DefaultRunInterval.
func NewRunner(store RunnerStore, purger *Purger, logger *zap.Logger, interval time.Duration) *Runner {
	if logger == nil {
		logger = zap.NewNop()
	}
	if interval <= 0 {
		interval = DefaultRunInterval
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "instance"
	}
	return &Runner{
		store:    store,
		purger:   purger,
		logger:   logger,
		interval: interval,
		// Unique per process, so two processes on one host never share a claim.
		owner: host + "/" + uuid.NewString()[:8],
		now:   time.Now,
	}
}

// Run purges due accounts every interval until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		r.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce tidies expired requests and purges up to maxPurgesPerTick due accounts. It returns how
// many it purged.
func (r *Runner) RunOnce(ctx context.Context) int {
	if n, err := r.store.DeleteExpiredAccountDeletionRequests(ctx, r.now().Add(-time.Hour)); err != nil {
		r.logger.Warn("account deletion: tidying expired requests failed", zap.Error(err))
	} else if n > 0 {
		r.logger.Info("account deletion: tidied expired requests", zap.Int("count", n))
	}
	purged := 0
	for i := 0; i < maxPurgesPerTick && ctx.Err() == nil; i++ {
		rec, err := r.store.ClaimDueAccountDeletion(ctx, r.now(), r.owner, r.now().Add(claimLease))
		if errors.Is(err, datastore.ErrAccountDeletionNotFound) {
			break
		}
		if err != nil {
			r.logger.Error("account deletion: claiming a due deletion failed", zap.Error(err))
			break
		}
		if r.purgeOne(ctx, rec) {
			purged++
		}
	}
	return purged
}

func (r *Runner) purgeOne(ctx context.Context, rec *models.AccountDeletionRecord) bool {
	log := r.logger.With(zap.String("user_id", rec.UserID.String()), zap.Int("attempt", rec.PurgeAttempts))
	start := r.now()
	var mu sync.Mutex
	renewedAt := start
	keepAlive := func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		if r.now().Sub(renewedAt) < claimLease/2 {
			return nil
		}
		if err := r.store.ExtendAccountDeletionClaim(ctx, rec.ID, r.owner, r.now().Add(claimLease)); err != nil {
			return err
		}
		renewedAt = r.now()
		return nil
	}

	stats, err := r.purger.Purge(ctx, rec.UserID, rec, keepAlive)
	if err != nil {
		if errors.Is(err, datastore.ErrAccountDeletionClaimLost) {
			log.Warn("account deletion: claim lost mid-purge; another instance will finish it")
			return false
		}
		retryAt := r.now().Add(retryDelay(rec.PurgeAttempts))
		log.Error("account deletion: purge failed; will retry", zap.Time("retry_at", retryAt), zap.Error(err))
		// A fresh context: ctx may be the one that ended, and the claim should still be parked.
		if ferr := r.store.FailAccountDeletionPurge(context.WithoutCancel(ctx), rec.ID, r.owner, err.Error(), retryAt); errors.Is(ferr, datastore.ErrAccountDeletionClaimLost) {
			log.Warn("account deletion: claim lost before the failure was recorded; another instance owns the row now")
		} else if ferr != nil {
			log.Error("account deletion: recording the failure failed", zap.Error(ferr))
		}
		return false
	}
	if err := r.store.FinishAccountDeletionPurge(ctx, rec.ID, r.owner, r.now().UTC()); err != nil {
		log.Error("account deletion: purged, but the tombstone was not written", zap.Error(err))
		return false
	}
	var rows int64
	for _, n := range stats.Rows {
		rows += n
	}
	log.Info("account deletion: account purged",
		zap.Int64("rows_batched", rows), zap.Int("objects", stats.Objects), zap.Duration("took", r.now().Sub(start)))
	return true
}

// retryDelay backs off quadratically from five minutes, capped at maxRetryDelay.
func retryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := time.Duration(attempts*attempts) * 5 * time.Minute
	if d > maxRetryDelay {
		return maxRetryDelay
	}
	return d
}
