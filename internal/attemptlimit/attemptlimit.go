// Package attemptlimit limits how often something may be tried, such as a password.
//
// The counts are kept in memory, so each server process counts on its own and a restart forgets
// them.
package attemptlimit

import (
	"sync"
	"time"
)

// maxTrackedKeys bounds the memory a limiter uses.
const maxTrackedKeys = 10000

// Limiter counts attempts by key, each key in its own window that starts with its first one.
type Limiter struct {
	// Now is the limiter's clock; tests replace it.
	Now func() time.Time

	limit   int
	length  time.Duration
	mu      sync.Mutex
	windows map[string]window
}

type window struct {
	count int
	ends  time.Time
}

// New allows limit attempts for each key in a window of the given length.
func New(limit int, length time.Duration) *Limiter {
	return &Limiter{Now: time.Now, limit: limit, length: length, windows: map[string]window{}}
}

// Take counts one attempt. When key has used up its window it counts nothing and returns how long
// is left of it. Attempts are counted as they start, so that many at once cannot slip through
// before the first one fails; GiveBack undoes one that turns out not to count.
func (l *Limiter) Take(key string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	w, found := l.windows[key]
	if found && !now.Before(w.ends) {
		found = false
	}
	if !found {
		l.makeRoom(now)
		w = window{ends: now.Add(l.length)}
	}
	if w.count >= l.limit {
		return w.ends.Sub(now), false
	}
	w.count++
	l.windows[key] = w
	return 0, true
}

// GiveBack undoes one Take of key.
func (l *Limiter) GiveBack(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w, found := l.windows[key]; found && w.count > 0 {
		w.count--
		l.windows[key] = w
	}
}

// makeRoom drops the windows that ended once the limiter is full, and any one if none has.
func (l *Limiter) makeRoom(now time.Time) {
	if len(l.windows) < maxTrackedKeys {
		return
	}
	for key, w := range l.windows {
		if !now.Before(w.ends) {
			delete(l.windows, key)
		}
	}
	for key := range l.windows {
		if len(l.windows) < maxTrackedKeys {
			return
		}
		delete(l.windows, key)
	}
}
