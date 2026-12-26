package screener

import (
	"context"
	"fmt"
	"time"

	"github.com/tripleboys27/stock-dashboard/api/internal/edgar"
	"github.com/tripleboys27/stock-dashboard/api/internal/news"
)

// Insiders reports how many different insiders bought on the open market.
type Insiders interface {
	Buyers(ctx context.Context, ticker string, since time.Time) (int, error)
}

// Result is the outcome of one screening run.
type Result struct {
	Period Period
	Funnel []FunnelStep
	Ranked []*Candidate // best first, at most Config.KeepTop
}

// Screen runs all three stages. exclude holds tickers to skip, normally the
// ones already on someone's watchlist.
func Screen(ctx context.Context, cfg Config, fr Frames, md MarketData, ins Insiders,
	now time.Time, exclude map[string]bool, logf func(string, ...any)) (*Result, error) {

	period, revNow, err := ChoosePeriod(ctx, fr, CandidatePeriods(now, 4), cfg.MinCompanies)
	if err != nil {
		return nil, err
	}
	logf("data period %s (%d revenue reports)", period, len(revNow))

	data, err := LoadFundamentals(ctx, fr, period, revNow)
	if err != nil {
		return nil, err
	}
	listed, err := fr.ListedCompanies(ctx)
	if err != nil {
		return nil, err
	}

	cands, funnel := Stage1(data, listed, cfg)
	if len(exclude) > 0 {
		kept := cands[:0:0]
		for _, c := range cands {
			if !exclude[c.Ticker] {
				kept = append(kept, c)
			}
		}
		cands = kept
		funnel = append(funnel, FunnelStep{"Belum ada di watchlist siapa pun", len(cands)})
	}
	logf("stage 1: %d candidates", len(cands))

	cands, s2 := Stage2(ctx, cands, md, cfg, logf)
	funnel = append(funnel, s2...)
	logf("stage 2: %d candidates", len(cands))

	// Insider purchases cost several SEC requests per company, so only the
	// strongest candidates on the other criteria are checked.
	Rank(cands, cfg)
	since := now.AddDate(0, 0, -90)
	for i, c := range cands {
		if i >= cfg.InsiderCheckTop || ctx.Err() != nil {
			break
		}
		n, err := ins.Buyers(ctx, c.Ticker, since)
		if err != nil {
			logf("insider %s: %v", c.Ticker, err)
			continue
		}
		c.InsiderKnown, c.InsiderBuyers = true, n
	}
	Rank(cands, cfg)
	funnel = append(funnel, FunnelStep{fmt.Sprintf("Skor dihitung, %d teratas disimpan", cfg.KeepTop), min(len(cands), cfg.KeepTop)})

	if len(cands) > cfg.KeepTop {
		cands = cands[:cfg.KeepTop]
	}
	return &Result{Period: period, Funnel: funnel, Ranked: cands}, ctx.Err()
}

// Snapshot is the candidate's figures as stored with a pick.
func (c *Candidate) Snapshot() map[string]any {
	m := map[string]any{
		"industry":         c.Industry,
		"market_cap":       c.MarketCap,
		"revenue":          c.Revenue,
		"revenue_growth":   c.Growth(),
		"op_margin":        c.Margin(),
		"op_margin_yoy":    c.MarginYA(),
		"score_parts":      c.Parts,
		"missing":          c.Missing,
		"avg_dollar_vol":   c.AvgDollarVolume,
		"insider_buyers":   nil,
		"price_sales":      c.PS,
		"return_52w_pct":   c.Return52W,
		"cik":              c.CIK,
		"dilution_yoy":     nil,
		"revenue_growth_p": nil,
	}
	if c.InsiderKnown {
		m["insider_buyers"] = c.InsiderBuyers
	}
	if d, ok := c.Dilution(); ok {
		m["dilution_yoy"] = d
	}
	if pg, ok := c.PrevGrowth(); ok {
		m["revenue_growth_p"] = pg
	}
	return m
}

// Select picks what to announce: the best candidates at or above the minimum
// score, skipping tickers announced recently unless their score rose enough.
// sent maps ticker → the score it had when last announced.
func Select(ranked []*Candidate, sent map[string]int, cfg Config) []*Candidate {
	var out []*Candidate
	for _, c := range ranked {
		if len(out) >= cfg.MaxPicks {
			break
		}
		if c.Score < cfg.MinScore {
			continue
		}
		if prev, ok := sent[c.Ticker]; ok && c.Score < prev+cfg.ResendAfterGain {
			continue
		}
		out = append(out, c)
	}
	return out
}

// ── adapters ──────────────────────────────────────────────────────────────────

// NewMarketData adapts Finnhub to MarketData.
func NewMarketData(fh *news.FinnhubClient) MarketData { return finnhubMarket{fh} }

type finnhubMarket struct{ fh *news.FinnhubClient }

func (m finnhubMarket) Profile(ctx context.Context, ticker string) (Profile, error) {
	p, err := m.fh.CompanyProfile(ctx, ticker)
	if err != nil {
		return Profile{}, err
	}
	return Profile{Name: p.Name, Industry: p.Industry, MarketCap: p.MarketCap}, nil
}

func (m finnhubMarket) Detail(ctx context.Context, ticker string) (Detail, error) {
	price, err := m.fh.Price(ctx, ticker)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Price: price}
	met, err := m.fh.BasicMetrics(ctx, ticker)
	if err != nil {
		// The price is enough to keep going; ratios are scored as unknown.
		return d, nil
	}
	d.PS, d.Return52W = met.PSTTM, met.Return52W
	if met.AvgVolume3M != nil {
		d.AvgDollarVolume = *met.AvgVolume3M * price
	}
	return d, nil
}

// NewInsiders adapts the EDGAR client to Insiders.
func NewInsiders(ed *edgar.Client) Insiders { return edgarInsiders{ed} }

type edgarInsiders struct{ ed *edgar.Client }

// Buyers counts distinct reporting persons with an open-market purchase
// (Form 4 code "P") since the given date.
func (e edgarInsiders) Buyers(ctx context.Context, ticker string, since time.Time) (int, error) {
	txns, err := e.ed.GetInsiderTransactions(ctx, ticker, 15)
	if err != nil {
		return 0, err
	}
	return CountBuyers(txns, since), nil
}

// CountBuyers is split out so it can be tested without network access.
func CountBuyers(txns []edgar.InsiderTransaction, since time.Time) int {
	seen := map[string]bool{}
	for _, t := range txns {
		if t.TransactionCode != "P" || t.ReporterName == "" {
			continue
		}
		d, err := time.Parse("2006-01-02", t.TransactionDate)
		if err != nil || d.Before(since) {
			continue
		}
		seen[t.ReporterName] = true
	}
	return len(seen)
}
