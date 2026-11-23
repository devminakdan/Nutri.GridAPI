package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrGoogleIdentityConflict = errors.New("google identity is already linked to another account")

// GoogleIdentityLinker links a verified Google subject to an existing user.
type GoogleIdentityLinker interface {
	LinkGoogleIdentity(ctx context.Context, userID uuid.UUID, googleSub string) error
}

// GoogleIdentityStore persists the one-to-one mapping between a NutriGrid user
// and a Google account subject.
type GoogleIdentityStore struct {
	DB *pgxpool.Pool
}

func (s *GoogleIdentityStore) LinkGoogleIdentity(ctx context.Context, userID uuid.UUID, googleSub string) error {
	tag, err := s.DB.Exec(ctx, `
		INSERT INTO user_google_identities (user_id, google_sub)
		VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, userID, googleSub)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}

	// A conflict may mean this exact identity is already attached to this user
	// (an idempotent retry), or that either unique key belongs to another row.
	rows, err := s.DB.Query(ctx, `
		SELECT user_id, google_sub
		  FROM user_google_identities
		 WHERE user_id = $1 OR google_sub = $2`, userID, googleSub)
	if err != nil {
		return err
	}
	defer rows.Close()

	alreadyLinked := false
	for rows.Next() {
		var existingUserID uuid.UUID
		var existingSub string
		if err := rows.Scan(&existingUserID, &existingSub); err != nil {
			return err
		}
		if existingUserID == userID && existingSub == googleSub {
			alreadyLinked = true
			continue
		}
		return ErrGoogleIdentityConflict
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if alreadyLinked {
		return nil
	}
	return ErrGoogleIdentityConflict
}
