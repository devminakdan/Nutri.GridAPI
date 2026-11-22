package config

import (
	"fmt"
	"os"
)

type Config struct {
	Port            string
	DatabaseURL     string
	TokenSigningKey []byte
}

func Load() (*Config, error) {
	c := &Config{
		Port:            getEnv("PORT", "8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		TokenSigningKey: []byte(os.Getenv("TOKEN_SIGNING_KEY")),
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
	return c, nil
}

func getEnv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
