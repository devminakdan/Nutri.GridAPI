// Package gemini wraps google.golang.org/genai for the two request shapes
// the app needs: photo → structured JSON, and text prompt → structured
// JSON. Schemas are plain OpenAPI objects (see internal/plan for the plan
// schema).
package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"google.golang.org/genai"

	"github.com/danilminakov/nutrigrid-server/internal/mealanalysis"
	"github.com/danilminakov/nutrigrid-server/internal/models"
	"github.com/danilminakov/nutrigrid-server/internal/plan"
	"github.com/danilminakov/nutrigrid-server/internal/workoutanalysis"
)

// generateFn issues one GenerateContent call against exactly one model. It
// exists as a seam: New wires it to the real genai SDK, tests wire it to a
// fake that returns a scripted sequence of errors/successes, so the
// retry/fallback loop in generateJSON can be exercised without a network
// call. Signature matches genai.Models.GenerateContent exactly, so a real
// *genai.Client can be plugged in with a plain method value.
type generateFn func(
	ctx context.Context,
	model string,
	contents []*genai.Content,
	config *genai.GenerateContentConfig,
) (*genai.GenerateContentResponse, error)

type Client struct {
	gc *genai.Client

	// models is the ordered chain generateJSON tries within a single call:
	// index 0 is the primary model (config's GEMINI_MODEL), the rest are
	// the GEMINI_FALLBACK_MODELS chain. Always has at least one entry.
	models []string

	// timeout is the *total* budget for one generateJSON call, shared
	// across every model attempt in the chain — not reset per attempt. See
	// the comment on generateJSON for why.
	timeout time.Duration

	generate generateFn
}

// New opens the underlying HTTP-based genai client once; unlike the old
// generative-ai-go SDK it holds no connection to close, so a single Client
// is reused across requests.
//
// models is the fallback chain in try-order; models[0] is the primary model
// (config's GEMINI_MODEL). At least one model is required.
func New(ctx context.Context, apiKey string, models []string, timeout time.Duration) (*Client, error) {
	if len(models) == 0 {
		return nil, fmt.Errorf("gemini client: at least one model is required")
	}
	gc, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("gemini client: %w", err)
	}
	return &Client{gc: gc, models: models, timeout: timeout, generate: gc.Models.GenerateContent}, nil
}

// Plan generates a WeekPlan from a Request using structured output.
func (c *Client) Plan(ctx context.Context, req plan.Request) (plan.WeekPlan, error) {
	schema, err := toSchema(plan.ResponseSchema())
	if err != nil {
		return plan.WeekPlan{}, fmt.Errorf("plan schema: %w", err)
	}

	body, err := c.generateJSON(ctx, plan.SystemPrompt(), schema, genai.Text(plan.BuildUserPrompt(req)))
	if err != nil {
		return plan.WeekPlan{}, err
	}
	var out plan.WeekPlan
	if err := json.Unmarshal(body, &out); err != nil {
		return plan.WeekPlan{}, fmt.Errorf("decode plan: %w", err)
	}
	return out, nil
}

// RecognizeDish returns items visible on a plate.
func (c *Client) RecognizeDish(ctx context.Context, jpeg []byte) (models.RecognizedDish, error) {
	schema, err := toSchema(dishSchema())
	if err != nil {
		return models.RecognizedDish{}, err
	}
	body, err := c.generateJSON(ctx, "", schema, imageContent(jpeg, dishPrompt))
	if err != nil {
		return models.RecognizedDish{}, err
	}
	var out models.RecognizedDish
	if err := json.Unmarshal(body, &out); err != nil {
		return models.RecognizedDish{}, fmt.Errorf("decode dish: %w", err)
	}
	return out, nil
}

// RecognizeLabel reads a nutrition table from a package photo.
func (c *Client) RecognizeLabel(ctx context.Context, jpeg []byte) (models.RecognizedLabel, error) {
	schema, err := toSchema(labelSchema())
	if err != nil {
		return models.RecognizedLabel{}, err
	}
	body, err := c.generateJSON(ctx, "", schema, imageContent(jpeg, labelPrompt))
	if err != nil {
		return models.RecognizedLabel{}, err
	}
	var out models.RecognizedLabel
	if err := json.Unmarshal(body, &out); err != nil {
		return models.RecognizedLabel{}, fmt.Errorf("decode label: %w", err)
	}
	return out, nil
}

// AnalyzeMeal returns a short comment on an already-computed meal — the
// model comments on the numbers the client already sent, it does not
// recompute them. The caller (handlers.AnalyzeHandler) is responsible for
// clamping the result to mealanalysis.CommentMaxLen before it reaches the
// client; this method returns whatever the model produced.
func (c *Client) AnalyzeMeal(ctx context.Context, req mealanalysis.Request) (string, error) {
	schema, err := toSchema(mealanalysis.ResponseSchema())
	if err != nil {
		return "", fmt.Errorf("meal analysis schema: %w", err)
	}
	body, err := c.generateJSON(
		ctx, mealanalysis.SystemPrompt(), schema, genai.Text(mealanalysis.BuildUserPrompt(req)),
	)
	if err != nil {
		return "", err
	}
	var out mealanalysis.Response
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("decode meal analysis: %w", err)
	}
	return out.Comment, nil
}

// AnalyzeWorkout returns a verdict plus up to three notes for a finished
// workout, given each exercise's sets today and its recent history. The
// caller is responsible for clamping the result via workoutanalysis.Clamp.
func (c *Client) AnalyzeWorkout(ctx context.Context, req workoutanalysis.Request) (workoutanalysis.Response, error) {
	schema, err := toSchema(workoutanalysis.ResponseSchema())
	if err != nil {
		return workoutanalysis.Response{}, fmt.Errorf("workout analysis schema: %w", err)
	}
	body, err := c.generateJSON(
		ctx, workoutanalysis.SystemPrompt(), schema, genai.Text(workoutanalysis.BuildUserPrompt(req)),
	)
	if err != nil {
		return workoutanalysis.Response{}, err
	}
	var out workoutanalysis.Response
	if err := json.Unmarshal(body, &out); err != nil {
		return workoutanalysis.Response{}, fmt.Errorf("decode workout analysis: %w", err)
	}
	return out, nil
}

// imageContent builds a single user turn from a JPEG followed by its prompt.
func imageContent(jpeg []byte, prompt string) []*genai.Content {
	return []*genai.Content{
		genai.NewContentFromParts([]*genai.Part{
			genai.NewPartFromBytes(jpeg, "image/jpeg"),
			genai.NewPartFromText(prompt),
		}, genai.RoleUser),
	}
}

// generateJSON is the common path for all five AI endpoints: configure the
// model for JSON output against the given schema, call GenerateContent,
// extract the text. Since every endpoint (plan, recognize/dish,
// recognize/label, meal/analyze, workout/analyze) routes through this one
// method, the retry/fallback behavior below covers all of them without any
// per-handler changes.
//
// It tries c.models in order within a single call. A 429 (quota exhausted)
// or 503 (model overloaded) on the current model moves on to the next one,
// same request; any other error (network, auth, a malformed request, a
// safety block, an empty response) returns immediately — a different model
// will not fix those. If every model in the chain fails with a retryable
// error, the last one's error is returned, wrapped the same way a
// single-model failure always was (`fmt.Errorf("gemini call: %w", …)`), so
// handlers still turn it into the same 502 shape as before this feature.
//
// Timeout budget: c.timeout is the total budget for the whole chain, not a
// fresh timeout per model attempt. Resetting a full timeout for each of up
// to len(c.models) attempts could multiply worst-case latency accordingly
// and blow past the HTTP server's WriteTimeout (RecognizeTimeout+15s in
// cmd/server/main.go), turning a clean 502 into a broken connection
// instead. A single shared deadline bounds total latency to c.timeout
// regardless of how many models are tried. The typical case is unaffected:
// genai's HTTP layer does not auto-retry a request on its own — it only
// does so when the caller sets HTTPOptions.RetryOptions
// (google.golang.org/genai@v1.68.0/common.go: retryHTTPRequest — "a nil
// opts means a single attempt"), and generateJSON never sets it — so a
// 429/503 comes back after one network round trip, not after a timeout.
func (c *Client) generateJSON(
	ctx context.Context,
	system string,
	schema *genai.Schema,
	contents []*genai.Content,
) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema:   schema,
	}
	if system != "" {
		config.SystemInstruction = &genai.Content{
			Parts: []*genai.Part{genai.NewPartFromText(system)},
		}
	}

	var lastErr error
	for i, model := range c.models {
		if err := callCtx.Err(); err != nil {
			// Budget ran out between attempts — only reachable when an
			// earlier attempt in this same loop consumed it right up to
			// the deadline. Trying the remaining models would just fail
			// immediately, so stop here instead.
			slog.Warn("gemini: budget exhausted before trying next model",
				"model", model, "attempt", i+1, "of", len(c.models), "err", err)
			if lastErr == nil {
				lastErr = err
			}
			break
		}

		resp, err := c.generate(callCtx, model, contents, config)
		if err != nil {
			retryable, reason := retryableGeminiError(err)
			if !retryable {
				slog.Error("gemini: call failed, not retryable",
					"model", model, "attempt", i+1, "of", len(c.models), "err", err)
				return nil, fmt.Errorf("gemini call: %w", err)
			}
			next := "none (chain exhausted)"
			if i+1 < len(c.models) {
				next = c.models[i+1]
			}
			slog.Warn("gemini: model unavailable, falling back",
				"from_model", model, "to_model", next, "reason", reason,
				"attempt", i+1, "of", len(c.models))
			lastErr = err
			continue
		}

		if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
			slog.Error("gemini: request blocked", "model", model, "reason", resp.PromptFeedback.BlockReason)
			return nil, fmt.Errorf("модель отклонила запрос: %s", resp.PromptFeedback.BlockReason)
		}
		text := resp.Text()
		if text == "" {
			slog.Error("gemini: empty response from model", "model", model)
			return nil, fmt.Errorf("пустой ответ модели")
		}

		if i > 0 {
			slog.Info("gemini: request served by fallback model",
				"model", model, "primary_model", c.models[0], "attempt", i+1, "of", len(c.models))
		} else {
			slog.Info("gemini: request served by primary model", "model", model)
		}
		return []byte(text), nil
	}

	slog.Error("gemini: all models in chain exhausted", "models", c.models, "err", lastErr)
	return nil, fmt.Errorf("gemini call: all %d model(s) in chain exhausted: %w", len(c.models), lastErr)
}

// retryableGeminiError reports whether err reflects a per-model condition —
// quota exhausted (429) or the model temporarily overloaded (503) — that
// trying the next model in the chain can plausibly fix. Any other error
// (network failure, bad auth, a malformed request to the model itself) is
// not retryable: a different model will not change the outcome.
//
// Detection path chosen: google.golang.org/genai@v1.68.0 surfaces HTTP-layer
// failures as a typed, exported genai.APIError (api_client.go:
// deserializeUnaryResponse → newAPIError), returned un-wrapped all the way
// up through Models.GenerateContent, so errors.As reliably recovers it
// through generateJSON's own fmt.Errorf("...: %w", …) wrapping. That error
// carries Code (the HTTP status) and Status (the Google API status enum,
// e.g. "RESOURCE_EXHAUSTED" or "UNAVAILABLE") as plain exported fields —
// both are checked so either signal alone is enough to trigger a fallback.
//
// The string match below is a safety net, not the primary mechanism: the
// live 429 this feature was built from rendered as
// "...Status: RESOURCE_EXHAUSTED..." via APIError's own Error() method
// (fmt.Sprintf("Error %d, Message: %s, Status: %s, ...", Code, Message,
// Status, ...)), so matching that same substring catches the case where
// some future wrapping loses the typed error but keeps its message.
func retryableGeminiError(err error) (retryable bool, reason string) {
	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Code == http.StatusTooManyRequests || apiErr.Status == "RESOURCE_EXHAUSTED":
			return true, fmt.Sprintf("429 RESOURCE_EXHAUSTED (code=%d, status=%s)", apiErr.Code, apiErr.Status)
		case apiErr.Code == http.StatusServiceUnavailable || apiErr.Status == "UNAVAILABLE":
			return true, fmt.Sprintf("503 UNAVAILABLE (code=%d, status=%s)", apiErr.Code, apiErr.Status)
		}
		return false, ""
	}

	msg := err.Error()
	switch {
	case strings.Contains(msg, "Status: RESOURCE_EXHAUSTED"):
		return true, "429 RESOURCE_EXHAUSTED (matched by message text, not typed error)"
	case strings.Contains(msg, "Status: UNAVAILABLE"):
		return true, "503 UNAVAILABLE (matched by message text, not typed error)"
	}
	return false, ""
}

// toSchema converts our map[string]any (kept for legibility in diffs) into
// the concrete *genai.Schema the SDK wants, via JSON round-trip.
func toSchema(m map[string]any) (*genai.Schema, error) {
	buf, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var s genai.Schema
	if err := json.Unmarshal(buf, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
