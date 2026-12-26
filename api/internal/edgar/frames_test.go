package edgar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := NewClient("TestAgent test")
	c.dataURL = srv.URL
	return c
}

func TestFrameParsesAndSendsUserAgent(t *testing.T) {
	var gotPath, gotUA string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotUA = r.URL.Path, r.Header.Get("User-Agent")
		w.Write([]byte(`{"data":[{"cik":1,"val":1500000},{"cik":2,"val":-30}]}`))
	})

	m, err := c.Frame(context.Background(), "Revenues", "CY2026Q3", "USD")
	if err != nil {
		t.Fatal(err)
	}
	if m[1] != 1.5e6 || m[2] != -30 || len(m) != 2 {
		t.Errorf("unexpected frame: %v", m)
	}
	if gotPath != "/api/xbrl/frames/us-gaap/Revenues/USD/CY2026Q3.json" {
		t.Errorf("path = %s", gotPath)
	}
	if gotUA != "TestAgent test" {
		t.Errorf("SEC requires a User-Agent; got %q", gotUA)
	}
}

func TestFrameNotFoundIsEmpty(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	m, err := c.Frame(context.Background(), "SalesRevenueNet", "CY2026Q3", "USD")
	if err != nil || len(m) != 0 {
		t.Errorf("a missing concept should be an empty frame, got %v, %v", m, err)
	}
}

func TestFrameFirstPrefersEarlierTag(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/TagA/"):
			w.Write([]byte(`{"data":[{"cik":1,"val":10}]}`))
		case strings.Contains(r.URL.Path, "/TagB/"):
			w.Write([]byte(`{"data":[{"cik":1,"val":99},{"cik":2,"val":20}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	m, err := c.FrameFirst(context.Background(), []string{"TagA", "TagB", "TagC"}, "CY2026Q3", "USD")
	if err != nil {
		t.Fatal(err)
	}
	if m[1] != 10 || m[2] != 20 {
		t.Errorf("first tag should win per company: %v", m)
	}
}

func TestFrameServerErrorSurfaces(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	if _, err := c.Frame(context.Background(), "Revenues", "CY2026Q3", "USD"); err == nil {
		t.Errorf("a 403 must not be mistaken for an empty frame")
	}
}

func TestRawDocName(t *testing.T) {
	cases := map[string]string{
		"xslF345X06/form4.xml":    "form4.xml", // SEC's HTML rendering path
		"form4.xml":               "form4.xml",
		"wk-form4_1700000000.xml": "wk-form4_1700000000.xml",
		"xslF345X05/doc4.xml":     "doc4.xml",
	}
	for in, want := range cases {
		if got := rawDocName(in); got != want {
			t.Errorf("rawDocName(%q) = %q, want %q", in, got, want)
		}
	}
}
