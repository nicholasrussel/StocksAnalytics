package news

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Item struct {
	Headline    string    `json:"headline"`
	Source      string    `json:"source"`
	URL         string    `json:"url"`
	Summary     string    `json:"summary"`
	Image       string    `json:"image"`
	Category    string    `json:"category"`
	PublishedAt time.Time `json:"published_at"`
}

// Snippet returns the summary cut to at most max runes, so multi-byte
// characters are never split.
func (i Item) Snippet(max int) string {
	r := []rune(strings.TrimSpace(i.Summary))
	if len(r) <= max {
		return string(r)
	}
	return strings.TrimSpace(string(r[:max])) + "…"
}

type FinnhubClient struct {
	apiKey string
	http   *http.Client

	// Used only by the paced methods in finnhub_market.go (screener).
	paceMu  sync.Mutex
	paceAt  time.Time
	minGap  time.Duration
	retryIn time.Duration // wait after HTTP 429 before the single retry
}

func NewFinnhubClient(apiKey string) *FinnhubClient {
	return &FinnhubClient{
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 10 * time.Second},
		minGap:  1100 * time.Millisecond, // free tier: 60 calls/minute
		retryIn: 15 * time.Second,
	}
}

// get issues a GET to a Finnhub endpoint. Parameters are query-escaped and the
// key travels in a header, so it never appears in a URL (and therefore never in
// a logged network error). The caller closes the body.
func (c *FinnhubClient) get(ctx context.Context, endpoint string, params url.Values) (*http.Response, error) {
	u := "https://finnhub.io/api/v1/" + endpoint
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Finnhub-Token", c.apiKey)
	return c.http.Do(req)
}

func (c *FinnhubClient) FetchMarketNews(ctx context.Context, category string) ([]Item, error) {
	resp, err := c.get(ctx, "news", url.Values{"category": {category}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("finnhub: status %d", resp.StatusCode)
	}
	var raw []struct {
		Datetime int64  `json:"datetime"`
		Headline string `json:"headline"`
		Source   string `json:"source"`
		Summary  string `json:"summary"`
		Image    string `json:"image"`
		Category string `json:"category"`
		URL      string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(raw))
	for _, r := range raw {
		if r.URL == "" || r.Headline == "" {
			continue
		}
		items = append(items, Item{
			Headline:    r.Headline,
			Source:      r.Source,
			URL:         r.URL,
			Summary:     r.Summary,
			Image:       r.Image,
			Category:    r.Category,
			PublishedAt: time.Unix(r.Datetime, 0),
		})
	}
	return items, nil
}

// ETFQuote holds the latest price and daily change for a symbol.
type ETFQuote struct {
	Symbol    string
	Price     float64 `json:"c"`  // current price
	Change    float64 `json:"d"`  // change (absolute)
	ChangePct float64 `json:"dp"` // change percent
}

// GetQuote fetches the real-time quote for a single symbol (stock or ETF) from Finnhub.
func (c *FinnhubClient) GetQuote(ctx context.Context, symbol string) (*ETFQuote, error) {
	resp, err := c.get(ctx, "quote", url.Values{"symbol": {symbol}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("finnhub: quote %s status %d", symbol, resp.StatusCode)
	}
	var q ETFQuote
	if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
		return nil, err
	}
	if q.Price == 0 {
		return nil, fmt.Errorf("finnhub: no quote data for %s", symbol)
	}
	q.Symbol = symbol
	return &q, nil
}

func (c *FinnhubClient) FetchCompanyNews(ctx context.Context, ticker string, from, to time.Time) ([]Item, error) {
	resp, err := c.get(ctx, "company-news", url.Values{
		"symbol": {ticker},
		"from":   {from.Format("2006-01-02")},
		"to":     {to.Format("2006-01-02")},
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("finnhub: status %d", resp.StatusCode)
	}

	var raw []struct {
		Datetime int64  `json:"datetime"`
		Headline string `json:"headline"`
		Source   string `json:"source"`
		Summary  string `json:"summary"`
		Image    string `json:"image"`
		Category string `json:"category"`
		URL      string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}

	items := make([]Item, 0, len(raw))
	for _, r := range raw {
		if r.URL == "" || r.Headline == "" {
			continue
		}
		items = append(items, Item{
			Headline:    r.Headline,
			Source:      r.Source,
			URL:         r.URL,
			Summary:     r.Summary,
			Image:       r.Image,
			Category:    r.Category,
			PublishedAt: time.Unix(r.Datetime, 0),
		})
	}
	return items, nil
}
