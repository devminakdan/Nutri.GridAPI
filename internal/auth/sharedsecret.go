package auth

import (
	"crypto/subtle"
	"net/http"
)

// RequireSharedSecret returns a chi-compatible middleware that rejects any
// request whose X-Api-Key header doesn't match secret.
//
// Unlike Middleware (bearer, per-user), this gates a group of endpoints
// behind one shared value — for the AI-track routes, which carry no user
// identity at all (see README's "single-tenant AI" note) and were
// previously wide open, per the TODO that used to sit on that route group
// in cmd/server/main.go.
func RequireSharedSecret(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got := r.Header.Get("X-Api-Key")
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
				http.Error(w, "missing or invalid api key", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
