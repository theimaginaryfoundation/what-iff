package discordrelay

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

// botCache keeps one value per bot read from the store, so a message costs no database read:
// each bot's value is read at most once every ttl. The gateway hands messages over
// concurrently, so the messages that find a bot's value cold or expired at the same moment
// share one read. A failed read is logged, keeps the value read before (or the zero value) and
// is tried again after retry.
type botCache[T any] struct {
	ttl, retry time.Duration
	// read loads a bot's value; what names it in the log when that fails.
	read func(ctx context.Context, botID uuid.UUID) (T, error)
	what string

	mu      sync.Mutex
	entries map[uuid.UUID]cachedValue[T]
	group   singleflight.Group
}

type cachedValue[T any] struct {
	value T
	// expires is when the value is read again.
	expires time.Time
}

// get is botID's value, read again once it has expired.
func (c *botCache[T]) get(ctx context.Context, botID uuid.UUID, log *zap.Logger) T {
	if v, ok := c.fresh(botID); ok {
		return v
	}
	v, _, _ := c.group.Do(botID.String(), func() (any, error) {
		// Another message may have refreshed the value while this one waited for its turn.
		if v, ok := c.fresh(botID); ok {
			return v, nil
		}
		c.mu.Lock()
		before := c.entries[botID].value
		c.mu.Unlock()
		v, err := c.read(ctx, botID)
		expires := time.Now().Add(c.ttl)
		if err != nil {
			log.Warn("discord relay: read "+c.what, zap.String("bot_id", botID.String()), zap.Error(err))
			v, expires = before, time.Now().Add(c.retry)
		}
		c.mu.Lock()
		if c.entries == nil {
			c.entries = map[uuid.UUID]cachedValue[T]{}
		}
		c.entries[botID] = cachedValue[T]{value: v, expires: expires}
		c.mu.Unlock()
		return v, nil
	})
	// The shared call never fails (a failed read is handled inside it); the comma-ok form keeps
	// a nil result (a bot with nothing stored) from ever panicking here.
	value, _ := v.(T)
	return value
}

// fresh is botID's cached value while it has not expired.
func (c *botCache[T]) fresh(botID uuid.UUID) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cached, ok := c.entries[botID]
	if !ok || !time.Now().Before(cached.expires) {
		var zero T
		return zero, false
	}
	return cached.value, true
}
