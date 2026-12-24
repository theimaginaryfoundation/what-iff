package slackrelay

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// nameCache remembers workspace members' display names (users.info) per app, so a busy channel
// does not ask Slack for the same person on every message. A failed lookup is remembered too, for
// failedNameTTL, with the name known before it or "".
type nameCache struct {
	ttl time.Duration

	mu      sync.Mutex
	entries map[nameKey]nameEntry
}

type nameKey struct {
	app  uuid.UUID
	user string
}

type nameEntry struct {
	name string
	at   time.Time
}

// failedNameTTL is how long a failed lookup is not tried again.
const failedNameTTL = 30 * time.Second

// maxCachedNames bounds the cache; past it, the cache starts over.
const maxCachedNames = 5000

func (c *nameCache) get(ctx context.Context, slack Slack, app models.SlackAppCredentials, userID string) nameEntry {
	if userID == "" {
		return nameEntry{}
	}
	key := nameKey{app: app.ID, user: userID}
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && time.Since(e.at) < c.ttl {
		return e
	}
	fresh := nameEntry{name: e.name, at: time.Now().Add(failedNameTTL - c.ttl)} // on a failed lookup, keep what we had
	if u, err := slack.UserInfo(ctx, app.BotToken, userID); err == nil && u != nil {
		fresh = nameEntry{name: u.DisplayName(), at: time.Now()}
	}
	e = fresh
	c.mu.Lock()
	if c.entries == nil || len(c.entries) >= maxCachedNames {
		c.entries = map[nameKey]nameEntry{}
	}
	c.entries[key] = e
	c.mu.Unlock()
	return e
}
