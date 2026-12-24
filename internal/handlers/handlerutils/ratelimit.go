package handlerutils

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
)

// UserRateLimiter is a simple in-process per-user sliding-window rate limiter for an expensive
// endpoint. It records the timestamps of recent allowed calls per user and rejects requests that
// exceed limit within window.
//
// The buckets map grows at most one entry per distinct authenticated user that has called the
// endpoint, which is expected to be small. Entries are pruned on each call so old data does not
// accumulate indefinitely.
type UserRateLimiter struct {
	mu      sync.Mutex
	buckets map[uuid.UUID][]time.Time
	limit   int
	window  time.Duration
}

// NewUserRateLimiter allows each user limit calls per window.
func NewUserRateLimiter(limit int, window time.Duration) *UserRateLimiter {
	return &UserRateLimiter{
		buckets: make(map[uuid.UUID][]time.Time),
		limit:   limit,
		window:  window,
	}
}

// Allow returns (true, 0) when the request is permitted, or (false, retryAfter)
// when the user has exceeded the limit. retryAfter is the duration until the
// oldest in-window call expires and the user may retry.
func (l *UserRateLimiter) Allow(userID uuid.UUID) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-l.window)

	// Retain only timestamps within the current window.
	prev := l.buckets[userID]
	valid := prev[:0]
	for _, t := range prev {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}

	if len(valid) >= l.limit {
		retryAfter = valid[0].Add(l.window).Sub(now)
		l.buckets[userID] = valid
		return false, retryAfter
	}

	l.buckets[userID] = append(valid, now)
	return true, 0
}

// SetRetryAfter tells a refused client when it may retry.
func SetRetryAfter(w http.ResponseWriter, d time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
}
