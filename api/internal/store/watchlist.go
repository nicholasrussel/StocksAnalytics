package store

import (
	"context"
	"errors"
	"strings"
	"time"
)

type WatchlistItem struct {
	Ticker  string    `json:"ticker"`
	Name    string    `json:"name"`
	Status  string    `json:"status"`
	Note    *string   `json:"note,omitempty"`
	AddedAt time.Time `json:"added_at"`
}

func (db *DB) GetWatchlist(ctx context.Context, userID string) ([]WatchlistItem, error) {
	rows, err := db.Query(ctx, `
		SELECT w.ticker, c.name, w.status, w.note, w.added_at
		FROM watchlist_items w
		JOIN companies c ON c.ticker = w.ticker
		WHERE w.user_id = $1
		ORDER BY w.added_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []WatchlistItem
	for rows.Next() {
		var it WatchlistItem
		if err := rows.Scan(&it.Ticker, &it.Name, &it.Status, &it.Note, &it.AddedAt); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if items == nil {
		items = []WatchlistItem{}
	}
	return items, rows.Err()
}

// MaxWatchlistItems caps the tickers one user can follow, which also bounds how
// much news/analysis API quota a single user can consume.
const MaxWatchlistItems = 30

var ErrWatchlistFull = errors.New("watchlist is full")

func (db *DB) AddToWatchlist(ctx context.Context, userID, ticker, name, status string) (*WatchlistItem, error) {
	ticker = strings.ToUpper(strings.TrimSpace(ticker))

	// Changing the status of a ticker already on the list is always allowed;
	// only a new ticker counts against the limit.
	var count int
	var exists bool
	if err := db.QueryRow(ctx, `
		SELECT count(*), COALESCE(bool_or(ticker = $2), false)
		FROM watchlist_items WHERE user_id = $1
	`, userID, ticker).Scan(&count, &exists); err != nil {
		return nil, err
	}
	if !exists && count >= MaxWatchlistItems {
		return nil, ErrWatchlistFull
	}

	if err := db.EnsureCompany(ctx, ticker, name); err != nil {
		return nil, err
	}

	var it WatchlistItem
	err := db.QueryRow(ctx, `
		WITH ins AS (
			INSERT INTO watchlist_items (user_id, ticker, status)
			VALUES ($1, $2, $3)
			ON CONFLICT (user_id, ticker) DO UPDATE
			  SET status = EXCLUDED.status
			RETURNING ticker, status, note, added_at
		)
		SELECT ins.ticker, c.name, ins.status, ins.note, ins.added_at
		FROM ins JOIN companies c ON c.ticker = ins.ticker
	`, userID, ticker, status).Scan(
		&it.Ticker, &it.Name, &it.Status, &it.Note, &it.AddedAt,
	)
	if err != nil {
		return nil, err
	}
	return &it, nil
}

func (db *DB) RemoveFromWatchlist(ctx context.Context, userID, ticker string) error {
	ticker = strings.ToUpper(strings.TrimSpace(ticker))
	_, err := db.Exec(ctx, `
		DELETE FROM watchlist_items WHERE user_id = $1 AND ticker = $2
	`, userID, ticker)
	return err
}

// GetAllWatchlistTickers returns distinct tickers across the watchlists of
// active users; a revoked user's tickers no longer use up API quota.
func (db *DB) GetAllWatchlistTickers(ctx context.Context) ([]string, error) {
	rows, err := db.Query(ctx, `
		SELECT DISTINCT w.ticker
		FROM watchlist_items w
		JOIN users u ON u.id = w.user_id
		JOIN allowed_emails ae ON ae.email = u.email
		WHERE ae.is_active
		ORDER BY w.ticker
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tickers []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		tickers = append(tickers, t)
	}
	return tickers, rows.Err()
}
