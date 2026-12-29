package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// LinkTokenTTL is how long a Telegram link stays valid. Whoever holds the link
// can attach their chat to the account, so it is kept short.
const LinkTokenTTL = 15 * time.Minute

var ErrTokenNotFound = errors.New("token not found")
var ErrTokenUsed = errors.New("token already used")
var ErrTokenExpired = errors.New("token expired")

func (db *DB) CreateLinkToken(ctx context.Context, userID string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	expiresAt := time.Now().Add(LinkTokenTTL)

	_, err := db.Exec(ctx, `
		INSERT INTO telegram_link_tokens (token, user_id, expires_at)
		VALUES ($1, $2, $3)
	`, token, userID, expiresAt)
	return token, err
}

// UseLinkToken redeems a one-time token and links the chat to its user.
//
// Redemption is a single conditional UPDATE inside a transaction: two chats
// racing for the same token cannot both win, and if linking the chat fails the
// token is not burned. The reason for a failure is looked up afterwards, only
// to give the user a useful reply.
func (db *DB) UseLinkToken(ctx context.Context, token string, chatID int64) (*User, error) {
	if len(token) == 0 || len(token) > 64 {
		return nil, ErrTokenNotFound
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	var userID string
	err = tx.QueryRow(ctx, `
		UPDATE telegram_link_tokens t
		SET used_at = now()
		FROM users u
		JOIN allowed_emails ae ON ae.email = u.email
		WHERE t.token = $1
		  AND t.user_id = u.id
		  AND ae.is_active
		  AND t.used_at IS NULL
		  AND t.expires_at > now()
		RETURNING t.user_id
	`, token).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, db.linkTokenFailure(ctx, token)
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET telegram_chat_id = $1 WHERE id = $2`, chatID, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return db.GetUserByID(ctx, userID)
}

// linkTokenFailure explains why a token could not be redeemed.
func (db *DB) linkTokenFailure(ctx context.Context, token string) error {
	var expiresAt time.Time
	var usedAt *time.Time
	err := db.QueryRow(ctx, `SELECT expires_at, used_at FROM telegram_link_tokens WHERE token = $1`, token).Scan(&expiresAt, &usedAt)
	switch {
	case err != nil:
		return ErrTokenNotFound
	case usedAt != nil:
		return ErrTokenUsed
	case time.Now().After(expiresAt):
		return ErrTokenExpired
	default:
		// Valid token, but its owner is no longer allowed.
		return ErrTokenNotFound
	}
}

// GetLinkedChatIDs returns the Telegram chats of active users only: a revoked
// email must stop receiving alerts too.
func (db *DB) GetLinkedChatIDs(ctx context.Context) ([]int64, error) {
	rows, err := db.Query(ctx, `
		SELECT u.telegram_chat_id
		FROM users u
		JOIN allowed_emails ae ON ae.email = u.email
		WHERE u.telegram_chat_id IS NOT NULL
		  AND ae.is_active
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (db *DB) GetUserByID(ctx context.Context, id string) (*User, error) {
	var u User
	err := db.QueryRow(ctx, `
		SELECT u.id, u.email, u.name, ae.role,
		       u.telegram_chat_id, u.min_importance, u.digest_enabled,
		       u.created_at, u.last_login_at
		FROM users u
		JOIN allowed_emails ae ON ae.email = u.email
		WHERE u.id = $1
		  AND ae.is_active
	`, id).Scan(
		&u.ID, &u.Email, &u.Name, &u.Role,
		&u.TelegramChatID, &u.MinImportance, &u.DigestEnabled,
		&u.CreatedAt, &u.LastLoginAt,
	)
	if err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}
	return &u, nil
}
