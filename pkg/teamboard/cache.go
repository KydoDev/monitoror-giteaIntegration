// Package teamboard holds the helpers shared by the team board tiles of the git forges (Gitea, GitHub):
// a small TTL cache and the short formats of ages, durations and due dates.
package teamboard

import (
	"strings"
	"sync"
	"time"
)

// MaxEntries bounds a TTLCache: keys come from tile params, which anyone reaching Monitoror can choose.
const MaxEntries = 1000

// TTLCache keeps the slow-changing data of the team board tiles (repository lists, counts, commit activity)
// for a while, so a wallboard refreshing every 10 seconds does not query the forge for each of them every time.
type TTLCache struct {
	mutex   sync.Mutex
	entries map[string]ttlEntry
}

type ttlEntry struct {
	value   interface{}
	expires time.Time
}

func NewTTLCache() *TTLCache {
	return &TTLCache{entries: make(map[string]ttlEntry)}
}

// Get returns the cached value of key, or loads it and keeps it for ttl. Errors are not cached.
// A nil cache always loads.
func (c *TTLCache) Get(key string, ttl time.Duration, now time.Time, load func() (interface{}, error)) (interface{}, error) {
	if c == nil {
		return load()
	}

	c.mutex.Lock()
	entry, ok := c.entries[key]
	c.mutex.Unlock()
	if ok && now.Before(entry.expires) {
		return entry.value, nil
	}

	value, err := load()
	if err != nil {
		return nil, err
	}

	c.mutex.Lock()
	if len(c.entries) >= MaxEntries {
		c.evict(now)
	}
	c.entries[key] = ttlEntry{value: value, expires: now.Add(ttl)}
	c.mutex.Unlock()

	return value, nil
}

// Len returns the number of entries, expired ones included
func (c *TTLCache) Len() int {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return len(c.entries)
}

// evict removes the expired entries, or all of them when none is expired. The mutex must be held.
func (c *TTLCache) evict(now time.Time) {
	for key, entry := range c.entries {
		if !now.Before(entry.expires) {
			delete(c.entries, key)
		}
	}
	if len(c.entries) >= MaxEntries {
		c.entries = make(map[string]ttlEntry)
	}
}

// CacheKey joins parts with a separator that cannot appear in forge names or params
func CacheKey(parts ...string) string {
	return strings.Join(parts, "\x00")
}
