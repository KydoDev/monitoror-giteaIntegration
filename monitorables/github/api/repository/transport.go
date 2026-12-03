package repository

import (
	"container/list"
	"errors"
	"io"
	"net/http"
	"sync"
)

const (
	// maxResponseBodySize bounds every response body read from GitHub, before the HTTP cache buffers it
	maxResponseBodySize = 8 << 20 // 8 MiB
	// maxHTTPCacheSize bounds the responses kept by the HTTP cache to revalidate them (ETag)
	maxHTTPCacheSize = 32 << 20 // 32 MiB
)

var errResponseTooLarge = errors.New("github response body is too large")

type (
	// limitBodyTransport fails the read of a response body larger than maxSize, so neither the HTTP cache
	// nor the callers hold more than that in memory
	limitBodyTransport struct {
		base    http.RoundTripper
		maxSize int64
	}

	limitedBody struct {
		io.ReadCloser
		remaining int64
	}

	// boundedCache is an httpcache.Cache that keeps maxSize bytes of responses at most,
	// dropping the least recently used ones
	boundedCache struct {
		mutex   sync.Mutex
		maxSize int
		size    int
		order   *list.List // front: most recently used
		entries map[string]*list.Element
	}

	cacheEntry struct {
		key   string
		value []byte
	}
)

func (t *limitBodyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.Body != nil {
		response.Body = &limitedBody{ReadCloser: response.Body, remaining: t.maxSize}
	}
	return response, nil
}

// Read reads up to one byte past the limit, to tell a body of exactly the limit from a larger one
func (b *limitedBody) Read(p []byte) (int, error) {
	if b.remaining < 0 {
		return 0, errResponseTooLarge
	}
	if int64(len(p)) > b.remaining+1 {
		p = p[:b.remaining+1]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	if b.remaining < 0 {
		return n, errResponseTooLarge
	}
	return n, err
}

func newBoundedCache(maxSize int) *boundedCache {
	return &boundedCache{maxSize: maxSize, order: list.New(), entries: make(map[string]*list.Element)}
}

func (c *boundedCache) Get(key string) ([]byte, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(element)
	return element.Value.(*cacheEntry).value, true
}

func (c *boundedCache) Set(key string, value []byte) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.remove(key)
	if len(value) > c.maxSize {
		return
	}
	c.entries[key] = c.order.PushFront(&cacheEntry{key: key, value: value})
	c.size += len(value)
	for c.size > c.maxSize {
		c.remove(c.order.Back().Value.(*cacheEntry).key)
	}
}

func (c *boundedCache) Delete(key string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.remove(key)
}

// remove removes key; the mutex must be held
func (c *boundedCache) remove(key string) {
	if element, ok := c.entries[key]; ok {
		c.order.Remove(element)
		delete(c.entries, key)
		c.size -= len(element.Value.(*cacheEntry).value)
	}
}
