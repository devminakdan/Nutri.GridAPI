package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
)

type AuthHandler struct {
	DB                   *pgxpool.Pool
	SigningKey           []byte
	GoogleVerifier       auth.GoogleIDTokenVerifier
	GoogleIdentityLinker auth.GoogleIdentityLinker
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

	userID, handle, err := auth.RedeemInvite(r.Context(), h.DB, body.Code)
	if errors.Is(err, auth.ErrInvalidInvite) {
		writeError(w, http.StatusUnauthorized, "invalid code")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"token":  auth.IssueBearer(userID, h.SigningKey),
		"handle": handle,
	})
}
