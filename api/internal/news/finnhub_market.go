package news

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// The methods in this file are used by the screener, which makes hundreds of
// calls per run. They send the key in a header (so it never appears in logged
// errors) and are spaced out to stay under Finnhub's free-tier rate limit.

// FinnhubProfile is the part of /stock/profile2 the screener needs.
type FinnhubProfile struct {
	Name      string
	Industry  string
	MarketCap float64 // USD (Finnhub reports millions)
}

// FinnhubMetrics is the part of /stock/metric the screener needs. A nil field
// means Finnhub did not report it.
type FinnhubMetrics struct {
	AvgVolume3M *float64 // shares per day
	PSTTM       *float64
	Return52W   *float64 // percent, e.g. 35.2 means +35.2%
}

func (c *FinnhubClient) pace(ctx context.Context) error {
	c.paceMu.Lock()
	wait := c.minGap - time.Since(c.paceAt)
	if wait < 0 {
		wait = 0
	}
	c.paceAt = time.Now().Add(wait)
	c.paceMu.Unlock()

	if wait == 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

func (c *FinnhubClient) getJSON(ctx context.Context, endpoint string, params url.Values, out any) error {
	u := "https://finnhub.io/api/v1/" + endpoint + "?" + params.Encode()
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.pace(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-Finnhub-Token", c.apiKey)

		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("finnhub: %s: %w", endpoint, err)
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt == 0 {
			resp.Body.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(c.retryIn):
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("finnhub: %s status %d", endpoint, resp.StatusCode)
		}
		err = json.NewDecoder(resp.Body).Decode(out)
		resp.Body.Close()
		return err
	}
	return fmt.Errorf("finnhub: %s rate limited", endpoint)
}

// CompanyProfile returns name, industry and market cap for a US ticker.
func (c *FinnhubClient) CompanyProfile(ctx context.Context, symbol string) (*FinnhubProfile, error) {
	var raw struct {
		Name      string  `json:"name"`
		Industry  string  `json:"finnhubIndustry"`
		MarketCap float64 `json:"marketCapitalization"`
	}
	if err := c.getJSON(ctx, "stock/profile2", url.Values{"symbol": {symbol}}, &raw); err != nil {
		return nil, err
	}
	if raw.Name == "" {
		return nil, fmt.Errorf("finnhub: no profile for %s", symbol)
	}
	return &FinnhubProfile{
		Name:      raw.Name,
		Industry:  raw.Industry,
		MarketCap: raw.MarketCap * 1e6,
	}, nil
}

// BasicMetrics returns trading volume, price/sales and 52-week return.
func (c *FinnhubClient) BasicMetrics(ctx context.Context, symbol string) (*FinnhubMetrics, error) {
	var raw struct {
		Metric map[string]any `json:"metric"`
	}
	if err := c.getJSON(ctx, "stock/metric", url.Values{"symbol": {symbol}, "metric": {"all"}}, &raw); err != nil {
		return nil, err
	}
	num := func(key string) *float64 {
		f, ok := raw.Metric[key].(float64)
		if !ok {
			return nil
		}
		return &f
	}
	m := &FinnhubMetrics{
		PSTTM:     num("psTTM"),
		Return52W: num("52WeekPriceReturnDaily"),
	}
	if v := num("3MonthAverageTradingVolume"); v != nil { // reported in millions of shares
		s := *v * 1e6
		m.AvgVolume3M = &s
	}
	return m, nil
}

// Price returns the latest price of a stock or ETF.
func (c *FinnhubClient) Price(ctx context.Context, symbol string) (float64, error) {
	var raw struct {
		Current float64 `json:"c"`
	}
	if err := c.getJSON(ctx, "quote", url.Values{"symbol": {symbol}}, &raw); err != nil {
		return 0, err
	}
	if raw.Current <= 0 {
		return 0, fmt.Errorf("finnhub: no price for %s", symbol)
	}
	return raw.Current, nil
}
