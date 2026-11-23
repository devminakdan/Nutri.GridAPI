package config

import (
	"strings"
	"testing"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://example/db")
	t.Setenv("TOKEN_SIGNING_KEY", strings.Repeat("k", 32))
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "google-web-client-id")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "")
	t.Setenv("MCP_PUBLIC_BASE_URL", "")
	t.Setenv("MCP_TOKEN_SIGNING_KEY", "")
	t.Setenv("MCP_ALLOWED_ORIGINS", "")
}

func TestLoad_MinimalConfig(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want default 8080", cfg.Port)
	}
	if cfg.GoogleOAuthClientID != "google-web-client-id" {
		t.Errorf("GoogleOAuthClientID = %q, want configured client ID", cfg.GoogleOAuthClientID)
	}
}

func TestLoad_GoogleOAuthClientIDIsOptional(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil when Google account linking is disabled", err)
	}
	if cfg.GoogleOAuthClientID != "" {
		t.Errorf("GoogleOAuthClientID = %q, want empty", cfg.GoogleOAuthClientID)
	}
}

func TestLoad_MCPConfigRequiresGoogleOAuthAndSigningKey(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("MCP_PUBLIC_BASE_URL", "https://api.example.test")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "google-client-secret")
	t.Setenv("MCP_TOKEN_SIGNING_KEY", strings.Repeat("m", 32))
	t.Setenv("MCP_ALLOWED_ORIGINS", "https://client.example.test")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if cfg.MCPPublicBaseURL != "https://api.example.test" || len(cfg.MCPAllowedOrigins) != 1 {
		t.Fatalf("MCP config = %+v, want configured base URL and one allowed origin", cfg)
	}

	t.Setenv("MCP_TOKEN_SIGNING_KEY", "short")
	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want short MCP_TOKEN_SIGNING_KEY error")
	}
}

func TestLoad_RejectsMCPWithoutCompleteOAuthConfig(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("MCP_PUBLIC_BASE_URL", "https://api.example.test")
	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want incomplete MCP config error")
	}
}

func TestLoad_RequiresDatabaseAndSigningKey(t *testing.T) {
	t.Run("database", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("DATABASE_URL", "")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want missing DATABASE_URL error")
		}
	})

	t.Run("signing key", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("TOKEN_SIGNING_KEY", "short")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want short TOKEN_SIGNING_KEY error")
		}
	})
}
