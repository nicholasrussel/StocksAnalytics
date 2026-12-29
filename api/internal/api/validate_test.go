package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/tripleboys27/stock-dashboard/api/internal/store"
)

func TestNormalizeTicker(t *testing.T) {
	good := map[string]string{"aapl": "AAPL", " msft ": "MSFT", "BRK.B": "BRK.B", "bf-b": "BF-B", "T": "T", "BRKB1": "BRKB1"}
	for in, want := range good {
		if got, ok := normalizeTicker(in); !ok || got != want {
			t.Errorf("normalizeTicker(%q) = %q,%v want %q,true", in, got, ok, want)
		}
	}
	bad := []string{"", "1AAPL", "AAPL&token=x", "AAPL/../x", "A B", "TOOLONGTICKER", "AAPL%20", "<script>", "AA\nPL", "AA..B", "-A"}
	for _, in := range bad {
		if got, ok := normalizeTicker(in); ok {
			t.Errorf("normalizeTicker(%q) accepted as %q", in, got)
		}
	}
}

func TestCleanName(t *testing.T) {
	if _, ok := cleanName(strings.Repeat("a", maxNameLen+1)); ok {
		t.Error("over-long name accepted")
	}
	if _, ok := cleanName("Apple\x00Inc"); ok {
		t.Error("control character accepted")
	}
	if got, ok := cleanName("  Apple Inc.  "); !ok || got != "Apple Inc." {
		t.Errorf("cleanName = %q,%v", got, ok)
	}
	if got, ok := cleanName(""); !ok || got != "" {
		t.Errorf("empty name must be allowed, got %q,%v", got, ok)
	}
}

// Invalid input must be rejected before the database is touched, so a Server
// with a nil db is enough to prove the validation paths.
func TestWatchlistInputRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &Server{}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &store.User{ID: "u1"}) })
	r.POST("/watchlist", s.addToWatchlist)
	r.DELETE("/watchlist/:ticker", s.removeFromWatchlist)
	r.GET("/stocks/:ticker/news", s.getStockNews)
	r.GET("/stocks/compare", s.compareStocks)

	long := strings.Repeat("x", maxNameLen+1)
	tests := []struct {
		name, method, path, body string
	}{
		{"bad ticker", "POST", "/watchlist", `{"ticker":"AAPL&x=1"}`},
		{"missing ticker", "POST", "/watchlist", `{"name":"x"}`},
		{"bad status", "POST", "/watchlist", `{"ticker":"AAPL","status":"owned"}`},
		{"long name", "POST", "/watchlist", `{"ticker":"AAPL","name":"` + long + `"}`},
		{"not json", "POST", "/watchlist", `{`},
		{"delete bad ticker", "DELETE", "/watchlist/a%20b", ""},
		{"news bad ticker", "GET", "/stocks/AAPL%26token=x/news", ""},
		{"compare bad ticker", "GET", "/stocks/compare?tickers=AAPL,a%20b", ""},
		{"compare empty", "GET", "/stocks/compare?tickers=,,", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
			}
		})
	}
}
