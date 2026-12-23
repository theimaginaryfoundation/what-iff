package docextract

import "sync"

// recentSize is how many results are kept: at most recentSize times limits.output bytes.
const recentSize = 8

// cacheKey is a file's content, so a hit is only possible for a caller that holds the same bytes.
type cacheKey struct {
	kind Kind
	sum  [32]byte
}

// resultCache keeps the last few results, the oldest replaced first.
type resultCache struct {
	mu      sync.Mutex
	keys    [recentSize]cacheKey
	results map[cacheKey]Text
	next    int
}

var recent = &resultCache{results: map[cacheKey]Text{}}

func (c *resultCache) get(key cacheKey) (Text, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.results[key]
	return t, ok
}

func (c *resultCache) put(key cacheKey, t Text) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.results[key]; ok {
		return
	}
	delete(c.results, c.keys[c.next])
	c.keys[c.next] = key
	c.results[key] = t
	c.next = (c.next + 1) % recentSize
}
