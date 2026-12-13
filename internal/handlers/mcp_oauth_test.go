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

	"github.com/danilminakov/nutrigrid-server/internal/testdb"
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
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(authResponse.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["jwks_uri"]; ok {
		t.Error("authorization metadata must omit jwks_uri when no public key set is published")
	}
	var authMetadata oauthex.AuthServerMeta
	if err := json.Unmarshal(authResponse.Body.Bytes(), &authMetadata); err != nil {
		t.Fatalf("decode authorization metadata: %v", err)
	}
	if authMetadata.Issuer != handler.Issuer || authMetadata.AuthorizationEndpoint != handler.Issuer+"/oauth/authorize" || !containsString(authMetadata.CodeChallengeMethodsSupported, "S256") {
		t.Fatalf("authorization metadata = %+v, missing issuer/endpoint/S256", authMetadata)
	}

	if authMetadata.RegistrationEndpoint != handler.Issuer+"/oauth/register" || authMetadata.TokenEndpoint != handler.Issuer+"/oauth/token" {
		t.Fatalf("unexpected registration or token endpoint: %+v", authMetadata)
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

func TestMCPRegistrationScopes(t *testing.T) {
	for _, raw := range []string{"", "  "} {
		scopes, err := parseScopes(raw, true)
		if err != nil || scopes == nil || len(scopes) != 0 {
			t.Fatalf("registration scope %q = %#v, %v, want non-nil empty array", raw, scopes, err)
		}
		if _, err := parseScopes(raw, false); err == nil {
			t.Error("authorization accepted an empty scope")
		}
	}
	if _, err := parseScopes("unknown", true); err == nil {
		t.Error("registration accepted an unsupported scope")
	}
}

func TestMCPRegisterClientWithoutScope(t *testing.T) {
	pool := testdb.Open(t, nil)
	h := NewMCPAuthHandler(pool, "https://api.example.test", "client", "secret", []byte(strings.Repeat("s", 32)), nil)
	router := chi.NewRouter()
	h.Mount(router)
	body := `{"redirect_uris":["https://client.example/callback"],"token_endpoint_auth_method":"none"}`
	req := httptest.NewRequest(http.MethodPost, h.Issuer+"/oauth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var result struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	client, err := h.getClient(t.Context(), result.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	if client.Scopes == nil || len(client.Scopes) != 0 {
		t.Fatalf("registered scopes = %#v, want empty array", client.Scopes)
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

func TestMCPConsentFormAction(t *testing.T) {
	const stable = "https://chatgpt.com/connector_platform_oauth_redirect"
	const unique = "https://chatgpt.com/connector/oauth/abc-123_x"
	for _, tc := range []struct {
		redirect string
		want     string
	}{
		{stable, "'self' " + stable},
		{unique, "'self' " + unique},
		{"https://client.example/callback", "'self'"},
		{"http://chatgpt.com/connector_platform_oauth_redirect", "'self'"},
		{"https://chatgpt.com.example.org/connector/oauth/sample", "'self'"},
		{"https://chatgpt.com/other", "'self'"},
		{unique + "; script-src *", "'self'"},
		{unique + "/../other", "'self'"},
	} {
		t.Run(tc.redirect, func(t *testing.T) {
			w := httptest.NewRecorder()
			setConsentSecurityHeaders(w, tc.redirect)
			want := "default-src 'none'; style-src 'unsafe-inline'; form-action " + tc.want + "; base-uri 'none'; frame-ancestors 'none'"
			if got := w.Header().Get("Content-Security-Policy"); got != want {
				t.Fatalf("unexpected consent policy %q, want %q", got, want)
			}
			if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Errorf("consent referrer policy = %q", got)
			}
		})
	}
}
