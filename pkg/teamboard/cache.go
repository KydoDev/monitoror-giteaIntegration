// Package teamboard holds the helpers shared by the team board tiles of the git forges (Gitea, GitHub):
// a small TTL cache and the short formats of ages, durations and due dates.
package teamboard

import (
	"errors"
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
	loads   map[string]*ttlLoad
}

type ttlEntry struct {
	value   interface{}
	err     error
	expires time.Time
}

// ttlLoad is a load in progress: concurrent Gets of the same key wait for it instead of loading again
type ttlLoad struct {
	done  chan struct{}
	value interface{}
	err   error
}

// cachedError is an error that Get keeps for ttl, see CacheError
type cachedError struct {
	err error
	ttl time.Duration
}

func (e *cachedError) Error() string { return e.err.Error() }
func (e *cachedError) Unwrap() error { return e.err }

// CacheError makes Get keep err for ttl when a load returns it, so a load that keeps failing
// is not repeated on every refresh. Get returns err itself.
func CacheError(err error, ttl time.Duration) error {
	return &cachedError{err: err, ttl: ttl}
}

func NewTTLCache() *TTLCache {
	return &TTLCache{entries: make(map[string]ttlEntry), loads: make(map[string]*ttlLoad)}
}

// Get returns the cached value of key, or loads it and keeps it for ttl. Concurrent Gets of a key share
// one load. Errors are not cached, unless the load wraps them with CacheError. A nil cache always loads.
// A load must not Get its own key.
func (c *TTLCache) Get(key string, ttl time.Duration, now time.Time, load func() (interface{}, error)) (interface{}, error) {
	if c == nil {
		return load()
	}

	c.mutex.Lock()
	if entry, ok := c.entries[key]; ok && now.Before(entry.expires) {
		c.mutex.Unlock()
		return entry.value, entry.err
	}
	if inProgress, ok := c.loads[key]; ok {
		c.mutex.Unlock()
		<-inProgress.done
		return inProgress.value, inProgress.err
	}
	inProgress := &ttlLoad{done: make(chan struct{})}
	c.loads[key] = inProgress
	c.mutex.Unlock()

	var entry *ttlEntry
	defer func() {
		c.mutex.Lock()
		delete(c.loads, key)
		if entry != nil {
			if len(c.entries) >= MaxEntries {
				c.evict(now)
			}
			c.entries[key] = *entry
		}
		c.mutex.Unlock()
		close(inProgress.done)
	}()

	value, err := load()
	var cached *cachedError
	switch {
	case errors.As(err, &cached):
		value, err = nil, cached.err
		entry = &ttlEntry{err: err, expires: now.Add(cached.ttl)}
	case err != nil:
		value = nil
	default:
		entry = &ttlEntry{value: value, expires: now.Add(ttl)}
	}
	inProgress.value, inProgress.err = value, err

	return value, err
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
