package teamboard

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

var now = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func TestTTLCache(t *testing.T) {
	cache := NewTTLCache()
	loads := 0
	load := func() (interface{}, error) { loads++; return loads, nil }

	value, _ := cache.Get("k", time.Minute, now, load)
	assert.Equal(t, 1, value)
	value, _ = cache.Get("k", time.Minute, now.Add(30*time.Second), load)
	assert.Equal(t, 1, value)
	value, _ = cache.Get("k", time.Minute, now.Add(time.Minute), load)
	assert.Equal(t, 2, value)

	_, err := cache.Get("e", time.Minute, now, func() (interface{}, error) { return nil, errors.New("boom") })
	assert.Error(t, err)
	value, _ = cache.Get("e", time.Minute, now, load)
	assert.Equal(t, 3, value, "errors are not cached")

	var nilCache *TTLCache
	value, _ = nilCache.Get("k", time.Minute, now, load)
	assert.Equal(t, 4, value)
}

func TestTTLCache_CachedError(t *testing.T) {
	cache := NewTTLCache()
	boom := errors.New("boom")
	loads := 0
	load := func() (interface{}, error) { loads++; return nil, CacheError(boom, time.Minute) }

	_, err := cache.Get("k", time.Hour, now, load)
	assert.Equal(t, boom, err)
	_, err = cache.Get("k", time.Hour, now.Add(30*time.Second), load)
	assert.Equal(t, boom, err)
	assert.Equal(t, 1, loads, "kept for its own ttl")
	assert.Equal(t, "boom", CacheError(boom, time.Minute).Error())

	_, _ = cache.Get("k", time.Hour, now.Add(time.Minute), load)
	assert.Equal(t, 2, loads)
}

func TestTTLCache_SharedLoad(t *testing.T) {
	cache := NewTTLCache()
	var loads int32
	release := make(chan struct{})
	load := func() (interface{}, error) { //nolint:unparam // the signature of a load
		atomic.AddInt32(&loads, 1)
		<-release
		return "v", nil
	}

	var wait sync.WaitGroup
	values := make([]interface{}, 5)
	for i := range values {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			values[i], _ = cache.Get("k", time.Minute, now, load)
		}(i)
	}
	// Let every Get reach the cache before the load ends
	for {
		cache.mutex.Lock()
		started := len(cache.loads) == 1
		cache.mutex.Unlock()
		if started && atomic.LoadInt32(&loads) == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wait.Wait()

	assert.Equal(t, int32(1), atomic.LoadInt32(&loads))
	for _, value := range values {
		assert.Equal(t, "v", value)
	}
}

func TestTTLCache_Bounded(t *testing.T) {
	cache := NewTTLCache()
	load := func() (interface{}, error) { return 1, nil }

	for i := 0; i < MaxEntries; i++ {
		_, _ = cache.Get(CacheKey("k", string(rune('a'+i%26)), time.Duration(i).String()), time.Minute, now, load)
	}
	assert.Equal(t, MaxEntries, cache.Len())

	// Expired entries are removed first
	_, _ = cache.Get("new", time.Minute, now.Add(time.Hour), load)
	assert.Equal(t, 1, cache.Len())

	// Without expired entries, the cache starts over
	for i := 0; i < MaxEntries; i++ {
		_, _ = cache.Get(CacheKey("x", time.Duration(i).String()), time.Hour, now.Add(time.Hour), load)
	}
	assert.LessOrEqual(t, cache.Len(), MaxEntries)
}

func TestCacheKey(t *testing.T) {
	assert.NotEqual(t, CacheKey("a b", "c"), CacheKey("a", "b c"))
}

func TestFormats(t *testing.T) {
	assert.Equal(t, "now", HumanizeAge(now, now.Add(-30*time.Second)))
	assert.Equal(t, "12m", HumanizeAge(now, now.Add(-12*time.Minute)))
	assert.Equal(t, "3h", HumanizeAge(now, now.Add(-3*time.Hour)))
	assert.Equal(t, "5d", HumanizeAge(now, now.AddDate(0, 0, -5)))
	assert.Equal(t, "45s", HumanizeDuration(45*time.Second))
	assert.Equal(t, "3m", HumanizeDuration(3*time.Minute))
	assert.Equal(t, "1h05", HumanizeDuration(65*time.Minute))
	assert.Equal(t, "1 bug", Pluralize(1, "bug"))
	assert.Equal(t, "2 bugs", Pluralize(2, "bug"))
	assert.Equal(t, "due today", HumanizeDue(0))
	assert.Equal(t, "due tomorrow", HumanizeDue(1))
	assert.Equal(t, "due in 3 days", HumanizeDue(3))
	assert.Equal(t, "1 day overdue", HumanizeDue(-1))
	assert.Equal(t, "4 days overdue", HumanizeDue(-4))
	assert.True(t, HasLabel([]string{"Bug"}, "bug"))
	assert.False(t, HasLabel(nil, "bug"))
	assert.Equal(t, "x", DefaultOr("", "x"))
	assert.Equal(t, "y", DefaultOr("y", "x"))
}

func TestJoinDetails(t *testing.T) {
	assert.Equal(t, "v2 · 50%", JoinDetails("v2", "", "50%"))
	assert.Equal(t, "v3", JoinDetails("v3", ""))
	assert.Empty(t, JoinDetails())
}

func TestWeeklyCounts(t *testing.T) {
	dates := []time.Time{now, now.Add(time.Hour), now.AddDate(0, 0, -8), now.AddDate(0, 0, -30)}
	assert.Equal(t, []string{"0", "1", "2"}, WeeklyCounts(now, dates, 3))
}

func TestDaysUntil_DaylightSavingTime(t *testing.T) {
	rome, err := time.LoadLocation("Europe/Rome")
	if !assert.NoError(t, err) {
		return
	}
	// 25 October 2026 lasts 25 hours in Rome
	local := time.Date(2026, 10, 24, 23, 30, 0, 0, rome)
	assert.Equal(t, 2, DaysUntil(local, time.Date(2026, 10, 26, 0, 30, 0, 0, rome)))
	// Due date stored in UTC, still the next day in Rome
	assert.Equal(t, 1, DaysUntil(local, time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC)))
}
