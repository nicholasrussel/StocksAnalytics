package screener

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/tripleboys27/stock-dashboard/api/internal/edgar"
)

// Config holds every threshold in one place. All values are starting guesses
// that have not been backtested; adjust them as the monthly report accumulates.
type Config struct {
	MinCompanies int // a calendar quarter needs this many revenue reports to be "complete"

	// Stage 1: fundamentals from SEC filings.
	Exchanges         []string
	MinQuarterRevenue float64
	MinGrowth         float64 // YoY revenue growth, 0.20 = 20%
	MaxGrowth         float64
	MinOpMargin       float64
	MaxDilution       float64

	// Stage 2: market data.
	MinMarketCap       float64
	MaxMarketCap       float64
	MinAvgDollarVolume float64
	MaxPS              float64
	MinPrice           float64
	ExcludedIndustries []string // lower-case substrings; financials use other XBRL tags

	// Stage 3 and output.
	InsiderCheckTop int
	MinScore        int
	MaxPicks        int
	KeepTop         int
	ResendAfterGain int // re-announce a recently sent ticker only if its score rose this much

	SmallRevenue    float64 // quarterly revenue below this is flagged as a small base
	CyclicalWords   []string
	BiotechWords    []string
	HotReturnFlagPc float64 // 52-week return above this percent is flagged
}

func DefaultConfig() Config {
	return Config{
		MinCompanies: 2500,

		Exchanges:         []string{"Nasdaq", "NYSE"},
		MinQuarterRevenue: 25e6,
		MinGrowth:         0.20,
		MaxGrowth:         3.0,
		MinOpMargin:       -0.20,
		MaxDilution:       0.05,

		MinMarketCap:       300e6,
		MaxMarketCap:       10e9,
		MinAvgDollarVolume: 2e6,
		MaxPS:              15,
		MinPrice:           5,
		ExcludedIndustries: []string{"bank", "financ", "insur"},

		InsiderCheckTop: 25,
		MinScore:        50,
		MaxPicks:        5,
		KeepTop:         20,
		ResendAfterGain: 10,

		SmallRevenue:    50e6,
		CyclicalWords:   []string{"oil", "gas", "energy", "marine", "shipping", "mining", "metals", "steel", "airline", "coal"},
		BiotechWords:    []string{"biotech", "pharma"},
		HotReturnFlagPc: 100,
	}
}

// Fundamentals are one company's figures for the screened quarter, the same
// quarter a year earlier, and the quarter before.
type Fundamentals struct {
	CIK int64

	Revenue, RevenueYA         float64
	RevenuePrev, RevenuePrevYA float64
	HasPrev                    bool

	OpInc, OpIncYA float64
	HasOp          bool

	Shares, SharesYA float64
	HasShares        bool

	Cash, Debt float64
	HasBalance bool
}

func (f *Fundamentals) Growth() float64 { return f.Revenue/f.RevenueYA - 1 }

// PrevGrowth is last quarter's YoY growth, when SEC has both figures. Calendar
// Q4 is usually reported only inside the annual report, so this is often absent
// for the first quarter of a year.
func (f *Fundamentals) PrevGrowth() (float64, bool) {
	if !f.HasPrev || f.RevenuePrevYA <= 0 {
		return 0, false
	}
	return f.RevenuePrev/f.RevenuePrevYA - 1, true
}

func (f *Fundamentals) Margin() float64   { return f.OpInc / f.Revenue }
func (f *Fundamentals) MarginYA() float64 { return f.OpIncYA / f.RevenueYA }

func (f *Fundamentals) Dilution() (float64, bool) {
	if !f.HasShares || f.SharesYA <= 0 {
		return 0, false
	}
	return f.Shares/f.SharesYA - 1, true
}

var revenueTags = []string{
	"RevenueFromContractWithCustomerExcludingAssessedTax",
	"Revenues",
	"RevenueFromContractWithCustomerIncludingAssessedTax",
}

// Frames is the part of the EDGAR client the screener uses.
type Frames interface {
	Frame(ctx context.Context, tag, period, unit string) (map[int64]float64, error)
	FrameFirst(ctx context.Context, tags []string, period, unit string) (map[int64]float64, error)
	ListedCompanies(ctx context.Context) (map[int64]edgar.Listing, error)
}

// ChoosePeriod returns the newest calendar quarter that enough companies have
// already reported, together with its revenue figures.
func ChoosePeriod(ctx context.Context, fr Frames, cands []Period, min int) (Period, map[int64]float64, error) {
	for _, p := range cands {
		rev, err := fr.FrameFirst(ctx, revenueTags, p.String(), "USD")
		if err != nil {
			return Period{}, nil, err
		}
		if len(rev) >= min {
			return p, rev, nil
		}
	}
	return Period{}, nil, fmt.Errorf("screener: no recent quarter has at least %d revenue reports", min)
}

// LoadFundamentals downloads the frames for period p. revNow is p's revenue,
// already fetched by ChoosePeriod.
func LoadFundamentals(ctx context.Context, fr Frames, p Period, revNow map[int64]float64) (map[int64]*Fundamentals, error) {
	ya, prev := p.YearAgo(), p.Prev()

	revYA, err := fr.FrameFirst(ctx, revenueTags, ya.String(), "USD")
	if err != nil {
		return nil, err
	}
	revPrev, err := fr.FrameFirst(ctx, revenueTags, prev.String(), "USD")
	if err != nil {
		return nil, err
	}
	revPrevYA, err := fr.FrameFirst(ctx, revenueTags, prev.YearAgo().String(), "USD")
	if err != nil {
		return nil, err
	}
	opNow, err := fr.Frame(ctx, "OperatingIncomeLoss", p.String(), "USD")
	if err != nil {
		return nil, err
	}
	opYA, err := fr.Frame(ctx, "OperatingIncomeLoss", ya.String(), "USD")
	if err != nil {
		return nil, err
	}
	const sharesTag = "WeightedAverageNumberOfDilutedSharesOutstanding"
	shNow, err := fr.Frame(ctx, sharesTag, p.String(), "shares")
	if err != nil {
		return nil, err
	}
	shYA, err := fr.Frame(ctx, sharesTag, ya.String(), "shares")
	if err != nil {
		return nil, err
	}
	cash, err := fr.Frame(ctx, "CashAndCashEquivalentsAtCarryingValue", p.Instant(), "USD")
	if err != nil {
		return nil, err
	}
	debt, err := fr.FrameFirst(ctx, []string{"LongTermDebt", "LongTermDebtNoncurrent"}, p.Instant(), "USD")
	if err != nil {
		return nil, err
	}

	out := make(map[int64]*Fundamentals, len(revNow))
	for cik, r := range revNow {
		f := &Fundamentals{CIK: cik, Revenue: r}
		f.RevenueYA = revYA[cik]
		if v, ok := revPrev[cik]; ok {
			if w, ok2 := revPrevYA[cik]; ok2 {
				f.RevenuePrev, f.RevenuePrevYA, f.HasPrev = v, w, true
			}
		}
		if a, ok := opNow[cik]; ok {
			if b, ok2 := opYA[cik]; ok2 {
				f.OpInc, f.OpIncYA, f.HasOp = a, b, true
			}
		}
		if a, ok := shNow[cik]; ok {
			if b, ok2 := shYA[cik]; ok2 {
				f.Shares, f.SharesYA, f.HasShares = a, b, true
			}
		}
		if c, ok := cash[cik]; ok {
			if d, ok2 := debt[cik]; ok2 {
				f.Cash, f.Debt, f.HasBalance = c, d, true
			}
		}
		out[cik] = f
	}
	return out, nil
}

// FunnelStep records how many companies survived one filter.
type FunnelStep struct {
	Label string `json:"label"`
	Left  int    `json:"left"`
}

// Candidate is a company moving through the funnel.
type Candidate struct {
	Fundamentals
	Ticker, Name, Exchange string

	Industry        string
	MarketCap       float64
	Price           float64
	AvgDollarVolume float64
	PS              *float64
	Return52W       *float64 // percent

	InsiderKnown  bool
	InsiderBuyers int

	Score   int
	Parts   []ScorePart
	Missing []string
	Risks   []string
}

// Stage1 applies the fundamentals filters to every company SEC lists on the
// configured exchanges. The result is sorted by revenue growth, highest first.
func Stage1(data map[int64]*Fundamentals, listed map[int64]edgar.Listing, cfg Config) ([]*Candidate, []FunnelStep) {
	var steps []FunnelStep
	step := func(label string, n int) { steps = append(steps, FunnelStep{label, n}) }

	onExchange := func(l edgar.Listing) bool {
		for _, e := range cfg.Exchanges {
			if strings.EqualFold(l.Exchange, e) {
				return true
			}
		}
		return false
	}

	var cur []*Candidate
	for cik, f := range data {
		l, ok := listed[cik]
		if !ok || !onExchange(l) || f.RevenueYA <= 0 {
			continue
		}
		cur = append(cur, &Candidate{Fundamentals: *f, Ticker: l.Ticker, Name: l.Name, Exchange: l.Exchange})
	}
	step("Lapor pendapatan kuartal ini & tahun lalu, tercatat di bursa", len(cur))

	keep := func(label string, pred func(*Candidate) bool) {
		next := cur[:0:0]
		for _, c := range cur {
			if pred(c) {
				next = append(next, c)
			}
		}
		cur = next
		step(label, len(cur))
	}

	keep(fmt.Sprintf("Pendapatan kuartal >= $%.0f juta", cfg.MinQuarterRevenue/1e6), func(c *Candidate) bool {
		return c.Revenue >= cfg.MinQuarterRevenue && c.RevenueYA >= cfg.MinQuarterRevenue
	})
	keep(fmt.Sprintf("Pertumbuhan YoY %.0f%%–%.0f%%", cfg.MinGrowth*100, cfg.MaxGrowth*100), func(c *Candidate) bool {
		g := c.Growth()
		return g >= cfg.MinGrowth && g <= cfg.MaxGrowth
	})
	keep("Margin operasi tersedia dan membaik", func(c *Candidate) bool {
		return c.HasOp && c.Margin() > c.MarginYA()
	})
	keep(fmt.Sprintf("Margin operasi > %.0f%%", cfg.MinOpMargin*100), func(c *Candidate) bool {
		return c.Margin() > cfg.MinOpMargin
	})
	keep(fmt.Sprintf("Dilusi <= %.0f%% (atau tidak ada data)", cfg.MaxDilution*100), func(c *Candidate) bool {
		d, ok := c.Dilution()
		return !ok || d <= cfg.MaxDilution
	})
	keep("Pertumbuhan makin cepat (jika data kuartal lalu ada)", func(c *Candidate) bool {
		pg, ok := c.PrevGrowth()
		return !ok || c.Growth() > pg
	})

	sort.Slice(cur, func(i, j int) bool {
		gi, gj := cur[i].Growth(), cur[j].Growth()
		if gi != gj {
			return gi > gj
		}
		return cur[i].Ticker < cur[j].Ticker
	})
	return cur, steps
}

func containsAny(s string, words []string) bool {
	s = strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// MarketData is what stage 2 needs from a price/profile source.
type MarketData interface {
	Profile(ctx context.Context, ticker string) (Profile, error)
	Detail(ctx context.Context, ticker string) (Detail, error)
}

type Profile struct {
	Name      string
	Industry  string
	MarketCap float64
}

type Detail struct {
	Price           float64
	AvgDollarVolume float64 // 0 when unknown
	PS              *float64
	Return52W       *float64
}

// Stage2 filters by market data. It asks for the profile first (one call) and
// requests the remaining figures only for companies that pass, which saves
// most of the free-tier quota. Companies that cannot be looked up are dropped
// and counted in the funnel.
func Stage2(ctx context.Context, cands []*Candidate, md MarketData, cfg Config, logf func(string, ...any)) ([]*Candidate, []FunnelStep) {
	var steps []FunnelStep
	step := func(label string, n int) { steps = append(steps, FunnelStep{label, n}) }

	var sized []*Candidate
	var failed int
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		p, err := md.Profile(ctx, c.Ticker)
		if err != nil {
			failed++
			logf("stage2: profile %s: %v", c.Ticker, err)
			continue
		}
		c.MarketCap, c.Industry = p.MarketCap, p.Industry
		if p.Name != "" {
			c.Name = p.Name
		}
		if containsAny(c.Industry, cfg.ExcludedIndustries) {
			continue
		}
		if c.MarketCap < cfg.MinMarketCap || c.MarketCap > cfg.MaxMarketCap {
			continue
		}
		sized = append(sized, c)
	}
	step(fmt.Sprintf("Market cap $%.0f juta–$%.0f miliar, bukan sektor keuangan (profil gagal: %d)",
		cfg.MinMarketCap/1e6, cfg.MaxMarketCap/1e9, failed), len(sized))

	var out []*Candidate
	for _, c := range sized {
		if ctx.Err() != nil {
			break
		}
		d, err := md.Detail(ctx, c.Ticker)
		if err != nil {
			logf("stage2: detail %s: %v", c.Ticker, err)
			continue
		}
		c.Price, c.AvgDollarVolume, c.PS, c.Return52W = d.Price, d.AvgDollarVolume, d.PS, d.Return52W
		if c.Price < cfg.MinPrice {
			continue
		}
		if c.AvgDollarVolume > 0 && c.AvgDollarVolume < cfg.MinAvgDollarVolume {
			continue
		}
		if c.PS != nil && *c.PS > cfg.MaxPS {
			continue
		}
		out = append(out, c)
	}
	step(fmt.Sprintf("Harga >= $%.0f, transaksi >= $%.0f juta/hari, P/S <= %.0f",
		cfg.MinPrice, cfg.MinAvgDollarVolume/1e6, cfg.MaxPS), len(out))
	return out, steps
}
