package auth

import (
	"context"
	"testing"
)

func TestNewGoogleOIDCVerifierRequiresClientID(t *testing.T) {
	if _, err := NewGoogleOIDCVerifier(" "); err == nil {
		t.Fatal("NewGoogleOIDCVerifier() error = nil, want missing client ID error")
	}
}

func TestGoogleOIDCVerifierRejectsMalformedToken(t *testing.T) {
	verifier, err := NewGoogleOIDCVerifier("google-web-client-id")
	if err != nil {
		t.Fatalf("NewGoogleOIDCVerifier() error = %v", err)
	}

	if _, err := verifier.Verify(context.Background(), "not-a-jwt"); err == nil {
		t.Fatal("Verify() error = nil, want malformed token error")
	}
}
