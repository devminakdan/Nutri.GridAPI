package plan

import (
	"context"
	"log/slog"
	"time"
)

// Generator is what the worker needs from the model client.
// Concrete implementation lives in internal/anthropic.
type Generator interface {
	Plan(ctx context.Context, req Request) (WeekPlan, error)
}

type Worker struct {
	Store   *Store
	Gen     Generator
	Timeout time.Duration
}

// Run generates the plan for a single job in a detached goroutine — the
// caller returns 202 immediately and the client polls GET /v1/plan/{id}.
// A separate context is used so that request cancellation on the client
// does not abort the generation we've already paid for.
func (w *Worker) Run(id string, req Request) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), w.Timeout)
		defer cancel()

		wp, err := w.Gen.Plan(ctx, req)
		if err != nil {
			slog.Warn("plan: gen failed", "id", id, "err", err)
			_ = w.Store.MarkFailed(ctx, id, "Не удалось составить план: "+err.Error())
			return
		}
		if err := Validate(wp); err != nil {
			slog.Warn("plan: invalid, retrying once", "id", id, "err", err)
			wp, err = w.Gen.Plan(ctx, req)
			if err == nil {
				err = Validate(wp)
			}
			if err != nil {
				slog.Warn("plan: retry failed", "id", id, "err", err)
				_ = w.Store.MarkFailed(ctx, id, "План получился некорректный, попробуйте пересобрать.")
				return
			}
		}
		if err := w.Store.MarkReady(ctx, id, wp); err != nil {
			slog.Error("plan: db mark ready", "id", id, "err", err)
		}
	}()
}
