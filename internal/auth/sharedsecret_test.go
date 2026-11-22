package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireSharedSecret(t *testing.T) {
	const secret = "correct-secret"
	handler := RequireSharedSecret(secret)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	tests := []struct {
		name       string
		headerVal  string
		setHeader  bool
		wantStatus int
	}{
		{"missing header", "", false, http.StatusUnauthorized},
		{"empty header", "", true, http.StatusUnauthorized},
		{"wrong key", "wrong-secret", true, http.StatusUnauthorized},
		{"correct key", secret, true, http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/meal/analyze", nil)
			if tt.setHeader {
				req.Header.Set("X-Api-Key", tt.headerVal)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
		})
	}
}
