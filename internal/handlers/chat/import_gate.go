package chat

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// importGate bounds chat imports in this process: one per account, and a fixed number parsed at
// once. Both are held in memory, like the files and archives they bound, so an import that dies with
// the process blocks nothing after a restart.
type importGate struct {
	slots chan struct{}

	mu     sync.Mutex
	active map[uuid.UUID]struct{}
}

func newImportGate(concurrent int) *importGate {
	return &importGate{slots: make(chan struct{}, concurrent), active: map[uuid.UUID]struct{}{}}
}

// claim takes the account's one import. ok is false while it has another; release gives it back and
// may be called more than once.
func (g *importGate) claim(userID uuid.UUID) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, busy := g.active[userID]; busy {
		return nil, false
	}
	g.active[userID] = struct{}{}
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.active, userID)
	}), true
}

// acquire waits for a slot to run in, until ctx ends.
func (g *importGate) acquire(ctx context.Context) (free func(), err error) {
	select {
	case g.slots <- struct{}{}:
		return func() { <-g.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
