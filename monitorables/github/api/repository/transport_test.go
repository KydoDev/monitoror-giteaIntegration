package repository

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLimitBodyTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("x", 10))
	}))
	t.Cleanup(server.Close)

	for maxSize, expectedErr := range map[int64]error{10: nil, 9: errResponseTooLarge} {
		client := &http.Client{Transport: &limitBodyTransport{base: http.DefaultTransport, maxSize: maxSize}}
		response, err := client.Get(server.URL)
		if assert.NoError(t, err) {
			data, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			assert.Equal(t, expectedErr, err)
			if expectedErr == nil {
				assert.Len(t, data, 10)
			} else {
				assert.LessOrEqual(t, len(data), 10)
				// Still failing after the limit
				_, err = response.Body.Read(make([]byte, 4))
				assert.Equal(t, errResponseTooLarge, err)
			}
		}
	}
}

func TestLimitBodyTransport_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	server.Close()

	client := &http.Client{Transport: &limitBodyTransport{base: http.DefaultTransport, maxSize: 10}}
	response, err := client.Get(server.URL)
	if assert.Error(t, err) {
		assert.Nil(t, response)
	} else {
		_ = response.Body.Close()
	}
}

func TestBoundedCache(t *testing.T) {
	cache := newBoundedCache(10)

	cache.Set("a", []byte("1234"))
	cache.Set("b", []byte("1234"))
	value, ok := cache.Get("a") // a is now the most recently used
	assert.True(t, ok)
	assert.Equal(t, []byte("1234"), value)

	cache.Set("c", []byte("1234")) // over 10 bytes: drops b, the least recently used
	_, ok = cache.Get("b")
	assert.False(t, ok)
	_, ok = cache.Get("a")
	assert.True(t, ok)
	assert.Equal(t, 8, cache.size)

	cache.Set("a", []byte("12")) // replacing counts the new size only
	assert.Equal(t, 6, cache.size)

	cache.Set("big", []byte(strings.Repeat("x", 11))) // larger than the cache: not kept
	_, ok = cache.Get("big")
	assert.False(t, ok)

	cache.Delete("a")
	cache.Delete("missing")
	_, ok = cache.Get("a")
	assert.False(t, ok)
	assert.Equal(t, 4, cache.size)
}
