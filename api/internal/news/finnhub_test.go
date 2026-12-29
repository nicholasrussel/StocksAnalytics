package news

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type captureTransport struct{ req *http.Request }

func (c *captureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.req = r
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[]`)), Header: http.Header{}}, nil
}

func TestFinnhubKeyIsHeaderAndParamsAreEscaped(t *testing.T) {
	const key = "SECRETKEY"
	ct := &captureTransport{}
	c := NewFinnhubClient(key)
	c.http = &http.Client{Transport: ct}
	ctx := context.Background()

	calls := map[string]func(){
		"company-news": func() { c.FetchCompanyNews(ctx, "A&token=evil", time.Now(), time.Now()) },
		"news":         func() { c.FetchMarketNews(ctx, "general&x=1") },
		"quote":        func() { c.GetQuote(ctx, "A&token=evil") },
	}
	for name, call := range calls {
		ct.req = nil
		call()
		if ct.req == nil {
			t.Fatalf("%s: no request made", name)
		}
		if got := ct.req.Header.Get("X-Finnhub-Token"); got != key {
			t.Errorf("%s: header token = %q", name, got)
		}
		u := ct.req.URL.String()
		if strings.Contains(u, key) || strings.Contains(u, "token=") {
			t.Errorf("%s: key or token param leaked into URL %s", name, u)
		}
		if ct.req.URL.Query().Has("x") {
			t.Errorf("%s: injected parameter survived: %s", name, u)
		}
	}
	if got := ct.req.URL.Query().Get("symbol"); got != "A&token=evil" {
		t.Errorf("quote symbol not preserved as a single escaped value: %q", got)
	}
}
