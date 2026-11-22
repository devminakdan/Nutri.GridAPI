package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port         string
	DatabaseURL  string
	GeminiAPIKey string
	GeminiModel  string
	// GeminiFallbackModels is tried, in order, after GeminiModel when a
	// call to it returns 429 (quota exhausted) or 503 (overloaded) — see
	// internal/gemini.Client.generateJSON. Defaults to the chain confirmed
	// against this project's real, dashboard-checked per-model daily
	// quotas (RPD): gemini-3.5-flash-lite (500), gemini-3.6-flash (20),
	// gemini-3.7-flash (20) — roughly 540 fallback requests/day on top of
	// GeminiModel's own 20.
	GeminiFallbackModels []string
	TokenSigningKey      []byte
	RecognizeTimeout     int // seconds
	PlanTimeout          int // seconds — full generation budget per plan job
	// AISharedSecret gates the AI-track routes (/v1/plan/*, /v1/recognize/*,
	// /v1/meal/analyze, /v1/workout/analyze) via internal/auth.RequireSharedSecret.
	// Those routes carry no user identity (single-tenant AI, see README), so
	// a bearer token doesn't fit — this is a single shared X-Api-Key value
	// instead, just enough to stop a stranger who finds the URL from
	// spending Gemini quota.
	AISharedSecret string
}

// defaultGeminiFallbackModels is used when GEMINI_FALLBACK_MODELS is unset
// or empty. Order and membership were confirmed by the project owner
// against real per-model quotas on their GCP project — don't reorder or
// substitute models here without the same kind of confirmation.
var defaultGeminiFallbackModels = []string{
	"gemini-3.5-flash-lite",
	"gemini-3.6-flash",
	"gemini-3.7-flash",
}

func Load() (*Config, error) {
	c := &Config{
		Port:                 getEnv("PORT", "8080"),
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		GeminiAPIKey:         os.Getenv("GEMINI_API_KEY"),
		GeminiModel:          getEnv("GEMINI_MODEL", "gemini-3.5-flash"),
		GeminiFallbackModels: getEnvList("GEMINI_FALLBACK_MODELS", defaultGeminiFallbackModels),
		TokenSigningKey:      []byte(os.Getenv("TOKEN_SIGNING_KEY")),
		RecognizeTimeout:     getEnvInt("RECOGNIZE_TIMEOUT_SEC", 60),
		PlanTimeout:          getEnvInt("PLAN_TIMEOUT_SEC", 180),
		AISharedSecret:       os.Getenv("AI_SHARED_SECRET"),
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	if c.GeminiAPIKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY is required")
	}
	// TOKEN_SIGNING_KEY backs every bearer token for sync/profile routes. It
	// stays required so the auth surface can't be silently disabled by
	// dropping an env var.
	if len(c.TokenSigningKey) < 32 {
		return nil, fmt.Errorf("TOKEN_SIGNING_KEY must be at least 32 bytes")
	}
	if c.AISharedSecret == "" {
		return nil, fmt.Errorf("AI_SHARED_SECRET is required")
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

// getEnvList reads k as a comma-separated list, trimming whitespace around
// each entry and dropping empty ones (so a stray trailing comma doesn't
// produce a blank model name). Falls back to def when k is unset or ends up
// empty after trimming.
func getEnvList(k string, def []string) []string {
	v := os.Getenv(k)
	if v == "" {
		return def
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return def
	}
	return out
}
