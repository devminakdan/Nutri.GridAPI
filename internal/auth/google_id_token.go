package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	googleIssuer  = "https://accounts.google.com"
	googleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"
)

// GoogleIDTokenVerifier verifies Google-signed ID tokens and returns the stable
// Google subject. Implementations must never log the raw token.
type GoogleIDTokenVerifier interface {
	Verify(ctx context.Context, rawIDToken string) (string, error)
}

type GoogleIDTokenClaims struct {
	Subject string
	Nonce   string
}

type GoogleOIDCVerifier struct {
	verifier *oidc.IDTokenVerifier
}

func NewGoogleOIDCVerifier(clientID string) (*GoogleOIDCVerifier, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return nil, errors.New("Google OAuth client ID is required")
	}

	keySet := oidc.NewRemoteKeySet(context.Background(), googleJWKSURL)
	return &GoogleOIDCVerifier{
		verifier: oidc.NewVerifier(googleIssuer, keySet, &oidc.Config{ClientID: clientID}),
	}, nil
}

func (v *GoogleOIDCVerifier) Verify(ctx context.Context, rawIDToken string) (string, error) {
	claims, err := v.VerifyClaims(ctx, rawIDToken)
	if err != nil {
		return "", err
	}
	return claims.Subject, nil
}

func (v *GoogleOIDCVerifier) VerifyClaims(ctx context.Context, rawIDToken string) (GoogleIDTokenClaims, error) {
	if strings.TrimSpace(rawIDToken) == "" {
		return GoogleIDTokenClaims{}, errors.New("Google ID token is required")
	}

	idToken, err := v.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return GoogleIDTokenClaims{}, fmt.Errorf("verify Google ID token: %w", err)
	}
	if idToken.Subject == "" {
		return GoogleIDTokenClaims{}, errors.New("Google ID token has no subject")
	}
	var extra struct {
		Nonce string `json:"nonce"`
	}
	if err := idToken.Claims(&extra); err != nil {
		return GoogleIDTokenClaims{}, fmt.Errorf("read Google ID token claims: %w", err)
	}
	return GoogleIDTokenClaims{Subject: idToken.Subject, Nonce: extra.Nonce}, nil
}
