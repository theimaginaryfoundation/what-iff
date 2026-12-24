package mcpoauth

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// Locker is the datastore's advisory lock.
type Locker interface {
	TryAcquireSchedulerLeaderLock(ctx context.Context, lockKey int64) (datastore.SchedulerLeaderLock, bool, error)
}

const (
	// maxLockWait is how long to wait while a connector is refreshed elsewhere: a little more than a
	// token request may take.
	maxLockWait = 25 * time.Second
	// lockPollInterval is the time between two looks at a lock another app instance holds.
	lockPollInterval = 200 * time.Millisecond
	// maxLocksHeld is how many connectors one app instance refreshes at once. A refresh holds a database
	// connection for its lock and needs a second one to save, so enough of them would block the pool.
	maxLocksHeld = 10
)

// connectorLockKey is the advisory lock key of one connector's refresh. Advisory keys share one
// namespace, described in .env.example; a hash keeps these clear of the fixed ones.
func connectorLockKey(id uuid.UUID) int64 {
	sum := sha256.Sum256([]byte("mcp-oauth-refresh:" + id.String()))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

// lockConnector makes the caller the only one refreshing a connector, in this app instance and the
// others: many providers take a refresh token once and end the sign-in on seeing it again. It fails
// when ctx ends, the app stops (StopRefreshes) or the lock can't be had within maxLockWait.
//
// Waiting costs no database connection; holding the lock costs one.
func (s *Service) lockConnector(ctx context.Context, id uuid.UUID) (unlock func(), err error) {
	waitCtx, cancel := context.WithTimeout(ctx, maxLockWait)
	defer cancel()
	stop := context.AfterFunc(s.refreshing.closed, cancel)
	defer stop()
	leave, err := s.refreshing.lock(waitCtx, id)
	if err != nil || s.locks == nil {
		return leave, err
	}
	select {
	case s.lockSlots <- struct{}{}:
	case <-waitCtx.Done():
		leave()
		return nil, waitCtx.Err()
	}
	release := func() {
		<-s.lockSlots
		leave()
	}
	for {
		lock, acquired, err := s.locks.TryAcquireSchedulerLeaderLock(waitCtx, connectorLockKey(id))
		switch {
		case acquired:
			return func() {
				releaseLock(ctx, lock, s.logger)
				release()
			}, nil
		case errors.Is(err, datastore.ErrNoAdvisoryLocks):
			// Such a database has one app instance.
			return release, nil
		}
		// Taken, or the database could not say, and then another instance may well hold it.
		poll := time.NewTimer(lockPollInterval)
		select {
		case <-poll.C:
		case <-waitCtx.Done():
			poll.Stop()
			release()
			return nil, waitCtx.Err()
		}
	}
}

// releaseLock gives a lock back, also when ctx has ended.
func releaseLock(ctx context.Context, lock datastore.SchedulerLeaderLock, logger *zap.Logger) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := lock.Release(ctx); err != nil {
		logger.Warn("release an oauth refresh lock", zap.Error(err))
	}
}

// connectorGuard is the part of the lock within one app instance.
type connectorGuard struct {
	mu sync.Mutex
	// held has a channel for each connector being refreshed, closed when that ends.
	held map[uuid.UUID]chan struct{}
	// closed ends when no more refreshes may start; close ends it.
	closed context.Context
	close  context.CancelFunc
}

func newConnectorGuard() *connectorGuard {
	g := &connectorGuard{held: map[uuid.UUID]chan struct{}{}}
	g.closed, g.close = context.WithCancel(context.Background())
	return g
}

func (g *connectorGuard) lock(ctx context.Context, id uuid.UUID) (unlock func(), err error) {
	for {
		g.mu.Lock()
		if err := g.closed.Err(); err != nil {
			g.mu.Unlock()
			return nil, err
		}
		ended, taken := g.held[id]
		if !taken {
			mine := make(chan struct{})
			g.held[id] = mine
			g.mu.Unlock()
			return func() {
				g.mu.Lock()
				delete(g.held, id)
				g.mu.Unlock()
				close(mine)
			}, nil
		}
		g.mu.Unlock()
		select {
		case <-ended:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// stop lets no more connectors be locked, and returns when none is, or with ctx's error.
func (g *connectorGuard) stop(ctx context.Context) error {
	// Under the mutex, so that a lock is either refused or waited for below.
	g.mu.Lock()
	g.close()
	g.mu.Unlock()
	for {
		g.mu.Lock()
		var ended chan struct{}
		for _, ended = range g.held {
			break
		}
		g.mu.Unlock()
		if ended == nil {
			return nil
		}
		select {
		case <-ended:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
