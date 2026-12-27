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
	// refused is how often a server was told that another one leads.
	refused int
}

// holder is the hold the lock is under now, or nil.
func (l *LeaderLock) holder() *heldLock {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

// Refused is how often a server asked for the lock while another held it.
func (l *LeaderLock) Refused() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.refused
}

type heldLock struct{ from *LeaderLock }

// TryAcquire implements relaykit.Locker.
func (l *LeaderLock) TryAcquire(context.Context) (relaykit.Lock, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held != nil {
		l.refused++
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
