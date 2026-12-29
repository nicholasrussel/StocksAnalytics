package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tripleboys27/stock-dashboard/api/internal/store"
)

func TestRateLimiter(t *testing.T) {
	rl := newRateLimiter(3, 50*time.Millisecond)
	for i := 0; i < 3; i++ {
		if !rl.allow("a") {
			t.Fatalf("request %d should pass", i+1)
		}
	}
	if rl.allow("a") {
		t.Error("4th request in the window must be blocked")
	}
	if !rl.allow("b") {
		t.Error("another key must have its own budget")
	}
	time.Sleep(60 * time.Millisecond)
	if !rl.allow("a") {
		t.Error("budget must reset after the window")
	}
}

func TestRateLimitMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &store.User{ID: c.GetHeader("X-U")}) })
	r.GET("/x", rateLimit(2, time.Minute), func(c *gin.Context) { c.Status(http.StatusOK) })

	do := func(u string) int {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("X-U", u)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	if do("u1") != 200 || do("u1") != 200 {
		t.Fatal("first two requests must pass")
	}
	if got := do("u1"); got != http.StatusTooManyRequests {
		t.Errorf("3rd request = %d, want 429", got)
	}
	if got := do("u2"); got != 200 {
		t.Errorf("other user = %d, want 200", got)
	}
}

func TestTTLCache(t *testing.T) {
	c := newTTLCache(2)
	c.set("a", time.Minute, 1)
	if v, ok := c.get("a"); !ok || v.(int) != 1 {
		t.Fatal("hit expected")
	}
	c.set("short", 10*time.Millisecond, 2)
	time.Sleep(20 * time.Millisecond)
	if _, ok := c.get("short"); ok {
		t.Error("expired entry returned")
	}
	c.set("b", time.Minute, 3)
	c.set("c", time.Minute, 4) // full of live entries: must not grow unbounded
	if len(c.m) > 2 {
		t.Errorf("cache grew to %d, max 2", len(c.m))
	}
}
