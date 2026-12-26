package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/tripleboys27/stock-dashboard/api/internal/edgar"
	"github.com/tripleboys27/stock-dashboard/api/internal/llm"
	"github.com/tripleboys27/stock-dashboard/api/internal/news"
	"github.com/tripleboys27/stock-dashboard/api/internal/screener"
	"github.com/tripleboys27/stock-dashboard/api/internal/store"
	"github.com/tripleboys27/stock-dashboard/api/internal/telegram"
)

const resendWindow = 8 * 7 * 24 * time.Hour // a ticker is not repeated within 8 weeks

// ── screener ──────────────────────────────────────────────────────────────────

// runScreener finds growth candidates and announces the best ones on Telegram.
// With dry set it only prints what it would do: nothing is written or sent.
func runScreener(ctx context.Context, db *store.DB, bot *telegram.Bot, finnhub *news.FinnhubClient, gemini *llm.GeminiClient, dry bool) {
	agent := os.Getenv("SEC_USER_AGENT")
	if agent == "" {
		slog.Error("screener: SEC_USER_AGENT is required (app name and contact email, e.g. \"StockDash you@example.com\")")
		return
	}
	ed := edgar.NewClient(agent)
	cfg := screener.DefaultConfig()
	logf := func(format string, args ...any) { slog.Info("screener: " + fmt.Sprintf(format, args...)) }

	watched, err := db.GetAllWatchlistTickers(ctx)
	if err != nil {
		slog.Error("screener: get watchlist", "err", err)
		return
	}
	exclude := make(map[string]bool, len(watched))
	for _, t := range watched {
		exclude[t] = true
	}

	res, err := screener.Screen(ctx, cfg, ed, screener.NewMarketData(finnhub), screener.NewInsiders(ed), time.Now(), exclude, logf)
	if err != nil {
		slog.Error("screener: run failed", "err", err)
		return
	}

	sent, err := db.RecentlySentScreenerScores(ctx, resendWindow)
	if err != nil {
		if !dry {
			slog.Error("screener: get recently sent (has migration 0003 been applied?)", "err", err)
			return
		}
		slog.Warn("screener: dry run continues without the sent history", "err", err)
		sent = map[string]int{}
	}
	picks := screener.Select(res.Ranked, sent, cfg)

	explain := map[string]string{}
	if len(picks) > 0 {
		in := make([]llm.CandidateInput, 0, len(picks))
		for _, c := range picks {
			in = append(in, llm.CandidateInput{Ticker: c.Ticker, Name: c.Name, Industry: c.Industry, Facts: c.FactLines(), Risks: c.Risks})
		}
		if explain, err = gemini.ExplainCandidates(ctx, in); err != nil {
			slog.Warn("screener: explanations unavailable, sending figures only", "err", err)
			explain = map[string]string{}
		}
	}

	var msgs []string
	if len(picks) == 0 {
		msgs = []string{screener.BuildEmptyMessage(res.Period, cfg.MinScore)}
	} else {
		msgs = screener.BuildMessages(res.Period, picks, explain, os.Getenv("WEB_BASE_URL"))
	}

	if dry {
		printScreenerDryRun(res, picks, msgs)
		return
	}

	iwm, err := finnhub.Price(ctx, "IWM")
	if err != nil {
		// Without the ETF price the report card cannot compare; stop before announcing.
		slog.Error("screener: IWM price unavailable, nothing saved or sent", "err", err)
		return
	}
	funnel, _ := json.Marshal(res.Funnel)
	runID, err := db.CreateScreenerRun(ctx, res.Period.String(), funnel)
	if err != nil {
		slog.Error("screener: save run", "err", err)
		return
	}
	stored := make([]store.ScreenerPick, 0, len(res.Ranked))
	for i, c := range res.Ranked {
		metrics, _ := json.Marshal(c.Snapshot())
		risks, _ := json.Marshal(c.Risks)
		stored = append(stored, store.ScreenerPick{
			Ticker: c.Ticker, Name: c.Name, Rank: i + 1, Score: c.Score,
			Metrics: metrics, Risks: risks, Price: c.Price, IWMPrice: iwm,
		})
	}
	if err := db.SaveScreenerPicks(ctx, runID, stored); err != nil {
		slog.Error("screener: save picks", "err", err)
		return
	}

	delivered := broadcast(ctx, db, bot, msgs)
	if delivered && len(picks) > 0 {
		tickers := make([]string, 0, len(picks))
		for _, c := range picks {
			tickers = append(tickers, c.Ticker)
		}
		if err := db.MarkScreenerPicksSent(ctx, runID, tickers); err != nil {
			slog.Error("screener: mark sent", "err", err)
		}
	}
	slog.Info("screener: done", "period", res.Period.String(), "stored", len(stored), "announced", len(picks), "delivered", delivered)
}

// broadcast sends every message to every linked chat and reports whether at
// least one chat received everything.
func broadcast(ctx context.Context, db *store.DB, bot *telegram.Bot, msgs []string) bool {
	chatIDs, err := db.GetLinkedChatIDs(ctx)
	if err != nil {
		slog.Error("screener: get chat IDs", "err", err)
		return false
	}
	if len(chatIDs) == 0 {
		slog.Info("screener: no linked users, nothing sent")
		return false
	}
	delivered := false
	for _, chatID := range chatIDs {
		ok := true
		for _, m := range msgs {
			if err := bot.SendMessage(ctx, chatID, m); err != nil {
				slog.Warn("screener: send failed", "chat_id", chatID, "err", err)
				ok = false
				break
			}
		}
		delivered = delivered || ok
	}
	return delivered
}

func printScreenerDryRun(res *screener.Result, picks []*screener.Candidate, msgs []string) {
	fmt.Printf("\n=== Screener dry run — data %s ===\n\nFunnel:\n", res.Period.Label())
	for _, s := range res.Funnel {
		fmt.Printf("  %5d  %s\n", s.Left, s.Label)
	}
	fmt.Printf("\nTop %d (skor: tumbuh/percepatan/margin/dilusi/neraca/insider/valuasi):\n", len(res.Ranked))
	for i, c := range res.Ranked {
		parts := ""
		for _, p := range c.Parts {
			parts += fmt.Sprintf("%d/", p.Points)
		}
		fmt.Printf("  %2d. %-6s skor %3d [%s]  growth %+.0f%%  mcap $%.0fM  P/S %s  %s\n",
			i+1, c.Ticker, c.Score, parts, c.Growth()*100, c.MarketCap/1e6, fmtPtr(c.PS), c.Industry)
	}
	fmt.Printf("\nAkan diumumkan: %d\n\n", len(picks))
	for _, m := range msgs {
		fmt.Println("--- pesan Telegram (HTML) ---")
		fmt.Println(m)
	}
}

func fmtPtr(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f", *v)
}

// ── screener-report ───────────────────────────────────────────────────────────

// runScreenerReport compares earlier candidates (first seen at least 90 days
// ago) with the small-cap ETF IWM over the same days.
func runScreenerReport(ctx context.Context, db *store.DB, bot *telegram.Bot, finnhub *news.FinnhubClient, dry bool) {
	picks, err := db.ScreenerPicksForReport(ctx, 90*24*time.Hour, 365*24*time.Hour)
	if err != nil {
		slog.Error("screener-report: load picks", "err", err)
		return
	}
	if len(picks) == 0 {
		slog.Info("screener-report: no candidates older than 90 days yet")
		return
	}
	iwmNow, err := finnhub.Price(ctx, "IWM")
	if err != nil {
		slog.Error("screener-report: IWM price", "err", err)
		return
	}

	var outs []screener.Outcome
	noPrice := 0
	for _, p := range picks {
		if ctx.Err() != nil {
			return
		}
		price, err := finnhub.Price(ctx, p.Ticker)
		if err != nil {
			slog.Warn("screener-report: no current price", "ticker", p.Ticker, "err", err)
			noPrice++
			continue
		}
		outs = append(outs, screener.Outcome{
			Ticker:    p.Ticker,
			Rank:      p.Rank,
			Return:    price/p.Price - 1,
			IWMReturn: iwmNow/p.IWMPrice - 1,
		})
	}
	if len(outs) == 0 {
		slog.Warn("screener-report: no prices available, report skipped")
		return
	}

	msg := screener.BuildReport(screener.Summarize(outs, noPrice))
	if dry {
		fmt.Println(msg)
		return
	}
	broadcast(ctx, db, bot, []string{msg})
	slog.Info("screener-report: done", "candidates", len(outs), "no_price", noPrice)
}
