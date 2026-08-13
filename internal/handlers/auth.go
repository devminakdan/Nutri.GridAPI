package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
)

type AuthHandler struct {
	DB         *pgxpool.Pool
	SigningKey []byte
}

// Exchange POST /v1/auth/exchange { "code": "invite_..." } -> { "token": "...", "handle": "denis" }
func (h *AuthHandler) Exchange(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Code == "" {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}

	// bcrypt hashes are not searchable, so we scan every pending invite.
	// At the current scale this is a handful of rows; when it grows the
	// invite code should carry a prefix identifying its user row.
	rows, err := h.DB.Query(r.Context(),
		`SELECT id, handle, token_hash
		   FROM users
		  WHERE token_hash <> ''`,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}
	defer rows.Close()

	var (
		matched uuid.UUID
		handle  string
		found   bool
	)
	for rows.Next() {
		var id uuid.UUID
		var h1, hash string
		if err := rows.Scan(&id, &h1, &hash); err != nil {
			continue
		}
		if auth.CheckInvite(body.Code, hash) {
			matched, handle, found = id, h1, true
			break
		}
	}
	if !found {
		writeError(w, http.StatusUnauthorized, "invalid code")
		return
	}

	if _, err := h.DB.Exec(r.Context(),
		`UPDATE users SET token_hash = '' WHERE id = $1`, matched,
	); err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"token":  auth.IssueBearer(matched, h.SigningKey),
		"handle": handle,
	})
}
