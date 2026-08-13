// Package gemini wraps google.golang.org/generative-ai-go for the two request
// shapes the app needs: photo → structured JSON, and text prompt → structured
// JSON. The Anthropic-flavoured wrapper is gone; schemas are plain OpenAPI
// objects (see internal/plan for the plan schema).
package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/generative-ai-go/genai"
	"google.golang.org/api/option"

	"github.com/danilminakov/nutrigrid-server/internal/models"
	"github.com/danilminakov/nutrigrid-server/internal/plan"
)

type Client struct {
	apiKey  string
	model   string
	timeout time.Duration
}

func New(apiKey, model string, timeout time.Duration) *Client {
	return &Client{apiKey: apiKey, model: model, timeout: timeout}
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
	body, err := c.generateJSON(ctx, "", schema,
		genai.ImageData("jpeg", jpeg),
		genai.Text(dishPrompt),
	)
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
	body, err := c.generateJSON(ctx, "", schema,
		genai.ImageData("jpeg", jpeg),
		genai.Text(labelPrompt),
	)
	if err != nil {
		return models.RecognizedLabel{}, err
	}
	var out models.RecognizedLabel
	if err := json.Unmarshal(body, &out); err != nil {
		return models.RecognizedLabel{}, fmt.Errorf("decode label: %w", err)
	}
	return out, nil
}

// generateJSON is the common path: open a client, configure the model for
// JSON output against the given schema, call GenerateContent, extract the
// text part. The client is closed at end of call — sessions are short.
func (c *Client) generateJSON(
	ctx context.Context,
	system string,
	schema *genai.Schema,
	parts ...genai.Part,
) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	cl, err := genai.NewClient(callCtx, option.WithAPIKey(c.apiKey))
	if err != nil {
		return nil, fmt.Errorf("gemini client: %w", err)
	}
	defer cl.Close()

	model := cl.GenerativeModel(c.model)
	model.ResponseMIMEType = "application/json"
	model.ResponseSchema = schema
	if system != "" {
		model.SystemInstruction = genai.NewUserContent(genai.Text(system))
	}

	resp, err := model.GenerateContent(callCtx, parts...)
	if err != nil {
		return nil, fmt.Errorf("gemini call: %w", err)
	}
	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != 0 {
		return nil, fmt.Errorf("модель отклонила запрос: %s", resp.PromptFeedback.BlockReason)
	}
	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil ||
		len(resp.Candidates[0].Content.Parts) == 0 {
		return nil, fmt.Errorf("пустой ответ модели")
	}

	// Gemini may split JSON across multiple Text parts.
	var sb strings.Builder
	for _, p := range resp.Candidates[0].Content.Parts {
		if t, ok := p.(genai.Text); ok {
			sb.WriteString(string(t))
		}
	}
	if sb.Len() == 0 {
		return nil, fmt.Errorf("нет текстового содержимого в ответе")
	}
	return []byte(sb.String()), nil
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
