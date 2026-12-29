package store

import (
	"context"
	"strings"
	"time"
)

type Company struct {
	Ticker    string    `json:"ticker"`
	Name      string    `json:"name"`
	Exchange  *string   `json:"exchange,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// EnsureCompany creates the company row if it does not exist yet. An existing
// row is left untouched: companies are shared by all users, so one user's input
// must never rename a company for everyone else.
func (db *DB) EnsureCompany(ctx context.Context, ticker, name string) error {
	ticker = strings.ToUpper(strings.TrimSpace(ticker))
	_, err := db.Exec(ctx, `
		INSERT INTO companies (ticker, name, updated_at)
		VALUES ($1, $2, now())
		ON CONFLICT (ticker) DO NOTHING
	`, ticker, name)
	return err
}
