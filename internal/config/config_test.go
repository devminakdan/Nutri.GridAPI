package config

import (
	"strings"
	"testing"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://example/db")
	t.Setenv("TOKEN_SIGNING_KEY", strings.Repeat("k", 32))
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
