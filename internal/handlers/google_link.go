package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
)

type googleLinkRequest struct {
	IDToken string `json:"id_token"`
}

// LinkGoogle POST /v1/auth/google/link — link a verified Google account to
// the existing user from the authenticated NutriGrid bearer token.
func (h *AuthHandler) LinkGoogle(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "no user")
		return
	}
	if h.GoogleVerifier == nil || h.GoogleIdentityLinker == nil {
		writeError(w, http.StatusServiceUnavailable, "Google account linking is not configured")
		return
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, "content-type must be application/json")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	var body googleLinkRequest
	if err := decoder.Decode(&body); err != nil || strings.TrimSpace(body.IDToken) == "" {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}

	googleSub, err := h.GoogleVerifier.Verify(r.Context(), body.IDToken)
	if err != nil || googleSub == "" {
		writeError(w, http.StatusUnauthorized, "invalid Google ID token")
		return
	}

	if err := h.GoogleIdentityLinker.LinkGoogleIdentity(r.Context(), userID, googleSub); err != nil {
		if errors.Is(err, auth.ErrGoogleIdentityConflict) {
			writeError(w, http.StatusConflict, "Google account is already linked")
			return
		}
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	writeJSON(w, http.StatusOK, map[string]bool{"linked": true})
}
