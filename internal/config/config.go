package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

type Config struct {
	Port                    string
	DatabaseURL             string
	TokenSigningKey         []byte
	GoogleOAuthClientID     string
	GoogleOAuthClientSecret string
	MCPPublicBaseURL        string
	MCPTokenSigningKey      []byte
	MCPAllowedOrigins       []string
}

func Load() (*Config, error) {
	c := &Config{
		Port:                    getEnv("PORT", "8080"),
		DatabaseURL:             os.Getenv("DATABASE_URL"),
		TokenSigningKey:         []byte(os.Getenv("TOKEN_SIGNING_KEY")),
		GoogleOAuthClientID:     os.Getenv("GOOGLE_OAUTH_CLIENT_ID"),
		GoogleOAuthClientSecret: os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET"),
		MCPPublicBaseURL:        strings.TrimRight(strings.TrimSpace(os.Getenv("MCP_PUBLIC_BASE_URL")), "/"),
		MCPTokenSigningKey:      []byte(os.Getenv("MCP_TOKEN_SIGNING_KEY")),
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	// TOKEN_SIGNING_KEY backs every bearer token for sync/profile routes. It
	// stays required so the auth surface can't be silently disabled by
	// dropping an env var.
	if len(c.TokenSigningKey) < 32 {
		return nil, fmt.Errorf("TOKEN_SIGNING_KEY must be at least 32 bytes")
	}

	mcpConfigured := c.MCPPublicBaseURL != "" || c.GoogleOAuthClientSecret != "" || len(c.MCPTokenSigningKey) > 0
	if mcpConfigured {
		if c.MCPPublicBaseURL == "" || c.GoogleOAuthClientID == "" || c.GoogleOAuthClientSecret == "" || len(c.MCPTokenSigningKey) < 32 {
			return nil, fmt.Errorf("MCP requires MCP_PUBLIC_BASE_URL, GOOGLE_OAUTH_CLIENT_ID, GOOGLE_OAUTH_CLIENT_SECRET and a 32+ byte MCP_TOKEN_SIGNING_KEY")
		}
		if err := validateMCPBaseURL(c.MCPPublicBaseURL); err != nil {
			return nil, err
		}
	}

	var err error
	c.MCPAllowedOrigins, err = parseMCPAllowedOrigins(os.Getenv("MCP_ALLOWED_ORIGINS"))
	if err != nil {
		return nil, err
	}
	return c, nil
}

func validateMCPBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("MCP_PUBLIC_BASE_URL must be an absolute origin URL without path, query or fragment")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return fmt.Errorf("MCP_PUBLIC_BASE_URL must use HTTPS outside localhost")
	}
	return nil
}

func parseMCPAllowedOrigins(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	origins := strings.Split(raw, ",")
	for i, origin := range origins {
		origin = strings.TrimSpace(origin)
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("MCP_ALLOWED_ORIGINS contains an invalid origin")
		}
		if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
			return nil, fmt.Errorf("MCP_ALLOWED_ORIGINS must use HTTPS outside localhost")
		}
		origins[i] = canonicalOrigin(u)
	}
	return origins, nil
}

func canonicalOrigin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	return scheme + "://" + host
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.IsLoopback()
}

func getEnv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
