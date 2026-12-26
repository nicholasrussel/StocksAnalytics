// Package screener finds US-listed companies whose reported growth looks worth
// researching. It scores candidates from public filings; it does not predict
// prices and never produces buy/sell signals.
package screener

import (
	"fmt"
	"time"
)

// Period is a calendar quarter, the unit SEC's XBRL "frames" API uses.
type Period struct {
	Year int
	Q    int // 1..4
}

// String is the frame identifier for flow values, e.g. "CY2026Q3".
func (p Period) String() string { return fmt.Sprintf("CY%dQ%d", p.Year, p.Q) }

// Instant is the frame identifier for balance-sheet values, e.g. "CY2026Q3I".
func (p Period) Instant() string { return p.String() + "I" }

// Label is the human-readable form, e.g. "Q3 2026".
func (p Period) Label() string { return fmt.Sprintf("Q%d %d", p.Q, p.Year) }

func (p Period) Prev() Period {
	if p.Q == 1 {
		return Period{p.Year - 1, 4}
	}
	return Period{p.Year, p.Q - 1}
}

func (p Period) YearAgo() Period { return Period{p.Year - 1, p.Q} }

// CandidatePeriods lists the most recent completed calendar quarters, newest
// first. The quarter containing now is skipped because nobody has reported it.
func CandidatePeriods(now time.Time, n int) []Period {
	cur := Period{now.Year(), (int(now.Month())-1)/3 + 1}
	out := make([]Period, 0, n)
	for p := cur.Prev(); len(out) < n; p = p.Prev() {
		out = append(out, p)
	}
	return out
}
