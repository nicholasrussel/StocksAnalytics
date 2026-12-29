package store

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// TestInactiveUsersLoseAccess runs against a real database, so it is skipped
// unless TEST_DATABASE_URL is set. It creates two throwaway users with
// "@example.invalid" addresses and removes them afterwards.
func TestInactiveUsersLoseAccess(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	emails := map[string]string{
		"active":   "zz-active-" + suffix + "@example.invalid",
		"inactive": "zz-inactive-" + suffix + "@example.invalid",
	}
	chat := map[string]int64{"active": -9000000001, "inactive": -9000000002}
	ticker := "ZZTEST" + suffix[len(suffix)-4:]

	t.Cleanup(func() {
		for _, e := range emails {
			db.Exec(ctx, `DELETE FROM watchlist_items WHERE user_id IN (SELECT id FROM users WHERE email = $1)`, e)
			db.Exec(ctx, `DELETE FROM users WHERE email = $1`, e)
			db.Exec(ctx, `DELETE FROM allowed_emails WHERE email = $1`, e)
		}
		db.Exec(ctx, `DELETE FROM companies WHERE ticker = $1`, ticker)
	})

	ids := map[string]string{}
	for k, e := range emails {
		if _, err := db.Exec(ctx, `INSERT INTO allowed_emails (email, role) VALUES ($1, 'member')`, e); err != nil {
			t.Fatal(err)
		}
		u, err := db.GetOrCreateUser(ctx, e, k)
		if err != nil {
			t.Fatal(err)
		}
		ids[k] = u.ID
		if _, err := db.Exec(ctx, `UPDATE users SET telegram_chat_id = $1 WHERE id = $2`, chat[k], u.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AddToWatchlist(ctx, u.ID, ticker, "Test Co", "watching"); err != nil {
			t.Fatal(err)
		}
	}

	check := func(label string, wantActive, wantInactive bool) {
		t.Helper()
		_, errA := db.GetUserByEmail(ctx, emails["active"])
		_, errI := db.GetUserByEmail(ctx, emails["inactive"])
		if (errA == nil) != wantActive || (errI == nil) != wantInactive {
			t.Errorf("%s: GetUserByEmail active ok=%v inactive ok=%v", label, errA == nil, errI == nil)
		}
		_, errA = db.GetUserByID(ctx, ids["active"])
		_, errI = db.GetUserByID(ctx, ids["inactive"])
		if (errA == nil) != wantActive || (errI == nil) != wantInactive {
			t.Errorf("%s: GetUserByID active ok=%v inactive ok=%v", label, errA == nil, errI == nil)
		}
		chats, err := db.GetLinkedChatIDs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(chats, chat["active"]) != wantActive || slices.Contains(chats, chat["inactive"]) != wantInactive {
			t.Errorf("%s: GetLinkedChatIDs wrong for active=%v inactive=%v", label, wantActive, wantInactive)
		}
		tickers, err := db.GetAllWatchlistTickers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// The ticker is on both watchlists, so it stays while either user is active.
		if slices.Contains(tickers, ticker) != (wantActive || wantInactive) {
			t.Errorf("%s: GetAllWatchlistTickers contains %s = %v", label, ticker, slices.Contains(tickers, ticker))
		}
	}

	check("both active", true, true)

	if _, err := db.Exec(ctx, `UPDATE allowed_emails SET is_active = false WHERE email = $1`, emails["inactive"]); err != nil {
		t.Fatal(err)
	}
	check("one revoked", true, false)

	if _, err := db.Exec(ctx, `UPDATE allowed_emails SET is_active = false WHERE email = $1`, emails["active"]); err != nil {
		t.Fatal(err)
	}
	tickers, _ := db.GetAllWatchlistTickers(ctx)
	if slices.Contains(tickers, ticker) {
		t.Errorf("a ticker watched only by revoked users must not be polled")
	}
	if _, err := db.GetOrCreateUser(ctx, emails["active"], "x"); err != ErrNotAllowed {
		t.Errorf("GetOrCreateUser for revoked email = %v, want ErrNotAllowed", err)
	}
}
