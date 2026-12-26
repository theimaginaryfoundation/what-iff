package mcptoolserver

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// rateLimiter allows each account limit calls per window, counted in fixed windows and kept in
// process: with several instances an account can make up to limit calls on each.
type rateLimiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu    sync.Mutex
	start time.Time
	used  map[uuid.UUID]int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, now: time.Now, used: map[uuid.UUID]int{}}
}

// allow counts a call, or returns how long until the account may call again. All accounts share
// the window's start, so the counts of accounts that have gone away are dropped with it.
func (l *rateLimiter) allow(userID uuid.UUID) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.start) >= l.window {
		l.start = now
		clear(l.used)
	}
	if l.used[userID] >= l.limit {
		return false, l.start.Add(l.window).Sub(now)
	}
	l.used[userID]++
	return true, 0
}
