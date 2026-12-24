package connectorrig

import (
	"context"
	"sync"

	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
)

// LeaderLock stands in for the Postgres advisory lock the gateways lead through, which SQLite does
// not have: one holder at a time across the servers of a World.
type LeaderLock struct {
	mu   sync.Mutex
	held *heldLock
}

// holder is the hold the lock is under now, or nil.
func (l *LeaderLock) holder() *heldLock {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

type heldLock struct{ from *LeaderLock }

// TryAcquire implements relaykit.Locker.
func (l *LeaderLock) TryAcquire(context.Context) (relaykit.Lock, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held != nil {
		return nil, false, nil
	}
	l.held = &heldLock{from: l}
	return l.held, true, nil
}

func (h *heldLock) IsHealthy(ctx context.Context) (bool, error) {
	h.from.mu.Lock()
	defer h.from.mu.Unlock()
	return ctx.Err() == nil && h.from.held == h, nil
}

func (h *heldLock) Release(context.Context) error {
	h.from.mu.Lock()
	defer h.from.mu.Unlock()
	if h.from.held == h {
		h.from.held = nil
	}
	return nil
}
