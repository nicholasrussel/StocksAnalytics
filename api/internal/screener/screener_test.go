package screener

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tripleboys27/stock-dashboard/api/internal/edgar"
)

func TestPeriods(t *testing.T) {
	p := Period{2026, 1}
	if got := p.Prev(); got != (Period{2025, 4}) {
		t.Errorf("Prev of Q1 = %v", got)
	}
	if p.String() != "CY2026Q1" || p.Instant() != "CY2026Q1I" || p.Label() != "Q1 2026" {
		t.Errorf("bad formats: %s %s %s", p, p.Instant(), p.Label())
	}
	got := CandidatePeriods(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC), 3)
	want := []Period{{2026, 3}, {2026, 2}, {2026, 1}}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("CandidatePeriods = %v, want %v", got, want)
		}
	}
	// In January the finished quarter is last year's Q4.
	if got := CandidatePeriods(time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), 1); got[0] != (Period{2026, 4}) {
		t.Errorf("January candidate = %v", got[0])
	}
}

// strong returns a company that passes every stage-1 filter.
func strong(cik int64) *Fundamentals {
	return &Fundamentals{
		CIK: cik, Revenue: 160e6, RevenueYA: 100e6, // +60%
		RevenuePrev: 130e6, RevenuePrevYA: 100e6, HasPrev: true, // +30% last quarter
		OpInc: 16e6, OpIncYA: -5e6, HasOp: true, // margin -5% → +10%
		Shares: 101e6, SharesYA: 100e6, HasShares: true, // +1%
		Cash: 50e6, Debt: 10e6, HasBalance: true,
	}
}

func listing(cik int64, ticker, exch string) edgar.Listing {
	return edgar.Listing{CIK: cik, Ticker: ticker, Name: strings.ToUpper(ticker) + " CORP", Exchange: exch}
}

func TestStage1Filters(t *testing.T) {
	cfg := DefaultConfig()
	data := map[int64]*Fundamentals{1: strong(1)}
	listed := map[int64]edgar.Listing{1: listing(1, "GOOD", "Nasdaq")}

	mut := func(cik int64, ticker, exch string, f func(*Fundamentals)) {
		x := strong(cik)
		f(x)
		data[cik] = x
		listed[cik] = listing(cik, ticker, exch)
	}
	mut(2, "OTC", "OTC", func(*Fundamentals) {})
	mut(3, "TINY", "NYSE", func(f *Fundamentals) { f.Revenue, f.RevenueYA = 20e6, 12e6 })
	mut(4, "SLOW", "NYSE", func(f *Fundamentals) { f.Revenue = 110e6 }) // +10%, and below last quarter's +30%
	mut(5, "MARGINDOWN", "NYSE", func(f *Fundamentals) { f.OpInc = -10e6 })
	mut(6, "DEEPLOSS", "NYSE", func(f *Fundamentals) { f.OpInc, f.OpIncYA = -60e6, -90e6 })
	mut(7, "DILUTER", "NYSE", func(f *Fundamentals) { f.Shares = 120e6 })
	mut(8, "DECEL", "NYSE", func(f *Fundamentals) { f.RevenuePrev = 170e6 }) // last quarter +70% > now +60%
	mut(9, "NOPREV", "NYSE", func(f *Fundamentals) { f.HasPrev = false })    // acceleration unknown → allowed
	mut(10, "NOOP", "NYSE", func(f *Fundamentals) { f.HasOp = false })
	data[11] = strong(11) // not in SEC's ticker file

	cands, steps := Stage1(data, listed, cfg)
	got := map[string]bool{}
	for _, c := range cands {
		got[c.Ticker] = true
	}
	for _, want := range []string{"GOOD", "NOPREV"} {
		if !got[want] {
			t.Errorf("%s should pass; got %v", want, got)
		}
	}
	for _, bad := range []string{"OTC", "TINY", "SLOW", "MARGINDOWN", "DEEPLOSS", "DILUTER", "DECEL", "NOOP"} {
		if got[bad] {
			t.Errorf("%s should be filtered out", bad)
		}
	}
	if len(cands) != 2 {
		t.Errorf("want 2 candidates, got %d", len(cands))
	}
	if len(steps) != 7 || steps[0].Left < steps[len(steps)-1].Left {
		t.Errorf("funnel should shrink monotonically: %+v", steps)
	}
}

func TestScoreBounds(t *testing.T) {
	cfg := DefaultConfig()
	ps := 3.0
	best := &Candidate{
		Fundamentals: Fundamentals{
			Revenue: 200e6, RevenueYA: 100e6, // +100% → capped
			RevenuePrev: 130e6, RevenuePrevYA: 100e6, HasPrev: true,
			OpInc: 30e6, OpIncYA: -10e6, HasOp: true,
			Shares: 100e6, SharesYA: 100e6, HasShares: true,
			Cash: 80e6, Debt: 10e6, HasBalance: true,
		},
		PS: &ps, InsiderKnown: true, InsiderBuyers: 3,
	}
	Score(best, cfg)
	if best.Score != 100 {
		t.Errorf("a maxed candidate should score 100, got %d: %+v", best.Score, best.Parts)
	}
	if len(best.Missing) != 0 {
		t.Errorf("nothing should be missing: %v", best.Missing)
	}

	// Unknown data scores zero and is listed, never guessed.
	bare := &Candidate{Fundamentals: Fundamentals{Revenue: 120e6, RevenueYA: 100e6, OpInc: 1, OpIncYA: 1, HasOp: true}}
	Score(bare, cfg)
	if bare.Score > 10 {
		t.Errorf("bare candidate scored %d: %+v", bare.Score, bare.Parts)
	}
	for _, m := range []string{"percepatan", "dilusi", "neraca", "insider", "P/S"} {
		found := false
		for _, x := range bare.Missing {
			found = found || x == m
		}
		if !found {
			t.Errorf("Missing should include %q: %v", m, bare.Missing)
		}
	}
}

func TestRisks(t *testing.T) {
	cfg := DefaultConfig()
	hot := 150.0
	c := &Candidate{
		Fundamentals: Fundamentals{Revenue: 40e6, RevenueYA: 30e6, OpInc: -4e6, OpIncYA: -9e6, HasOp: true},
		Industry:     "Biotechnology", Return52W: &hot,
	}
	Score(c, cfg)
	joined := strings.Join(c.Risks, "|")
	for _, want := range []string{"rugi operasi", "Biotek", "Basis pendapatan kecil", "150%"} {
		if !strings.Contains(joined, want) {
			t.Errorf("risks missing %q: %v", want, c.Risks)
		}
	}
	energy := &Candidate{Fundamentals: *strong(1), Industry: "Oil & Gas"}
	Score(energy, cfg)
	if !strings.Contains(strings.Join(energy.Risks, "|"), "siklikal") {
		t.Errorf("energy should be flagged cyclical: %v", energy.Risks)
	}
}

func TestRankAndSelect(t *testing.T) {
	cfg := DefaultConfig()
	mk := func(ticker string, growth float64) *Candidate {
		f := strong(1)
		f.Revenue = f.RevenueYA * (1 + growth)
		f.RevenuePrev = f.RevenuePrevYA * 1.1
		return &Candidate{Fundamentals: *f, Ticker: ticker}
	}
	cands := []*Candidate{mk("LOW", 0.22), mk("HIGH", 0.9), mk("MID", 0.5)}
	Rank(cands, cfg)
	if cands[0].Ticker != "HIGH" || cands[2].Ticker != "LOW" {
		t.Fatalf("rank order wrong: %s %s %s", cands[0].Ticker, cands[1].Ticker, cands[2].Ticker)
	}

	cfg.MinScore = cands[1].Score // MID is the cut-off
	got := Select(cands, nil, cfg)
	if len(got) != 2 {
		t.Fatalf("want HIGH and MID above the cut-off, got %d", len(got))
	}

	// HIGH was announced recently at the same score → suppressed.
	got = Select(cands, map[string]int{"HIGH": cands[0].Score}, cfg)
	if len(got) != 1 || got[0].Ticker != "MID" {
		t.Errorf("recently sent ticker should be skipped: %v", got)
	}
	// ...unless the score has risen enough since.
	got = Select(cands, map[string]int{"HIGH": cands[0].Score - cfg.ResendAfterGain}, cfg)
	if len(got) != 2 {
		t.Errorf("a score gain of %d should allow a repeat", cfg.ResendAfterGain)
	}

	cfg.MaxPicks = 1
	if got := Select(cands, nil, cfg); len(got) != 1 {
		t.Errorf("MaxPicks not honoured: %d", len(got))
	}
}

func TestCountBuyers(t *testing.T) {
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	txns := []edgar.InsiderTransaction{
		{ReporterName: "A", TransactionCode: "P", TransactionDate: "2026-11-02"},
		{ReporterName: "A", TransactionCode: "P", TransactionDate: "2026-11-20"}, // same person
		{ReporterName: "B", TransactionCode: "P", TransactionDate: "2026-12-01"},
		{ReporterName: "C", TransactionCode: "S", TransactionDate: "2026-12-01"}, // sale
		{ReporterName: "D", TransactionCode: "P", TransactionDate: "2026-06-01"}, // too old
		{ReporterName: "E", TransactionCode: "A", TransactionDate: "2026-12-01"}, // award
	}
	if got := CountBuyers(txns, since); got != 2 {
		t.Errorf("want 2 distinct buyers, got %d", got)
	}
}

func TestBuildMessages(t *testing.T) {
	ps := 4.1
	c := &Candidate{
		Fundamentals: *strong(1234), Ticker: "ABCD", Name: "ACME <ROBOTS> & CO.",
		MarketCap: 1.2e9, PS: &ps, InsiderKnown: true, InsiderBuyers: 2, Industry: "Technology",
	}
	Score(c, DefaultConfig())

	msgs := BuildMessages(Period{2026, 3}, []*Candidate{c}, map[string]string{"ABCD": "Penjelasan 5 < 6"}, "https://app.test/")
	if len(msgs) != 1 {
		t.Fatalf("want one message, got %d", len(msgs))
	}
	m := msgs[0]
	for _, want := range []string{
		"data Q3 2026",
		"<b>1. ABCD</b>",
		"Acme &lt;robots&gt; &amp; Co.", // upper-case SEC name made readable, HTML escaped
		"Market cap $1,2 miliar · P/S 4,1",
		"Pendapatan +60% YoY (kuartal lalu +30%)",
		"Margin operasi -5% → +10%",
		"Insider: 2 orang membeli dalam 90 hari",
		"💡 Penjelasan 5 &lt; 6",
		`<a href="https://app.test/watchlist/ABCD">Detail di web</a>`,
		"CIK=1234&amp;type=10-Q",
		"bukan saran beli atau jual",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("message missing %q:\n%s", want, m)
		}
	}

	// Without a web URL the web link is simply left out.
	if m := BuildMessages(Period{2026, 3}, []*Candidate{c}, nil, "")[0]; strings.Contains(m, "Detail di web") {
		t.Errorf("web link should be omitted when WEB_BASE_URL is empty")
	}
}

func TestBuildMessagesSplitsWhenTooLong(t *testing.T) {
	long := strings.Repeat("kata ", 150)
	var picks []*Candidate
	expl := map[string]string{}
	for i := 0; i < 5; i++ {
		c := &Candidate{Fundamentals: *strong(int64(i + 1)), Ticker: string(rune('A' + i)), Name: "Co"}
		Score(c, DefaultConfig())
		picks = append(picks, c)
		expl[c.Ticker] = long
	}
	msgs := BuildMessages(Period{2026, 3}, picks, expl, "")
	if len(msgs) < 2 {
		t.Fatalf("expected a split, got %d message", len(msgs))
	}
	for _, m := range msgs {
		if len(m) > 4096 {
			t.Errorf("message is %d bytes, over Telegram's limit", len(m))
		}
	}
}

func TestSummarizeAndReport(t *testing.T) {
	outs := []Outcome{
		{"A", 1, 0.50, 0.05}, {"B", 2, 0.10, 0.05}, {"C", 3, -0.20, 0.05},
		{"D", 8, -0.40, 0.05}, {"E", 9, 0.02, 0.05}, {"F", 12, 0.04, 0.05},
	}
	s := Summarize(outs, 1)
	if s.N != 6 || s.Beat != 2 {
		t.Errorf("N/Beat = %d/%d", s.N, s.Beat)
	}
	if s.Best.Ticker != "A" || s.Worst.Ticker != "D" {
		t.Errorf("best/worst = %s/%s", s.Best.Ticker, s.Worst.Ticker)
	}
	if s.TopMedian == nil || *s.TopMedian != 0.10 || *s.RestMedian != 0.02 {
		t.Errorf("top/rest medians wrong: %v %v", s.TopMedian, s.RestMedian)
	}
	r := BuildReport(s)
	for _, want := range []string{"6 saham", "Mengalahkan IWM: 2 dari 6", "Terbaik: A +50%", "Terburuk: D -40%", "Tanpa harga terbaru (tidak dihitung): 1", "Sampel masih kecil"} {
		if !strings.Contains(r, want) {
			t.Errorf("report missing %q:\n%s", want, r)
		}
	}
	if Summarize(nil, 2).N != 0 {
		t.Errorf("empty summary should be zero")
	}
}

// fakeFrames serves canned frames and counts requests.
type fakeFrames struct {
	frames map[string]map[int64]float64 // "tag|period" → values
	calls  int
}

func (f *fakeFrames) Frame(_ context.Context, tag, period, _ string) (map[int64]float64, error) {
	f.calls++
	return f.frames[tag+"|"+period], nil
}

func (f *fakeFrames) FrameFirst(ctx context.Context, tags []string, period, unit string) (map[int64]float64, error) {
	out := map[int64]float64{}
	for _, tag := range tags {
		m, _ := f.Frame(ctx, tag, period, unit)
		for k, v := range m {
			if _, ok := out[k]; !ok {
				out[k] = v
			}
		}
	}
	return out, nil
}

func (f *fakeFrames) ListedCompanies(context.Context) (map[int64]edgar.Listing, error) {
	return nil, nil
}

func TestChoosePeriodSkipsIncompleteQuarter(t *testing.T) {
	many := map[int64]float64{}
	for i := int64(0); i < 10; i++ {
		many[i] = 1
	}
	fr := &fakeFrames{frames: map[string]map[int64]float64{
		"Revenues|CY2026Q4": {1: 1, 2: 1}, // only a few have reported
		"Revenues|CY2026Q3": many,
	}}
	cands := []Period{{2026, 4}, {2026, 3}, {2026, 2}}
	p, rev, err := ChoosePeriod(context.Background(), fr, cands, 5)
	if err != nil || p != (Period{2026, 3}) || len(rev) != 10 {
		t.Fatalf("got %v, %d reports, %v", p, len(rev), err)
	}
	if _, _, err := ChoosePeriod(context.Background(), fr, cands, 50); err == nil {
		t.Errorf("expected an error when no quarter is complete")
	}
}
