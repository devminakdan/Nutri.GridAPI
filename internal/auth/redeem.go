package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrInvalidInvite is returned by RedeemInvite when code matches no pending
// invite.
var ErrInvalidInvite = errors.New("invalid invite code")

// RedeemInvite checks code against every user with a pending invite —
// bcrypt hashes aren't searchable, so at this app's scale (a handful of
// rows) it's a scan, not a lookup. On match it burns the invite (clears
// token_hash, same as a second exchange of the same code failing) and
// returns the user. AuthHandler.Exchange uses it to turn a one-time invite
// code into the authenticated user id for a bearer token.
func RedeemInvite(ctx context.Context, db *pgxpool.Pool, code string) (uuid.UUID, string, error) {
	rows, err := db.Query(ctx, `SELECT id, handle, token_hash FROM users WHERE token_hash <> ''`)
	if err != nil {
		return uuid.Nil, "", err
	}
	defer rows.Close()

	var (
		matched uuid.UUID
		handle  string
		found   bool
	)
	for rows.Next() {
		var id uuid.UUID
		var h, hash string
		if err := rows.Scan(&id, &h, &hash); err != nil {
			continue
		}
		if CheckInvite(code, hash) {
			matched, handle, found = id, h, true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return uuid.Nil, "", err
	}
	if !found {
		return uuid.Nil, "", ErrInvalidInvite
	}

	if _, err := db.Exec(ctx, `UPDATE users SET token_hash = '' WHERE id = $1`, matched); err != nil {
		return uuid.Nil, "", err
	}
	return matched, handle, nil
}
