package config

import (
	"slices"
	"strings"
	"testing"
)

func TestGetEnvList(t *testing.T) {
	def := []string{"a", "b", "c"}
	tests := []struct {
		name string
		val  string // "" means: leave the env var unset (getEnvList treats unset and "" the same)
		want []string
	}{
		{"unset falls back to default", "", def},
		{"single value", "gemini-3.5-flash-lite", []string{"gemini-3.5-flash-lite"}},
		{"comma separated", "one,two,three", []string{"one", "two", "three"}},
		{"whitespace around entries trimmed", " one , two ,three ", []string{"one", "two", "three"}},
		{"empty entries dropped", "one,,two,", []string{"one", "two"}},
		{"only commas and spaces falls back to default", " , , ", def},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TEST_GEMINI_ENV_LIST", tt.val)
			got := getEnvList("TEST_GEMINI_ENV_LIST", def)
			if !slices.Equal(got, tt.want) {
				t.Errorf("getEnvList() = %v, want %v", got, tt.want)
			}
		})
	}
}

// setRequiredEnv sets exactly the env vars Load() requires to succeed, plus
// GEMINI_MODEL, GEMINI_FALLBACK_MODELS and GEMINI_TIMEOUT_SEC cleared to "" so ambient
// environment variables in the test runner's shell can't leak into the
// assertions below.
func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://example/db")
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("TOKEN_SIGNING_KEY", strings.Repeat("k", 32))
	t.Setenv("AI_SHARED_SECRET", "test-shared-secret")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("GEMINI_FALLBACK_MODELS", "")
	t.Setenv("GEMINI_TIMEOUT_SEC", "")
}

func TestLoad_DefaultGeminiModelChain(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.GeminiModel != "gemini-3.5-flash" {
		t.Errorf("GeminiModel = %q, want %q (default primary)", cfg.GeminiModel, "gemini-3.5-flash")
	}
	if cfg.GeminiTimeout != 60 {
		t.Errorf("GeminiTimeout = %d, want 60 seconds", cfg.GeminiTimeout)
	}
	want := []string{"gemini-3.5-flash-lite", "gemini-3.6-flash", "gemini-3.7-flash"}
	if !slices.Equal(cfg.GeminiFallbackModels, want) {
		t.Errorf("GeminiFallbackModels = %v, want %v (confirmed chain from the feature spec)", cfg.GeminiFallbackModels, want)
	}
}

func TestLoad_CustomGeminiFallbackModels(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("GEMINI_FALLBACK_MODELS", "model-a, model-b")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	want := []string{"model-a", "model-b"}
	if !slices.Equal(cfg.GeminiFallbackModels, want) {
		t.Errorf("GeminiFallbackModels = %v, want %v", cfg.GeminiFallbackModels, want)
	}
}
