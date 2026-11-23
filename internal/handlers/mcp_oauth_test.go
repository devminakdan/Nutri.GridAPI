package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

func TestMCPAuthorizationMetadataDiscovery(t *testing.T) {
	handler := NewMCPAuthHandler(nil, "http://localhost:8080", "google-client", "secret", []byte(strings.Repeat("s", 32)), nil)
	router := chi.NewRouter()
	handler.Mount(router)

	authResponse := httptest.NewRecorder()
	router.ServeHTTP(authResponse, httptest.NewRequest(http.MethodGet, "http://localhost:8080/.well-known/oauth-authorization-server", nil))
	if authResponse.Code != http.StatusOK {
		t.Fatalf("authorization metadata status = %d, want 200", authResponse.Code)
	}
	var authMetadata oauthex.AuthServerMeta
	if err := json.Unmarshal(authResponse.Body.Bytes(), &authMetadata); err != nil {
		t.Fatalf("decode authorization metadata: %v", err)
	}
	if authMetadata.Issuer != handler.Issuer || authMetadata.AuthorizationEndpoint != handler.Issuer+"/oauth/authorize" || !containsString(authMetadata.CodeChallengeMethodsSupported, "S256") {
		t.Fatalf("authorization metadata = %+v, missing issuer/endpoint/S256", authMetadata)
	}

	resourceResponse := httptest.NewRecorder()
	router.ServeHTTP(resourceResponse, httptest.NewRequest(http.MethodGet, "http://localhost:8080/.well-known/oauth-protected-resource/mcp", nil))
	if resourceResponse.Code != http.StatusOK {
		t.Fatalf("resource metadata status = %d, want 200", resourceResponse.Code)
	}
	var resourceMetadata oauthex.ProtectedResourceMetadata
	if err := json.Unmarshal(resourceResponse.Body.Bytes(), &resourceMetadata); err != nil {
		t.Fatalf("decode protected resource metadata: %v", err)
	}
	if resourceMetadata.Resource != handler.Resource || len(resourceMetadata.AuthorizationServers) != 1 || resourceMetadata.AuthorizationServers[0] != handler.Issuer {
		t.Fatalf("protected resource metadata = %+v, want resource %s and issuer %s", resourceMetadata, handler.Resource, handler.Issuer)
	}
}

func TestMCPAuthorizationCodePKCE(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if !validCodeVerifier(verifier) || !validCodeChallenge(challenge) || !verifyPKCE(challenge, verifier) {
		t.Fatal("valid S256 PKCE verifier/challenge rejected")
	}
	if verifyPKCE(challenge, verifier+"x") {
		t.Fatal("mismatched PKCE verifier accepted")
	}
	if validCodeChallenge(strings.Repeat("a", 42)) {
		t.Fatal("short PKCE challenge accepted")
	}
}

func TestMCPAccessTokenAudienceAndExpiry(t *testing.T) {
	start := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	handler := NewMCPAuthHandler(nil, "https://api.example.test", "google-client", "secret", []byte(strings.Repeat("s", 32)), nil)
	handler.Now = func() time.Time { return start }

	userID, familyID := uuid.New(), uuid.New()
	token, _, _, err := handler.issueAccessToken(userID, "client-1", []string{"weight:read"}, handler.Resource, familyID)
	if err != nil {
		t.Fatalf("issue access token: %v", err)
	}
	claims, err := handler.parseAccessToken(token)
	if err != nil || claims.Subject != userID.String() || claims.Audience != handler.Resource {
		t.Fatalf("parse valid access token: claims=%+v err=%v", claims, err)
	}

	wrongAudience, _, _, err := handler.issueAccessToken(userID, "client-1", []string{"weight:read"}, "https://other.example.test/mcp", familyID)
	if err != nil {
		t.Fatalf("issue wrong-audience test token: %v", err)
	}
	if _, err := handler.parseAccessToken(wrongAudience); err == nil {
		t.Fatal("wrong-resource token accepted")
	}

	handler.Now = func() time.Time { return start.Add(mcpAccessTokenLifetime + time.Second) }
	if _, err := handler.VerifyToken(context.Background(), token, nil); !errors.Is(err, mcpauth.ErrInvalidToken) {
		t.Fatalf("expired token error = %v, want ErrInvalidToken", err)
	}
}

func TestMCPRedirectURIValidation(t *testing.T) {
	tests := []struct {
		name       string
		registered string
		requested  string
		want       bool
	}{
		{name: "exact HTTPS", registered: "https://client.example/callback", requested: "https://client.example/callback", want: true},
		{name: "loopback dynamic port", registered: "http://127.0.0.1:32100/callback", requested: "http://127.0.0.1:49876/callback", want: true},
		{name: "custom native scheme exact", registered: "nutrigrid-client:/oauth/callback", requested: "nutrigrid-client:/oauth/callback", want: true},
		{name: "unregistered redirect", registered: "https://client.example/callback", requested: "https://attacker.example/callback", want: false},
		{name: "non-loopback HTTP", registered: "http://client.example/callback", requested: "http://client.example/callback", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := matchesRegisteredRedirect([]string{test.registered}, test.requested); got != test.want {
				t.Fatalf("matchesRegisteredRedirect() = %v, want %v", got, test.want)
			}
		})
	}
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
