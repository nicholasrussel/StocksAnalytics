package screener

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// telegramLimit stays below Telegram's 4096-character cap.
const telegramLimit = 3900

const disclaimer = "<i>Kandidat riset dari data laporan keuangan, bukan saran beli atau jual. Cek laporan 10-Q/10-K sebelum memutuskan.</i>"

func esc(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// prettyName turns SEC's upper-case names ("STERLING INFRASTRUCTURE, INC.")
// into readable ones; names that already have lower-case letters are kept.
func prettyName(s string) string {
	if s != strings.ToUpper(s) {
		return s
	}
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

func secFilingsURL(cik int64) string {
	return fmt.Sprintf("https://www.sec.gov/cgi-bin/browse-edgar?action=getcompany&CIK=%d&type=10-Q", cik)
}

func formatPick(rank int, c *Candidate, explanation, webBase string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<b>%d. %s</b> — %s · Skor %d/100\n", rank, esc(c.Ticker), esc(prettyName(c.Name)), c.Score)
	for _, l := range c.FactLines() {
		sb.WriteString(esc(l) + "\n")
	}
	if explanation != "" {
		sb.WriteString("💡 " + esc(explanation) + "\n")
	}
	if len(c.Risks) > 0 {
		sb.WriteString("⚠️ " + esc(strings.Join(c.Risks, "; ")) + "\n")
	}
	if len(c.Missing) > 0 {
		sb.WriteString("<i>Data tidak tersedia: " + esc(strings.Join(c.Missing, ", ")) + "</i>\n")
	}
	links := []string{fmt.Sprintf(`<a href="%s">Filing SEC</a>`, esc(secFilingsURL(c.CIK)))}
	if webBase != "" {
		links = append([]string{fmt.Sprintf(`<a href="%s/watchlist/%s">Detail di web</a>`,
			esc(strings.TrimRight(webBase, "/")), esc(c.Ticker))}, links...)
	}
	sb.WriteString("🔗 " + strings.Join(links, " · ") + "\n\n")
	return sb.String()
}

// BuildMessages formats the weekly announcement. It normally returns one
// message; more only if the text would not fit in one Telegram message.
func BuildMessages(period Period, picks []*Candidate, explain map[string]string, webBase string) []string {
	header := fmt.Sprintf("🚀 <b>Radar Kandidat</b> — data %s\n\n", period.Label())

	var msgs []string
	var sb strings.Builder
	sb.WriteString(header)
	for i, c := range picks {
		block := formatPick(i+1, c, explain[c.Ticker], webBase)
		if sb.Len() > len(header) && sb.Len()+len(block)+len(disclaimer) > telegramLimit {
			msgs = append(msgs, strings.TrimRight(sb.String(), "\n"))
			sb.Reset()
		}
		sb.WriteString(block)
	}
	sb.WriteString(disclaimer)
	return append(msgs, sb.String())
}

// BuildEmptyMessage is sent when nothing reaches the minimum score, so a quiet
// week can be told apart from a broken job.
func BuildEmptyMessage(period Period, minScore int) string {
	return fmt.Sprintf("🚀 <b>Radar Kandidat</b> — data %s\n\nMinggu ini tidak ada kandidat baru dengan skor ≥ %d.\n\n%s",
		period.Label(), minScore, disclaimer)
}

// ── monthly report ────────────────────────────────────────────────────────────

// Outcome is how one earlier candidate has done since it was first announced,
// next to the small-cap ETF over the same days.
type Outcome struct {
	Ticker    string
	Rank      int
	Return    float64 // 0.25 = +25%
	IWMReturn float64
}

type Summary struct {
	N            int
	Beat         int
	MedianReturn float64
	MedianIWM    float64
	Best, Worst  Outcome
	TopMedian    *float64 // ranks 1..5
	RestMedian   *float64 // ranks 6 and below
	NoPrice      int      // candidates with no current price (e.g. delisted)
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// Summarize condenses outcomes. noPrice counts candidates that could not be
// priced; they are reported separately instead of being silently dropped.
func Summarize(outs []Outcome, noPrice int) Summary {
	s := Summary{N: len(outs), NoPrice: noPrice}
	if len(outs) == 0 {
		return s
	}
	var rets, iwm, top, rest []float64
	s.Best, s.Worst = outs[0], outs[0]
	for _, o := range outs {
		rets = append(rets, o.Return)
		iwm = append(iwm, o.IWMReturn)
		if o.Return > o.IWMReturn {
			s.Beat++
		}
		if o.Return > s.Best.Return {
			s.Best = o
		}
		if o.Return < s.Worst.Return {
			s.Worst = o
		}
		if o.Rank <= 5 {
			top = append(top, o.Return)
		} else {
			rest = append(rest, o.Return)
		}
	}
	s.MedianReturn, s.MedianIWM = median(rets), median(iwm)
	if len(top) >= 3 && len(rest) >= 3 {
		t, r := median(top), median(rest)
		s.TopMedian, s.RestMedian = &t, &r
	}
	return s
}

func BuildReport(s Summary) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "📒 <b>Rapor Radar Kandidat</b> (umur ≥ 3 bulan, %d saham)\n\n", s.N)
	fmt.Fprintf(&sb, "Median imbal hasil: <b>%s</b> · IWM (small-cap): %s\n", pct(s.MedianReturn), pct(s.MedianIWM))
	fmt.Fprintf(&sb, "Mengalahkan IWM: %d dari %d\n", s.Beat, s.N)
	fmt.Fprintf(&sb, "Terbaik: %s %s · Terburuk: %s %s\n",
		esc(s.Best.Ticker), pct(s.Best.Return), esc(s.Worst.Ticker), pct(s.Worst.Return))
	if s.TopMedian != nil {
		fmt.Fprintf(&sb, "Peringkat 1–5: median %s · peringkat 6–20: median %s\n", pct(*s.TopMedian), pct(*s.RestMedian))
	}
	if s.NoPrice > 0 {
		fmt.Fprintf(&sb, "Tanpa harga terbaru (tidak dihitung): %d\n", s.NoPrice)
	}
	if s.N < 20 {
		sb.WriteString("\n<i>Sampel masih kecil, jangan disimpulkan dulu.</i>")
	}
	return strings.TrimRight(sb.String(), "\n")
}
