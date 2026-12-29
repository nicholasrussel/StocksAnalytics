package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tripleboys27/stock-dashboard/api/internal/store"
)

// Both helpers below keep state in process memory. On a serverless platform
// each warm instance has its own copy, so they cut repeat upstream calls and
// stop a runaway client, but they are not a hard global quota.

// ttlCache holds short-lived upstream results (news, analysis, quotes) shared
// by all users, so repeated page views do not each spend API quota.
type ttlCache struct {
	mu  sync.Mutex
	max int
	m   map[string]cacheEntry
}

type cacheEntry struct {
	val any
	exp time.Time
}

func newTTLCache(max int) *ttlCache { return &ttlCache{max: max, m: make(map[string]cacheEntry)} }

func (c *ttlCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || time.Now().After(e.exp) {
		delete(c.m, key)
		return nil, false
	}
	return e.val, true
}

func (c *ttlCache) set(key string, ttl time.Duration, val any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if len(c.m) >= c.max {
		for k, e := range c.m {
			if now.After(e.exp) {
				delete(c.m, k)
			}
		}
		if len(c.m) >= c.max { // still full of live entries: start over
			c.m = make(map[string]cacheEntry)
		}
	}
	c.m[key] = cacheEntry{val: val, exp: now.Add(ttl)}
}

// serveCached writes the cached value for key as JSON and reports whether it did.
func (s *Server) serveCached(c *gin.Context, key string) bool {
	if v, ok := s.cache.get(key); ok {
		c.JSON(http.StatusOK, v)
		return true
	}
	return false
}

// rateLimiter is a fixed-window counter per key.
type rateLimiter struct {
	mu      sync.Mutex
	window  time.Duration
	limit   int
	buckets map[string]*bucket
}

type bucket struct {
	start time.Time
	n     int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{window: window, limit: limit, buckets: make(map[string]*bucket)}
}

// allow counts one request for key and reports whether it is within the limit.
func (r *rateLimiter) allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if len(r.buckets) > 1024 {
		for k, b := range r.buckets {
			if now.Sub(b.start) > r.window {
				delete(r.buckets, k)
			}
		}
	}
	b := r.buckets[key]
	if b == nil || now.Sub(b.start) > r.window {
		r.buckets[key] = &bucket{start: now, n: 1}
		return true
	}
	b.n++
	return b.n <= r.limit
}

// rateLimit limits each signed-in user. It must run after userMiddleware.
func rateLimit(limit int, window time.Duration) gin.HandlerFunc {
	rl := newRateLimiter(limit, window)
	return func(c *gin.Context) {
		user, ok := c.Get("user")
		if !ok {
			c.Next()
			return
		}
		if !rl.allow(user.(*store.User).ID) {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
