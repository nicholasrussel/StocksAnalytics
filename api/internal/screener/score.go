package screener

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// ScorePart is one component of the 0–100 score.
type ScorePart struct {
	Name   string `json:"name"`
	Points int    `json:"points"`
	Max    int    `json:"max"`
}

func clamp01(x float64) float64 {
	return math.Max(0, math.Min(1, x))
}

// Score fills Score, Parts, Missing and Risks. Components whose data is not
// available score 0 and are listed in Missing, so a gap never inflates a score.
func Score(c *Candidate, cfg Config) {
	c.Parts = c.Parts[:0]
	c.Missing = c.Missing[:0]
	add := func(name string, max int, points float64) {
		c.Parts = append(c.Parts, ScorePart{name, int(math.Round(points)), max})
	}

	g := c.Growth()
	add("pertumbuhan", 30, 10+20*clamp01((g-cfg.MinGrowth)/(0.60-cfg.MinGrowth)))

	if pg, ok := c.PrevGrowth(); ok {
		add("percepatan", 10, 10*clamp01((g-pg)/0.10))
	} else {
		add("percepatan", 10, 0)
		c.Missing = append(c.Missing, "percepatan")
	}

	add("margin", 20, 20*clamp01((c.Margin()-c.MarginYA())/0.10))

	if d, ok := c.Dilution(); ok {
		add("dilusi", 10, 10*clamp01((0.05-d)/0.04))
	} else {
		add("dilusi", 10, 0)
		c.Missing = append(c.Missing, "dilusi")
	}

	switch {
	case !c.HasBalance:
		add("neraca", 10, 0)
		c.Missing = append(c.Missing, "neraca")
	case c.Cash > c.Debt:
		add("neraca", 10, 10)
	case c.Cash >= 0.5*c.Debt:
		add("neraca", 10, 5)
	default:
		add("neraca", 10, 0)
	}

	switch {
	case !c.InsiderKnown:
		add("insider", 10, 0)
		c.Missing = append(c.Missing, "insider")
	case c.InsiderBuyers >= 2:
		add("insider", 10, 10)
	case c.InsiderBuyers == 1:
		add("insider", 10, 5)
	default:
		add("insider", 10, 0)
	}

	if c.PS != nil && *c.PS > 0 && g > 0 {
		psg := *c.PS / (g * 100) // price/sales per point of growth
		add("valuasi", 10, 10*clamp01((0.5-psg)/0.4))
	} else {
		add("valuasi", 10, 0)
		c.Missing = append(c.Missing, "P/S")
	}

	total := 0
	for _, p := range c.Parts {
		total += p.Points
	}
	c.Score = total
	c.Risks = risksFor(c, cfg)
}

func risksFor(c *Candidate, cfg Config) []string {
	var r []string
	if c.Margin() < 0 {
		r = append(r, fmt.Sprintf("Masih rugi operasi (margin %s)", pct(c.Margin())))
	}
	switch {
	case containsAny(c.Industry, cfg.BiotechWords):
		r = append(r, "Biotek/farmasi: lonjakan bisa berasal dari satu produk atau milestone")
	case containsAny(c.Industry, cfg.CyclicalWords):
		r = append(r, fmt.Sprintf("Sektor siklikal (%s): pertumbuhan bisa berbalik bersama harga komoditas", c.Industry))
	}
	if c.Revenue < cfg.SmallRevenue {
		r = append(r, fmt.Sprintf("Basis pendapatan kecil (%s per kuartal)", usd(c.Revenue)))
	}
	if c.Return52W != nil && *c.Return52W > cfg.HotReturnFlagPc {
		r = append(r, fmt.Sprintf("Harga sudah naik %.0f%% dalam 52 minggu", *c.Return52W))
	}
	return r
}

// Rank scores every candidate and sorts them best first.
func Rank(cands []*Candidate, cfg Config) {
	for _, c := range cands {
		Score(c, cfg)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Score != cands[j].Score {
			return cands[i].Score > cands[j].Score
		}
		return cands[i].Growth() > cands[j].Growth()
	})
}

// ── number formatting (Indonesian decimal comma) ──────────────────────────────

func dec1(v float64) string { return strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1) }

// pct formats a ratio as a signed whole percent: 0.64 → "+64%".
func pct(ratio float64) string {
	v := math.Round(ratio * 100)
	if v == 0 { // avoid "-0%"
		return "0%"
	}
	return fmt.Sprintf("%+.0f%%", v)
}

func usd(v float64) string {
	switch {
	case v >= 1e9:
		return "$" + dec1(v/1e9) + " miliar"
	case v >= 1e6:
		return fmt.Sprintf("$%.0f juta", v/1e6)
	default:
		return fmt.Sprintf("$%.0f", v)
	}
}

// FactLines are the figures shown in the Telegram message and given to the
// language model, in the same wording, so the model's numbers can be checked
// against exactly this text.
func (c *Candidate) FactLines() []string {
	var lines []string

	size := "Market cap " + usd(c.MarketCap)
	if c.PS != nil {
		size += " · P/S " + dec1(*c.PS)
	}
	lines = append(lines, size)

	rev := "Pendapatan " + pct(c.Growth()) + " YoY"
	if pg, ok := c.PrevGrowth(); ok {
		rev += " (kuartal lalu " + pct(pg) + ")"
	}
	lines = append(lines, rev)

	lines = append(lines, fmt.Sprintf("Margin operasi %s → %s", pct(c.MarginYA()), pct(c.Margin())))

	switch {
	case !c.InsiderKnown:
	case c.InsiderBuyers == 0:
		lines = append(lines, "Insider: tidak ada pembelian di Form 4 terbaru")
	default:
		lines = append(lines, fmt.Sprintf("Insider: %d orang membeli dalam 90 hari", c.InsiderBuyers))
	}
	return lines
}
