package edgar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Listing is one row of SEC's ticker file.
type Listing struct {
	CIK      int64
	Ticker   string
	Name     string
	Exchange string
}

// frameDelay keeps the screener far below SEC's 10 requests/second limit.
const frameDelay = 250 * time.Millisecond

// getWithRetry performs a throttled GET and retries on 429/5xx, honouring
// Retry-After as SEC requires. The caller owns the response body.
func (c *Client) getWithRetry(ctx context.Context, url string) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		wait := frameDelay
		if attempt > 0 {
			wait = time.Duration(attempt) * 3 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}

		resp, err := c.get(ctx, url)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			if secs, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && secs > 0 && secs <= 30 {
				select {
				case <-ctx.Done():
					resp.Body.Close()
					return nil, ctx.Err()
				case <-time.After(time.Duration(secs) * time.Second):
				}
			}
			lastErr = fmt.Errorf("edgar: status %d", resp.StatusCode)
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	return nil, lastErr
}

// Frame returns one XBRL concept for every company that reported it in the
// given calendar period (e.g. "CY2026Q3" for durations, "CY2026Q3I" for
// balance-sheet instants). A concept SEC has no frame for yields an empty map.
func (c *Client) Frame(ctx context.Context, tag, period, unit string) (map[int64]float64, error) {
	url := fmt.Sprintf("%s/api/xbrl/frames/us-gaap/%s/%s/%s.json", c.dataURL, tag, unit, period)
	resp, err := c.getWithRetry(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("edgar: frame %s %s: %w", tag, period, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return map[int64]float64{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("edgar: frame %s %s: status %d", tag, period, resp.StatusCode)
	}

	var body struct {
		Data []struct {
			CIK int64   `json:"cik"`
			Val float64 `json:"val"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("edgar: frame %s %s decode: %w", tag, period, err)
	}
	out := make(map[int64]float64, len(body.Data))
	for _, d := range body.Data {
		out[d.CIK] = d.Val
	}
	return out, nil
}

// FrameFirst merges several concepts that mean the same thing. Companies tag
// revenue differently, so the first tag that has a value for a company wins.
func (c *Client) FrameFirst(ctx context.Context, tags []string, period, unit string) (map[int64]float64, error) {
	out := map[int64]float64{}
	for _, tag := range tags {
		m, err := c.Frame(ctx, tag, period, unit)
		if err != nil {
			return nil, err
		}
		for cik, v := range m {
			if _, ok := out[cik]; !ok {
				out[cik] = v
			}
		}
	}
	return out, nil
}

// ListedCompanies returns SEC's ticker file keyed by CIK, keeping the first
// ticker listed for each company. It also fills the ticker→CIK cache so later
// insider lookups don't download the file again.
func (c *Client) ListedCompanies(ctx context.Context) (map[int64]Listing, error) {
	resp, err := c.getWithRetry(ctx, tickersURL)
	if err != nil {
		return nil, fmt.Errorf("edgar: tickers: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("edgar: tickers: status %d", resp.StatusCode)
	}

	var data tickersExchange
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("edgar: decode tickers: %w", err)
	}
	idx := map[string]int{}
	for i, f := range data.Fields {
		idx[f] = i
	}
	for _, f := range []string{"cik", "name", "ticker", "exchange"} {
		if _, ok := idx[f]; !ok {
			return nil, fmt.Errorf("edgar: unexpected tickers schema, missing %q", f)
		}
	}

	out := make(map[int64]Listing, len(data.Data))
	for _, row := range data.Data {
		if len(row) < len(data.Fields) {
			continue
		}
		cikF, ok := row[idx["cik"]].(float64)
		if !ok {
			continue
		}
		cik := int64(cikF)
		ticker, _ := row[idx["ticker"]].(string)
		name, _ := row[idx["name"]].(string)
		exch, _ := row[idx["exchange"]].(string)
		if ticker == "" {
			continue
		}
		c.cikCache[strings.ToUpper(ticker)] = cikEntry{
			padded:  fmt.Sprintf("%010d", cik),
			numeric: fmt.Sprintf("%d", cik),
		}
		if _, seen := out[cik]; !seen {
			out[cik] = Listing{CIK: cik, Ticker: ticker, Name: name, Exchange: exch}
		}
	}
	return out, nil
}
