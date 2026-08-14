package gemini

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/genai"
)

// scriptedResult is one step of a fake generateFn's canned behavior, used to
// drive Client.generateJSON's retry/fallback loop without a network call.
type scriptedResult struct {
	err  error
	resp *genai.GenerateContentResponse // used when err == nil and text == ""
	text string                         // convenience: wrapped into a one-part text response
}

// scriptedGenerate builds a generateFn that returns one scriptedResult per
// call, in order, and records the model name it was called with each time.
// Calling it more times than the script provides fails the test immediately
// — that would mean generateJSON tried more models than the test expected.
func scriptedGenerate(t *testing.T, script []scriptedResult) (generateFn, *[]string) {
	t.Helper()
	calls := 0
	called := []string{}
	fn := func(_ context.Context, model string, _ []*genai.Content, _ *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
		called = append(called, model)
		if calls >= len(script) {
			t.Fatalf("generate called a %d(th) time (model %q), but the script only has %d step(s); models tried so far: %v",
				calls+1, model, len(script), called)
		}
		step := script[calls]
		calls++
		if step.err != nil {
			return nil, step.err
		}
		if step.resp != nil {
			return step.resp, nil
		}
		return textResponse(step.text), nil
	}
	return fn, &called
}

// textResponse builds the minimal GenerateContentResponse shape whose
// Text() returns text — the same shape a real API response takes with one
// text part in the first candidate.
func textResponse(text string) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{
		Candidates: []*genai.Candidate{
			{
				Content: &genai.Content{
					Parts: []*genai.Part{genai.NewPartFromText(text)},
				},
			},
		},
	}
}

// testClient builds a Client wired to a scripted fake generateFn — no
// genai.Client, no network — with a generous timeout so the retry loop's
// own logic, not the clock, decides how each test behaves.
func testClient(t *testing.T, chain []string, script []scriptedResult) (*Client, *[]string) {
	t.Helper()
	fn, calls := scriptedGenerate(t, script)
	return &Client{models: chain, timeout: 5 * time.Second, generate: fn}, calls
}

func testSchema(t *testing.T) *genai.Schema {
	t.Helper()
	schema, err := toSchema(map[string]any{"type": "object"})
	if err != nil {
		t.Fatalf("toSchema: %v", err)
	}
	return schema
}

func TestNew_RequiresAtLeastOneModel(t *testing.T) {
	_, err := New(context.Background(), "key", nil, time.Second)
	if err == nil {
		t.Fatal("New() with an empty model list: error = nil, want non-nil")
	}
}

func TestGenerateJSON_PrimarySucceeds(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite", "gemini-3.6-flash"}
	c, calls := testClient(t, chain, []scriptedResult{
		{text: `{"ok":true}`},
	})

	got, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err != nil {
		t.Fatalf("generateJSON() error = %v, want nil", err)
	}
	if string(got) != `{"ok":true}` {
		t.Errorf("generateJSON() = %q, want %q", got, `{"ok":true}`)
	}
	if want := chain[:1]; !slices.Equal(*calls, want) {
		t.Errorf("models called = %v, want %v — a working primary must not touch the fallback chain", *calls, want)
	}
}

func TestGenerateJSON_FallsBackOnQuotaThenSucceeds(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite", "gemini-3.6-flash"}
	c, calls := testClient(t, chain, []scriptedResult{
		{err: genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED", Message: "quota exceeded"}},
		{text: `{"ok":true}`},
	})

	got, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err != nil {
		t.Fatalf("generateJSON() error = %v, want nil (429 should fall back transparently)", err)
	}
	if string(got) != `{"ok":true}` {
		t.Errorf("generateJSON() = %q, want %q", got, `{"ok":true}`)
	}
	if want := chain[:2]; !slices.Equal(*calls, want) {
		t.Errorf("models called = %v, want %v", *calls, want)
	}
}

func TestGenerateJSON_FallsBackOnOverloadThenSucceeds(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite"}
	c, calls := testClient(t, chain, []scriptedResult{
		{err: genai.APIError{Code: 503, Status: "UNAVAILABLE", Message: "model overloaded"}},
		{text: `{"ok":true}`},
	})

	got, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err != nil {
		t.Fatalf("generateJSON() error = %v, want nil (503 should fall back transparently)", err)
	}
	if string(got) != `{"ok":true}` {
		t.Errorf("generateJSON() = %q, want %q", got, `{"ok":true}`)
	}
	if want := chain; !slices.Equal(*calls, want) {
		t.Errorf("models called = %v, want %v", *calls, want)
	}
}

// TestGenerateJSON_FallsBackThrough429Then503ThenSucceeds is the exact
// sequence called out in the feature spec: quota on the primary, overload
// on the first fallback, success on the second fallback.
func TestGenerateJSON_FallsBackThrough429Then503ThenSucceeds(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite", "gemini-3.6-flash", "gemini-3.7-flash"}
	c, calls := testClient(t, chain, []scriptedResult{
		{err: genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED"}},
		{err: genai.APIError{Code: 503, Status: "UNAVAILABLE"}},
		{text: `{"ok":true}`},
	})

	got, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err != nil {
		t.Fatalf("generateJSON() error = %v, want nil", err)
	}
	if string(got) != `{"ok":true}` {
		t.Errorf("generateJSON() = %q, want %q", got, `{"ok":true}`)
	}
	if want := chain[:3]; !slices.Equal(*calls, want) {
		t.Errorf("models called = %v, want %v", *calls, want)
	}
}

func TestGenerateJSON_NonRetryableErrorSkipsFallback(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"auth error", genai.APIError{Code: 401, Status: "UNAUTHENTICATED", Message: "bad key"}},
		{"bad request", genai.APIError{Code: 400, Status: "INVALID_ARGUMENT", Message: "bad schema"}},
		{"plain network error", errors.New("dial tcp: connection refused")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite", "gemini-3.6-flash"}
			c, calls := testClient(t, chain, []scriptedResult{
				{err: tt.err},
			})

			_, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
			if err == nil {
				t.Fatal("generateJSON() error = nil, want non-nil")
			}
			if want := chain[:1]; !slices.Equal(*calls, want) {
				t.Errorf("models called = %v, want %v — a non-retryable error must not trigger fallback", *calls, want)
			}
		})
	}
}

func TestGenerateJSON_AllModelsExhausted(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite"}
	c, calls := testClient(t, chain, []scriptedResult{
		{err: genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED"}},
		{err: genai.APIError{Code: 503, Status: "UNAVAILABLE", Message: "overloaded again"}},
	})

	_, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err == nil {
		t.Fatal("generateJSON() error = nil, want non-nil when every model in the chain fails")
	}
	if !strings.Contains(err.Error(), "exhausted") {
		t.Errorf("generateJSON() error = %q, want it to say the chain was exhausted", err)
	}
	if !strings.Contains(err.Error(), "overloaded again") {
		t.Errorf("generateJSON() error = %q, want it to wrap the last model's error", err)
	}
	if !slices.Equal(*calls, chain) {
		t.Errorf("models called = %v, want all of %v tried", *calls, chain)
	}
}

func TestGenerateJSON_BlockedResponseNotRetried(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite"}
	c, calls := testClient(t, chain, []scriptedResult{
		{resp: &genai.GenerateContentResponse{
			PromptFeedback: &genai.GenerateContentResponsePromptFeedback{BlockReason: genai.BlockedReasonSafety},
		}},
	})

	_, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err == nil {
		t.Fatal("generateJSON() error = nil, want non-nil for a blocked prompt")
	}
	if want := chain[:1]; !slices.Equal(*calls, want) {
		t.Errorf("models called = %v, want %v — a safety block is not a 429/503 and must not fall back", *calls, want)
	}
}

func TestGenerateJSON_EmptyResponseNotRetried(t *testing.T) {
	chain := []string{"gemini-3.5-flash", "gemini-3.5-flash-lite"}
	c, calls := testClient(t, chain, []scriptedResult{
		{text: ""},
	})

	_, err := c.generateJSON(context.Background(), "", testSchema(t), genai.Text("hi"))
	if err == nil {
		t.Fatal("generateJSON() error = nil, want non-nil for an empty model response")
	}
	if want := chain[:1]; !slices.Equal(*calls, want) {
		t.Errorf("models called = %v, want %v — an empty response is not a 429/503 and must not fall back", *calls, want)
	}
}

func TestRetryableGeminiError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"typed 429 by code", genai.APIError{Code: 429, Status: ""}, true},
		{"typed 429 by status", genai.APIError{Code: 0, Status: "RESOURCE_EXHAUSTED"}, true},
		{"typed 503 by code", genai.APIError{Code: 503, Status: ""}, true},
		{"typed 503 by status", genai.APIError{Code: 0, Status: "UNAVAILABLE"}, true},
		{"typed 401 not retryable", genai.APIError{Code: 401, Status: "UNAUTHENTICATED"}, false},
		{"typed 400 not retryable", genai.APIError{Code: 400, Status: "INVALID_ARGUMENT"}, false},
		{
			"typed 429 still detected through fmt.Errorf wrapping",
			fmt.Errorf("gemini call: %w", genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED"}),
			true,
		},
		{"message-text fallback for 429", errors.New("Error 429, Message: quota, Status: RESOURCE_EXHAUSTED, Details: []"), true},
		{"message-text fallback for 503", errors.New("Error 503, Message: busy, Status: UNAVAILABLE, Details: []"), true},
		{"unrelated plain error", errors.New("dial tcp: connection refused"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := retryableGeminiError(tt.err)
			if got != tt.want {
				t.Errorf("retryableGeminiError(%v) = %v (reason %q), want %v", tt.err, got, reason, tt.want)
			}
			if got && reason == "" {
				t.Errorf("retryableGeminiError(%v) returned retryable=true with an empty reason", tt.err)
			}
		})
	}
}
