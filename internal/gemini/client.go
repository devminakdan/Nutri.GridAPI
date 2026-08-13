// Package gemini wraps google.golang.org/genai for the two request shapes
// the app needs: photo → structured JSON, and text prompt → structured
// JSON. Schemas are plain OpenAPI objects (see internal/plan for the plan
// schema).
package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"google.golang.org/genai"

	"github.com/danilminakov/nutrigrid-server/internal/mealanalysis"
	"github.com/danilminakov/nutrigrid-server/internal/models"
	"github.com/danilminakov/nutrigrid-server/internal/plan"
	"github.com/danilminakov/nutrigrid-server/internal/workoutanalysis"
)

type Client struct {
	gc      *genai.Client
	model   string
	timeout time.Duration
}

// New opens the underlying HTTP-based genai client once; unlike the old
// generative-ai-go SDK it holds no connection to close, so a single Client
// is reused across requests.
func New(ctx context.Context, apiKey, model string, timeout time.Duration) (*Client, error) {
	gc, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("gemini client: %w", err)
	}
	return &Client{gc: gc, model: model, timeout: timeout}, nil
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

// generateJSON is the common path: configure the model for JSON output
// against the given schema, call GenerateContent, extract the text.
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

	resp, err := c.gc.Models.GenerateContent(callCtx, c.model, contents, config)
	if err != nil {
		return nil, fmt.Errorf("gemini call: %w", err)
	}
	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
		return nil, fmt.Errorf("модель отклонила запрос: %s", resp.PromptFeedback.BlockReason)
	}

	text := resp.Text()
	if text == "" {
		return nil, fmt.Errorf("пустой ответ модели")
	}
	return []byte(text), nil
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
