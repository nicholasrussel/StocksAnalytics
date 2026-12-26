package store

import (
	"context"
	"time"
)

// ScreenerPick is one stored candidate.
type ScreenerPick struct {
	Ticker   string
	Name     string
	Rank     int
	Score    int
	Metrics  []byte // JSON
	Risks    []byte // JSON array
	Price    float64
	IWMPrice float64
}

func (db *DB) CreateScreenerRun(ctx context.Context, period string, funnel []byte) (int64, error) {
	var id int64
	err := db.QueryRow(ctx, `
		INSERT INTO screener_runs (data_period, funnel) VALUES ($1, $2) RETURNING id
	`, period, funnel).Scan(&id)
	return id, err
}

func (db *DB) SaveScreenerPicks(ctx context.Context, runID int64, picks []ScreenerPick) error {
	for _, p := range picks {
		_, err := db.Exec(ctx, `
			INSERT INTO screener_picks (run_id, ticker, name, rank, score, metrics, risks, price, iwm_price)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (run_id, ticker) DO NOTHING
		`, runID, p.Ticker, p.Name, p.Rank, p.Score, p.Metrics, p.Risks, p.Price, p.IWMPrice)
		if err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) MarkScreenerPicksSent(ctx context.Context, runID int64, tickers []string) error {
	_, err := db.Exec(ctx, `
		UPDATE screener_picks SET sent_at = now()
		WHERE run_id = $1 AND ticker = ANY($2)
	`, runID, tickers)
	return err
}

// RecentlySentScreenerScores returns, for each ticker announced within the
// window, the score it had the last time it was announced.
func (db *DB) RecentlySentScreenerScores(ctx context.Context, within time.Duration) (map[string]int, error) {
	rows, err := db.Query(ctx, `
		SELECT DISTINCT ON (ticker) ticker, score
		FROM screener_picks
		WHERE sent_at IS NOT NULL AND sent_at > now() - make_interval(secs => $1)
		ORDER BY ticker, sent_at DESC
	`, within.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]int{}
	for rows.Next() {
		var t string
		var s int
		if err := rows.Scan(&t, &s); err != nil {
			return nil, err
		}
		out[t] = s
	}
	return out, rows.Err()
}

// ReportPick is the first time a ticker appeared among the stored candidates.
type ReportPick struct {
	Ticker   string
	Rank     int
	Price    float64
	IWMPrice float64
}

// ScreenerPicksForReport returns each ticker's first appearance, for tickers
// first seen between minAge and maxAge ago.
func (db *DB) ScreenerPicksForReport(ctx context.Context, minAge, maxAge time.Duration) ([]ReportPick, error) {
	rows, err := db.Query(ctx, `
		SELECT ticker, rank, price, iwm_price FROM (
			SELECT DISTINCT ON (p.ticker)
			       p.ticker, p.rank, p.price::float8 AS price, p.iwm_price::float8 AS iwm_price, r.created_at
			FROM screener_picks p
			JOIN screener_runs r ON r.id = p.run_id
			ORDER BY p.ticker, r.created_at ASC
		) first_seen
		WHERE created_at <= now() - make_interval(secs => $1)
		  AND created_at >  now() - make_interval(secs => $2)
		ORDER BY ticker
	`, minAge.Seconds(), maxAge.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ReportPick
	for rows.Next() {
		var p ReportPick
		if err := rows.Scan(&p.Ticker, &p.Rank, &p.Price, &p.IWMPrice); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
