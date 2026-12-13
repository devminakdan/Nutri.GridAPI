package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
)

const (
	mcpAccessTokenLifetime  = 15 * time.Minute
	mcpRefreshTokenLifetime = 30 * 24 * time.Hour
	mcpAuthCodeLifetime     = 5 * time.Minute
	mcpFlowLifetime         = 10 * time.Minute
	mcpScopeWeight          = "weight:read"
	mcpScopeWorkouts        = "workouts:read"
	mcpScopeNutrition       = "nutrition:read"
	mcpScopeOffline         = "offline_access"
)

var (
	mcpSupportedScopes  = []string{mcpScopeWeight, mcpScopeWorkouts, mcpScopeNutrition, mcpScopeOffline}
	pkceVerifierRE      = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	chatGPTCallbackRE   = regexp.MustCompile(`^https://chatgpt\.com/(connector_platform_oauth_redirect|connector/oauth/[A-Za-z0-9_-]+)$`)
	errMCPInvalidClient = errors.New("invalid client")
	errMCPInvalidGrant  = errors.New("invalid grant")
)

type MCPAuthHandler struct {
	DB                 *pgxpool.Pool
	Issuer             string
	Resource           string
	GoogleClientID     string
	GoogleClientSecret string
	SigningKey         []byte
	GoogleVerifier     *auth.GoogleOIDCVerifier
	AllowedOrigins     []string
	Now                func() time.Time
	rateLimiter        *requestRateLimiter
}

type mcpOAuthClient struct {
	ClientID     string
	ClientName   string
	RedirectURIs []string
	GrantTypes   []string
	Scopes       []string
}

type mcpOAuthFlow struct {
	StateHash     string
	ClientID      string
	RedirectURI   string
	ClientState   string
	CodeChallenge string
	Scopes        []string
	Resource      string
	GoogleNonce   string
	ConsentHash   string
	CSRFHash      string
	UserID        string
	ExpiresAt     time.Time
}

type mcpOAuthClaims struct {
	Issuer   string `json:"iss"`
	Subject  string `json:"sub"`
	Audience string `json:"aud"`
	Expires  int64  `json:"exp"`
	IssuedAt int64  `json:"iat"`
	JTI      string `json:"jti"`
	ClientID string `json:"client_id"`
	Scope    string `json:"scope"`
	FamilyID string `json:"family_id"`
}

type mcpRegistrationRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri"`
	LogoURI                 string   `json:"logo_uri"`
	TOSURI                  string   `json:"tos_uri"`
	PolicyURI               string   `json:"policy_uri"`
	Contacts                []string `json:"contacts"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	ApplicationType         string   `json:"application_type"`
	Scope                   string   `json:"scope"`
	SoftwareID              string   `json:"software_id"`
	SoftwareVersion         string   `json:"software_version"`
}

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>NutriGrid access</title></head>
<body><main><h1>Allow {{.ClientName}} to access NutriGrid?</h1><p>This MCP client will be able to read the following data:</p><ul>{{range .Scopes}}<li>{{.}}</li>{{end}}</ul><form method="post" action="/oauth/consent"><input type="hidden" name="csrf" value="{{.CSRF}}"><button name="action" value="allow" type="submit">Allow</button><button name="action" value="deny" type="submit">Deny</button></form></main></body></html>`))

func NewMCPAuthHandler(pool *pgxpool.Pool, issuer, googleClientID, googleClientSecret string, signingKey []byte, verifier *auth.GoogleOIDCVerifier, allowedOrigins ...[]string) *MCPAuthHandler {
	var origins []string
	if len(allowedOrigins) > 0 {
		origins = append(origins, allowedOrigins[0]...)
	}
	return &MCPAuthHandler{
		DB:                 pool,
		Issuer:             strings.TrimRight(issuer, "/"),
		Resource:           strings.TrimRight(issuer, "/") + "/mcp",
		GoogleClientID:     googleClientID,
		GoogleClientSecret: googleClientSecret,
		SigningKey:         signingKey,
		GoogleVerifier:     verifier,
		AllowedOrigins:     origins,
		Now:                time.Now,
		rateLimiter:        newMCPRequestLimiter(10, 30),
	}
}

func (h *MCPAuthHandler) Mount(r chi.Router) {
	metadata := &oauthex.ProtectedResourceMetadata{
		Resource:               h.Resource,
		AuthorizationServers:   []string{h.Issuer},
		ScopesSupported:        mcpSupportedScopes,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "NutriGrid MCP",
	}
	r.Handle("/.well-known/oauth-protected-resource/mcp", h.publicMetadata(mcpauth.ProtectedResourceMetadataHandler(metadata)))
	r.Handle("/.well-known/oauth-authorization-server", h.publicMetadata(http.HandlerFunc(h.authorizationServerMetadata)))
	r.Method(http.MethodPost, "/oauth/register", h.middleware(http.HandlerFunc(h.registerClient)))
	r.Method(http.MethodOptions, "/oauth/register", h.middleware(http.HandlerFunc(h.registerClient)))
	r.Method(http.MethodGet, "/oauth/authorize", h.hostOnly(http.HandlerFunc(h.authorize)))
	r.Method(http.MethodGet, "/oauth/google/callback", h.hostOnly(http.HandlerFunc(h.googleCallback)))
	r.Method(http.MethodPost, "/oauth/consent", h.middleware(http.HandlerFunc(h.consent)))
	r.Method(http.MethodPost, "/oauth/token", h.middleware(http.HandlerFunc(h.token)))
	r.Method(http.MethodOptions, "/oauth/token", h.middleware(http.HandlerFunc(h.token)))
	r.Method(http.MethodPost, "/oauth/revoke", h.middleware(http.HandlerFunc(h.revoke)))
	r.Method(http.MethodOptions, "/oauth/revoke", h.middleware(http.HandlerFunc(h.revoke)))
}

func (h *MCPAuthHandler) middleware(next http.Handler) http.Handler {
	return h.rateLimiter.middleware(mcpOriginHostProtection(h.Issuer, h.AllowedOrigins, next))
}

func (h *MCPAuthHandler) hostOnly(next http.Handler) http.Handler {
	return h.rateLimiter.middleware(mcpHostProtection(h.Issuer, next))
}

func (h *MCPAuthHandler) publicMetadata(next http.Handler) http.Handler {
	return h.rateLimiter.middleware(mcpHostProtection(h.Issuer, next))
}

func (h *MCPAuthHandler) authorizationServerMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// The SDK's AuthServerMeta emits an empty jwks_uri even without a key set.
	// RFC 8414 requires an HTTPS URL when the optional field is present.
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         h.Issuer,
		"authorization_endpoint":                         h.Issuer + "/oauth/authorize",
		"token_endpoint":                                 h.Issuer + "/oauth/token",
		"registration_endpoint":                          h.Issuer + "/oauth/register",
		"revocation_endpoint":                            h.Issuer + "/oauth/revoke",
		"scopes_supported":                               mcpSupportedScopes,
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

func (h *MCPAuthHandler) registerClient(w http.ResponseWriter, r *http.Request) {
	if !isJSONRequest(r) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var registration mcpRegistrationRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&registration); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	if len(registration.RedirectURIs) == 0 || len(registration.RedirectURIs) > 10 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri")
		return
	}
	if strings.TrimSpace(registration.ClientName) == "" {
		registration.ClientName = "MCP client"
	}
	if len(registration.ClientName) > 200 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	seenRedirects := make(map[string]struct{}, len(registration.RedirectURIs))
	for _, redirectURI := range registration.RedirectURIs {
		if err := validateClientRedirectURI(redirectURI); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri")
			return
		}
		if _, exists := seenRedirects[redirectURI]; exists {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri")
			return
		}
		seenRedirects[redirectURI] = struct{}{}
	}
	if registration.TokenEndpointAuthMethod != "" && registration.TokenEndpointAuthMethod != "none" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	if len(registration.GrantTypes) == 0 {
		registration.GrantTypes = []string{"authorization_code"}
	}
	if !slices.Contains(registration.GrantTypes, "authorization_code") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	for _, grant := range registration.GrantTypes {
		if grant != "authorization_code" && grant != "refresh_token" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
			return
		}
	}
	if len(registration.ResponseTypes) == 0 {
		registration.ResponseTypes = []string{"code"}
	}
	if len(registration.ResponseTypes) != 1 || registration.ResponseTypes[0] != "code" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	registeredScopes, err := parseScopes(registration.Scope, true)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope")
		return
	}
	clientID, err := newOpaqueToken(24)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	clientID = "mcp_" + clientID
	redirectsJSON, err := json.Marshal(registration.RedirectURIs)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	_, err = h.DB.Exec(r.Context(), `
		INSERT INTO mcp_oauth_clients (client_id, client_name, redirect_uris, grant_types, registered_scopes)
		VALUES ($1, $2, $3, $4, $5)`,
		clientID, registration.ClientName, redirectsJSON, registration.GrantTypes, registeredScopes)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  clientID,
		"client_name":                registration.ClientName,
		"redirect_uris":              registration.RedirectURIs,
		"grant_types":                registration.GrantTypes,
		"response_types":             registration.ResponseTypes,
		"token_endpoint_auth_method": "none",
	})
}

func (h *MCPAuthHandler) authorize(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.RawQuery) > 8<<10 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	q := r.URL.Query()
	if !singleValues(q, "client_id", "response_type", "redirect_uri", "state", "scope", "resource", "code_challenge", "code_challenge_method") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	client, err := h.getClient(r.Context(), q.Get("client_id"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client")
		return
	}
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	if q.Get("response_type") != "code" || q.Get("state") == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	redirectURI := q.Get("redirect_uri")
	if !matchesRegisteredRedirect(client.RedirectURIs, redirectURI) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if q.Get("resource") != h.Resource {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target")
		return
	}
	if q.Get("code_challenge_method") != "S256" || !validCodeChallenge(q.Get("code_challenge")) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	scopes, err := parseScopes(q.Get("scope"), false)
	if err != nil || len(scopes) == 0 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope")
		return
	}
	if len(client.Scopes) > 0 && !scopeSubset(scopes, client.Scopes) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope")
		return
	}
	if slices.Contains(scopes, mcpScopeOffline) && !slices.Contains(client.GrantTypes, "refresh_token") {
		scopes = slices.DeleteFunc(scopes, func(scope string) bool { return scope == mcpScopeOffline })
	}
	if len(q.Get("state")) > 1024 || len(redirectURI) > 2048 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	state, err := newOpaqueToken(32)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	nonce, err := newOpaqueToken(32)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	_, err = h.DB.Exec(r.Context(), `
		INSERT INTO mcp_oauth_flows
			(state_hash, client_id, redirect_uri, client_state, code_challenge, scopes, resource, google_nonce, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		hashOpaque(state), client.ClientID, redirectURI, q.Get("state"), q.Get("code_challenge"), scopes, h.Resource, nonce, h.now().Add(mcpFlowLifetime))
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	googleURL := h.googleOAuthConfig().AuthCodeURL(state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.SetAuthURLParam("prompt", "select_account"),
	)
	http.Redirect(w, r, googleURL, http.StatusFound)
}

func (h *MCPAuthHandler) googleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	state := query.Get("state")
	code := query.Get("code")
	if len(r.URL.RawQuery) > 8<<10 || !singleValues(query, "state", "code", "error") || state == "" || code == "" || h.GoogleVerifier == nil {
		http.Error(w, "Google sign-in failed", http.StatusBadRequest)
		return
	}
	flow, err := h.getFlow(r.Context(), state)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && flow.UserID != "" {
		http.Error(w, "authorization request is invalid or expired", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	googleToken, err := h.googleOAuthConfig().Exchange(r.Context(), code)
	if err != nil {
		http.Error(w, "Google sign-in failed", http.StatusUnauthorized)
		return
	}
	idToken, ok := googleToken.Extra("id_token").(string)
	if !ok || idToken == "" {
		http.Error(w, "Google sign-in failed", http.StatusUnauthorized)
		return
	}
	claims, err := h.GoogleVerifier.VerifyClaims(r.Context(), idToken)
	if err != nil || !secureStringEqual(claims.Nonce, flow.GoogleNonce) {
		http.Error(w, "Google sign-in failed", http.StatusUnauthorized)
		return
	}
	var userID uuid.UUID
	err = h.DB.QueryRow(r.Context(), `
		SELECT user_id FROM user_google_identities WHERE google_sub = $1`, claims.Subject,
	).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "This Google account is not linked to a NutriGrid profile. Link it in the NutriGrid app first.", http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	consentToken, err := newOpaqueToken(32)
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	csrf, err := newOpaqueToken(32)
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	command, err := h.DB.Exec(r.Context(), `
		UPDATE mcp_oauth_flows
		   SET user_id = $2, consent_hash = $3, csrf_hash = $4
		 WHERE state_hash = $1 AND user_id IS NULL AND expires_at > now()`,
		hashOpaque(state), userID, hashOpaque(consentToken), hashOpaque(csrf))
	if err != nil || command.RowsAffected() != 1 {
		http.Error(w, "authorization request is invalid or expired", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	secureCookie := strings.HasPrefix(h.Issuer, "https://")
	http.SetCookie(w, &http.Cookie{
		Name: "mcp_consent", Value: consentToken, Path: "/oauth/consent", HttpOnly: true,
		Secure: secureCookie, SameSite: http.SameSiteLaxMode, MaxAge: int(mcpFlowLifetime.Seconds()),
	})
	setConsentSecurityHeaders(w, flow.RedirectURI)
	client, err := h.getClient(r.Context(), flow.ClientID)
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := consentPage.Execute(w, map[string]any{"ClientName": client.ClientName, "Scopes": flow.Scopes, "CSRF": csrf}); err != nil {
		return
	}
}

func (h *MCPAuthHandler) consent(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil || !singleValues(r.Form, "csrf", "action") {
		http.Error(w, "invalid consent request", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie("mcp_consent")
	if err != nil || cookie.Value == "" {
		http.Error(w, "consent session expired", http.StatusBadRequest)
		return
	}
	if r.Form.Get("action") != "allow" && r.Form.Get("action") != "deny" {
		http.Error(w, "invalid consent request", http.StatusBadRequest)
		return
	}

	tx, err := h.DB.Begin(r.Context())
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(r.Context())

	var flow mcpOAuthFlow
	err = tx.QueryRow(r.Context(), `
		SELECT state_hash, client_id, redirect_uri, client_state, code_challenge, scopes, resource, user_id::text
		  FROM mcp_oauth_flows
		 WHERE consent_hash = $1 AND csrf_hash = $2 AND user_id IS NOT NULL AND expires_at > now()
		 FOR UPDATE`, hashOpaque(cookie.Value), hashOpaque(r.Form.Get("csrf")),
	).Scan(&flow.StateHash, &flow.ClientID, &flow.RedirectURI, &flow.ClientState, &flow.CodeChallenge, &flow.Scopes, &flow.Resource, &flow.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "consent session expired", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM mcp_oauth_flows WHERE state_hash = $1`, flow.StateHash); err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}

	redirectURL, err := url.Parse(flow.RedirectURI)
	if err != nil {
		http.Error(w, "invalid registered redirect URI", http.StatusInternalServerError)
		return
	}
	query := redirectURL.Query()
	query.Set("state", flow.ClientState)
	query.Set("iss", h.Issuer)
	if r.Form.Get("action") == "allow" {
		userID, err := uuid.Parse(flow.UserID)
		if err != nil {
			http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
			return
		}
		code, err := newOpaqueToken(32)
		if err != nil {
			http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
			return
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO mcp_oauth_codes (code_hash, client_id, redirect_uri, user_id, code_challenge, scopes, resource, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			hashOpaque(code), flow.ClientID, flow.RedirectURI, userID, flow.CodeChallenge, flow.Scopes, flow.Resource, h.now().Add(mcpAuthCodeLifetime))
		if err != nil {
			http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
			return
		}
		query.Set("code", code)
	} else {
		query.Set("error", "access_denied")
		query.Set("error_description", "The user denied access")
	}
	redirectURL.RawQuery = query.Encode()
	if err := tx.Commit(r.Context()); err != nil {
		http.Error(w, "authorization temporarily unavailable", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "mcp_consent", Value: "", Path: "/oauth/consent", HttpOnly: true, Secure: strings.HasPrefix(h.Issuer, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, redirectURL.String(), http.StatusFound)
}

func (h *MCPAuthHandler) token(w http.ResponseWriter, r *http.Request) {
	if !isFormRequest(r) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil || !singleValues(r.Form, "grant_type", "client_id", "code", "redirect_uri", "code_verifier", "resource", "refresh_token", "scope") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var response mcpTokenResponse
	var err error
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		response, err = h.exchangeAuthorizationCode(r.Context(), r.Form)
	case "refresh_token":
		response, err = h.exchangeRefreshToken(r.Context(), r.Form)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, errMCPInvalidClient):
			writeOAuthError(w, http.StatusUnauthorized, "invalid_client")
		case errors.Is(err, errMCPInvalidGrant):
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant")
		default:
			writeOAuthError(w, http.StatusInternalServerError, "server_error")
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, response)
}

func (h *MCPAuthHandler) exchangeAuthorizationCode(ctx context.Context, form url.Values) (mcpTokenResponse, error) {
	clientID := form.Get("client_id")
	client, err := h.getClient(ctx, clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return mcpTokenResponse{}, errMCPInvalidClient
	}
	if err != nil {
		return mcpTokenResponse{}, err
	}
	if !slices.Contains(client.GrantTypes, "authorization_code") {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	redirectURI := form.Get("redirect_uri")
	if form.Get("code") == "" || form.Get("resource") != h.Resource || !matchesRegisteredRedirect(client.RedirectURIs, redirectURI) || !validCodeVerifier(form.Get("code_verifier")) {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}

	tx, err := h.DB.Begin(ctx)
	if err != nil {
		return mcpTokenResponse{}, err
	}
	defer tx.Rollback(ctx)

	var userID uuid.UUID
	var storedRedirect, challenge, resource string
	var scopes []string
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT user_id, redirect_uri, code_challenge, scopes, resource, expires_at
		  FROM mcp_oauth_codes
		 WHERE code_hash = $1 AND client_id = $2 AND consumed_at IS NULL
		 FOR UPDATE`, hashOpaque(form.Get("code")), clientID,
	).Scan(&userID, &storedRedirect, &challenge, &scopes, &resource, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!expiresAt.After(h.now()) || storedRedirect != redirectURI || resource != h.Resource || !verifyPKCE(challenge, form.Get("code_verifier"))) {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	if err != nil {
		return mcpTokenResponse{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE mcp_oauth_codes SET consumed_at = now() WHERE code_hash = $1 AND consumed_at IS NULL`, hashOpaque(form.Get("code"))); err != nil {
		return mcpTokenResponse{}, err
	}
	response, err := h.createTokenFamily(ctx, tx, userID, clientID, scopes, resource)
	if err != nil {
		return mcpTokenResponse{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return mcpTokenResponse{}, err
	}
	return response, nil
}

func (h *MCPAuthHandler) exchangeRefreshToken(ctx context.Context, form url.Values) (mcpTokenResponse, error) {
	clientID := form.Get("client_id")
	client, err := h.getClient(ctx, clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return mcpTokenResponse{}, errMCPInvalidClient
	}
	if err != nil {
		return mcpTokenResponse{}, err
	}
	if !slices.Contains(client.GrantTypes, "refresh_token") {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	if form.Get("refresh_token") == "" || form.Get("resource") != h.Resource {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}

	tx, err := h.DB.Begin(ctx)
	if err != nil {
		return mcpTokenResponse{}, err
	}
	defer tx.Rollback(ctx)

	var familyID, userID uuid.UUID
	var storedClientID, resource string
	var scopes []string
	var expiresAt time.Time
	var usedAt *time.Time
	var revokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT f.id, f.user_id, f.client_id, f.scopes, f.resource, rt.expires_at, rt.used_at, f.revoked_at
		  FROM mcp_refresh_tokens rt
		  JOIN mcp_token_families f ON f.id = rt.family_id
		 WHERE rt.token_hash = $1
		 FOR UPDATE OF rt, f`, hashOpaque(form.Get("refresh_token")),
	).Scan(&familyID, &userID, &storedClientID, &scopes, &resource, &expiresAt, &usedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (storedClientID != clientID || resource != h.Resource) {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	if err != nil {
		return mcpTokenResponse{}, err
	}
	if usedAt != nil {
		if _, err := tx.Exec(ctx, `UPDATE mcp_token_families SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, familyID); err != nil {
			return mcpTokenResponse{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return mcpTokenResponse{}, err
		}
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	if revokedAt != nil || !expiresAt.After(h.now()) || !slices.Contains(scopes, mcpScopeOffline) {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	requestedScope := strings.Fields(form.Get("scope"))
	if len(requestedScope) > 0 && !sameScopes(requestedScope, scopes) {
		return mcpTokenResponse{}, errMCPInvalidGrant
	}
	if _, err := tx.Exec(ctx, `UPDATE mcp_refresh_tokens SET used_at = now() WHERE token_hash = $1 AND used_at IS NULL`, hashOpaque(form.Get("refresh_token"))); err != nil {
		return mcpTokenResponse{}, err
	}
	refreshToken, err := newOpaqueToken(32)
	if err != nil {
		return mcpTokenResponse{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mcp_refresh_tokens (token_hash, family_id, expires_at) VALUES ($1,$2,$3)`, hashOpaque(refreshToken), familyID, h.now().Add(mcpRefreshTokenLifetime)); err != nil {
		return mcpTokenResponse{}, err
	}
	accessToken, jti, expiry, err := h.issueAccessToken(userID, clientID, scopes, resource, familyID)
	if err != nil {
		return mcpTokenResponse{}, err
	}
	_ = jti
	if err := tx.Commit(ctx); err != nil {
		return mcpTokenResponse{}, err
	}
	return mcpTokenResponse{AccessToken: accessToken, TokenType: "Bearer", ExpiresIn: int64(expiry.Sub(h.now()).Seconds()), RefreshToken: refreshToken, Scope: strings.Join(scopes, " ")}, nil
}

func (h *MCPAuthHandler) createTokenFamily(ctx context.Context, tx pgx.Tx, userID uuid.UUID, clientID string, scopes []string, resource string) (mcpTokenResponse, error) {
	familyID := uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO mcp_token_families (id, user_id, client_id, scopes, resource) VALUES ($1,$2,$3,$4,$5)`, familyID, userID, clientID, scopes, resource); err != nil {
		return mcpTokenResponse{}, err
	}
	accessToken, _, expiry, err := h.issueAccessToken(userID, clientID, scopes, resource, familyID)
	if err != nil {
		return mcpTokenResponse{}, err
	}
	response := mcpTokenResponse{AccessToken: accessToken, TokenType: "Bearer", ExpiresIn: int64(expiry.Sub(h.now()).Seconds()), Scope: strings.Join(scopes, " ")}
	if slices.Contains(scopes, mcpScopeOffline) {
		refreshToken, err := newOpaqueToken(32)
		if err != nil {
			return mcpTokenResponse{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mcp_refresh_tokens (token_hash, family_id, expires_at) VALUES ($1,$2,$3)`, hashOpaque(refreshToken), familyID, h.now().Add(mcpRefreshTokenLifetime)); err != nil {
			return mcpTokenResponse{}, err
		}
		response.RefreshToken = refreshToken
	}
	return response, nil
}

type mcpTokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
}

func (h *MCPAuthHandler) issueAccessToken(userID uuid.UUID, clientID string, scopes []string, resource string, familyID uuid.UUID) (string, string, time.Time, error) {
	jti, err := newOpaqueToken(24)
	if err != nil {
		return "", "", time.Time{}, err
	}
	now := h.now()
	claims := mcpOAuthClaims{
		Issuer: h.Issuer, Subject: userID.String(), Audience: resource,
		IssuedAt: now.Unix(), Expires: now.Add(mcpAccessTokenLifetime).Unix(),
		JTI: jti, ClientID: clientID, Scope: strings.Join(scopes, " "), FamilyID: familyID.String(),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", "", time.Time{}, err
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	unsigned := header + "." + encodedPayload
	mac := hmac.New(sha256.New, h.SigningKey)
	_, _ = mac.Write([]byte(unsigned))
	token := unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return token, jti, time.Unix(claims.Expires, 0).UTC(), nil
}

func (h *MCPAuthHandler) VerifyToken(ctx context.Context, token string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	claims, err := h.parseAccessToken(token)
	if err != nil {
		return nil, mcpauth.ErrInvalidToken
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return nil, mcpauth.ErrInvalidToken
	}
	familyID, err := uuid.Parse(claims.FamilyID)
	if err != nil {
		return nil, mcpauth.ErrInvalidToken
	}
	var active bool
	err = h.DB.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM mcp_token_families f
			 WHERE f.id = $1 AND f.user_id = $2 AND f.client_id = $3 AND f.resource = $4
			   AND f.revoked_at IS NULL
			   AND NOT EXISTS (SELECT 1 FROM mcp_revoked_access_tokens a WHERE a.jti = $5)
		)`, familyID, userID, claims.ClientID, claims.Audience, claims.JTI).Scan(&active)
	if err != nil {
		return nil, errors.New("token validation unavailable")
	}
	if !active {
		return nil, mcpauth.ErrInvalidToken
	}
	scopes := strings.Fields(claims.Scope)
	return &mcpauth.TokenInfo{
		Scopes: scopes, Expiration: time.Unix(claims.Expires, 0),
		UserID: userID.String() + ":" + familyID.String(),
		Extra:  map[string]any{"nutrigrid_user_id": userID.String(), "client_id": claims.ClientID},
	}, nil
}

func (h *MCPAuthHandler) parseAccessToken(raw string) (mcpOAuthClaims, error) {
	if len(raw) > 8<<10 {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	var header struct {
		Algorithm string `json:"alg"`
		Type      string `json:"typ"`
	}
	if json.Unmarshal(headerJSON, &header) != nil || header.Algorithm != "HS256" || header.Type != "JWT" {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	mac := hmac.New(sha256.New, h.SigningKey)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	var claims mcpOAuthClaims
	if json.Unmarshal(payload, &claims) != nil || claims.Issuer != h.Issuer || claims.Audience != h.Resource || claims.ClientID == "" || claims.JTI == "" || claims.Expires <= h.now().Unix() || claims.IssuedAt > h.now().Add(time.Minute).Unix() {
		return mcpOAuthClaims{}, errors.New("invalid token")
	}
	return claims, nil
}

func (h *MCPAuthHandler) revoke(w http.ResponseWriter, r *http.Request) {
	if !isFormRequest(r) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.ParseForm() != nil || !singleValues(r.Form, "client_id", "token", "token_type_hint") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	clientID := r.Form.Get("client_id")
	client, err := h.getClient(r.Context(), clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	token := r.Form.Get("token")
	if token == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	var familyID uuid.UUID
	err = h.DB.QueryRow(r.Context(), `SELECT family_id FROM mcp_refresh_tokens WHERE token_hash = $1`, hashOpaque(token)).Scan(&familyID)
	if err == nil {
		if _, err := h.DB.Exec(r.Context(), `UPDATE mcp_token_families SET revoked_at = now() WHERE id = $1 AND client_id = $2 AND revoked_at IS NULL`, familyID, client.ClientID); err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error")
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeOAuthError(w, http.StatusInternalServerError, "server_error")
		return
	}
	claims, parseErr := h.parseAccessToken(token)
	if parseErr == nil && claims.ClientID == client.ClientID {
		familyID, _ = uuid.Parse(claims.FamilyID)
		if _, err := h.DB.Exec(r.Context(), `INSERT INTO mcp_revoked_access_tokens (jti, family_id, expires_at) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, claims.JTI, familyID, time.Unix(claims.Expires, 0)); err != nil {
			writeOAuthError(w, http.StatusInternalServerError, "server_error")
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (h *MCPAuthHandler) getClient(ctx context.Context, clientID string) (mcpOAuthClient, error) {
	var client mcpOAuthClient
	var redirectsJSON []byte
	err := h.DB.QueryRow(ctx, `
		SELECT client_id, client_name, redirect_uris, grant_types, registered_scopes
		  FROM mcp_oauth_clients WHERE client_id = $1`, clientID,
	).Scan(&client.ClientID, &client.ClientName, &redirectsJSON, &client.GrantTypes, &client.Scopes)
	if err != nil {
		return mcpOAuthClient{}, err
	}
	if err := json.Unmarshal(redirectsJSON, &client.RedirectURIs); err != nil {
		return mcpOAuthClient{}, err
	}
	return client, nil
}

func (h *MCPAuthHandler) getFlow(ctx context.Context, state string) (mcpOAuthFlow, error) {
	var flow mcpOAuthFlow
	err := h.DB.QueryRow(ctx, `
		SELECT state_hash, client_id, redirect_uri, client_state, code_challenge, scopes, resource, google_nonce, COALESCE(user_id::text, ''), expires_at
		  FROM mcp_oauth_flows WHERE state_hash = $1 AND expires_at > now()`, hashOpaque(state),
	).Scan(&flow.StateHash, &flow.ClientID, &flow.RedirectURI, &flow.ClientState, &flow.CodeChallenge, &flow.Scopes, &flow.Resource, &flow.GoogleNonce, &flow.UserID, &flow.ExpiresAt)
	return flow, err
}

func (h *MCPAuthHandler) googleOAuthConfig() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     h.GoogleClientID,
		ClientSecret: h.GoogleClientSecret,
		RedirectURL:  h.Issuer + "/oauth/google/callback",
		Scopes:       []string{"openid"},
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL: "https://oauth2.googleapis.com/token",
		},
	}
}

func (h *MCPAuthHandler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func newOpaqueToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashOpaque(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func validCodeChallenge(challenge string) bool {
	if len(challenge) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(challenge)
	return err == nil && len(decoded) == sha256.Size
}

func validCodeVerifier(verifier string) bool {
	return pkceVerifierRE.MatchString(verifier)
}

func verifyPKCE(challenge, verifier string) bool {
	if !validCodeChallenge(challenge) || !validCodeVerifier(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return secureStringEqual(challenge, base64.RawURLEncoding.EncodeToString(sum[:]))
}

func secureStringEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return hmac.Equal([]byte(a), []byte(b))
}

func parseScopes(raw string, allowEmpty bool) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		if allowEmpty {
			// pgx encodes a nil slice as SQL NULL, but registered_scopes is NOT NULL.
			return []string{}, nil
		}
		return nil, errors.New("scope required")
	}
	scopes := strings.Fields(raw)
	if len(scopes) == 0 {
		return nil, errors.New("scope required")
	}
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		if !slices.Contains(mcpSupportedScopes, scope) {
			return nil, fmt.Errorf("unsupported scope")
		}
		if _, ok := seen[scope]; ok {
			return nil, errors.New("duplicate scope")
		}
		seen[scope] = struct{}{}
	}
	slices.Sort(scopes)
	return scopes, nil
}

func scopeSubset(scopes, allowed []string) bool {
	for _, scope := range scopes {
		if !slices.Contains(allowed, scope) {
			return false
		}
	}
	return true
}

func sameScopes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	return scopeSubset(a, b) && scopeSubset(b, a)
}

func validateClientRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "*") {
		return errors.New("invalid redirect URI")
	}
	for _, key := range []string{"code", "state", "iss", "error", "error_description"} {
		if u.Query().Has(key) {
			return errors.New("redirect URI contains an OAuth response parameter")
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		if u.Host == "" {
			return errors.New("invalid redirect URI")
		}
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return errors.New("non-loopback HTTP redirect URI")
		}
	case "javascript", "data", "file", "vbscript":
		return errors.New("disallowed redirect URI scheme")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.IsLoopback()
}

func matchesRegisteredRedirect(registered []string, requested string) bool {
	if requested == "" || validateClientRedirectURI(requested) != nil {
		return false
	}
	for _, candidate := range registered {
		if requested == candidate {
			return true
		}
		a, errA := url.Parse(candidate)
		b, errB := url.Parse(requested)
		if errA != nil || errB != nil || a.Scheme != "http" || b.Scheme != "http" || !isLoopbackHost(a.Hostname()) || !isLoopbackHost(b.Hostname()) {
			continue
		}
		if strings.EqualFold(a.Hostname(), b.Hostname()) && a.Path == b.Path && a.RawQuery == b.RawQuery && b.Port() != "" {
			return true
		}
	}
	return false
}

func singleValues(values url.Values, keys ...string) bool {
	for _, key := range keys {
		if len(values[key]) > 1 {
			return false
		}
	}
	return true
}

func isJSONRequest(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "application/json"
}

func isFormRequest(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "application/x-www-form-urlencoded"
}

func writeOAuthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, map[string]string{"error": code})
}

func setConsentSecurityHeaders(w http.ResponseWriter, redirectURI string) {
	// Chromium checks form-action again on the redirect after POST /oauth/consent.
	// Only allow the registered ChatGPT callback for this flow, never arbitrary DCR input.
	formAction := "'self'"
	if chatGPTCallbackRE.MatchString(redirectURI) {
		formAction += " " + redirectURI
	}
	// Keep the same-origin form POST verifiable without forwarding Google's query
	// parameters. A no-referrer document would send Origin: null on this POST.
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action "+formAction+"; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
}
