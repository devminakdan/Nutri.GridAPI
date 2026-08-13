package config

import (
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	Port             string
	DatabaseURL      string
	GeminiAPIKey     string
	GeminiModel      string
	TokenSigningKey  []byte
	RecognizeTimeout int // seconds
	PlanTimeout      int // seconds — full generation budget per plan job
}

func Load() (*Config, error) {
	c := &Config{
		Port:             getEnv("PORT", "8080"),
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		GeminiAPIKey:     os.Getenv("GEMINI_API_KEY"),
		GeminiModel:      getEnv("GEMINI_MODEL", "gemini-3.5-flash"),
		TokenSigningKey:  []byte(os.Getenv("TOKEN_SIGNING_KEY")),
		RecognizeTimeout: getEnvInt("RECOGNIZE_TIMEOUT_SEC", 60),
		PlanTimeout:      getEnvInt("PLAN_TIMEOUT_SEC", 180),
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	if c.GeminiAPIKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY is required")
	}
	// TOKEN_SIGNING_KEY is only used by the deferred sync/profile routes.
	// It stays required so that the auth surface can't be silently disabled
	// by dropping an env var; when we split deployments we can gate this.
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

func getEnvInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
