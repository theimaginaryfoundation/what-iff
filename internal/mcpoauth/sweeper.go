package mcpoauth

import (
	"context"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// RefreshLockKey is the advisory lock key of the refresh sweep. Advisory keys share one namespace;
// .env.example lists the ones in use.
const RefreshLockKey int64 = 80920036

// Locker is the datastore's advisory lock.
type Locker interface {
	TryAcquireSchedulerLeaderLock(ctx context.Context, lockKey int64) (datastore.SchedulerLeaderLock, bool, error)
}

// Sweeper refreshes connectors' access tokens before they run out. Only one app instance sweeps at
// a time: a provider that hands out single-use refresh tokens gives new tokens to only one of two
// instances that send the same one, and may end the sign-in on seeing it twice.
type Sweeper struct {
	service      *Service
	locker       Locker
	interval     time.Duration
	refreshAhead time.Duration
	maxFailures  int
}

// NewSweeper returns a sweeper. locker keeps other instances from sweeping at the same time.
func NewSweeper(service *Service, locker Locker, interval, refreshAhead time.Duration, maxFailures int) *Sweeper {
	if interval <= 0 {
		interval = 2 * time.Minute
	}
	if refreshAhead <= 0 {
		refreshAhead = 15 * time.Minute
	}
	if maxFailures <= 0 {
		maxFailures = 3
	}
	return &Sweeper{
		service:      service,
		locker:       locker,
		interval:     interval,
		refreshAhead: refreshAhead,
		maxFailures:  maxFailures,
	}
}

func (s *Sweeper) Run(ctx context.Context) {
	if s == nil || s.service == nil {
		return
	}
	runOnce := func() {
		defer func() {
			if r := recover(); r != nil {
				s.service.logger.Error("oauth refresh sweeper recovered from panic",
					zap.Any("panic", r))
			}
		}()
		s.Sweep(ctx)
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	// Run immediately once.
	runOnce()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

// Sweep refreshes the connectors that are due, unless another instance is doing so now. It lists
// them after taking the lock, so it never sends a refresh token another instance has just used.
func (s *Sweeper) Sweep(ctx context.Context) {
	lock, acquired, err := s.locker.TryAcquireSchedulerLeaderLock(ctx, RefreshLockKey)
	switch {
	case err != nil:
		// A database without advisory locks has one app instance. A passing error is no reason to
		// let tokens run out either.
		s.service.logger.Debug("oauth refresh sweep runs without a lock", zap.Error(err))
	case !acquired:
		return
	default:
		defer func() {
			// Shutdown cancels ctx, and the lock has to be released even then.
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := lock.Release(releaseCtx); err != nil {
				s.service.logger.Warn("release the oauth refresh lock", zap.Error(err))
			}
		}()
	}
	s.service.RefreshDueConnectors(ctx, s.refreshAhead, s.maxFailures)
}
