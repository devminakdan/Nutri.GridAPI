// Package mealanalysis owns the request/response DTOs for
// POST /v1/meal/analyze. Field names and casing (snake_case) match the
// Kotlin data classes in the Android client, same convention as
// internal/plan and internal/models — not the camelCase used by the
// recipe-sharing endpoints.
//
// There is no store.go or worker.go here on purpose: the endpoint is
// synchronous and one-shot, the client persists the result, the server
// keeps nothing.
package mealanalysis

// Request is the body of POST /v1/meal/analyze.
type Request struct {
	Date       string `json:"date"`
	Meal       string `json:"meal"` // raw enum name: BREAKFAST/LUNCH/DINNER/SNACK
	Items      []Item `json:"items"`
	MealTotals Totals `json:"meal_totals"`
	DayTotals  Totals `json:"day_totals"`
	DayGoal    Totals `json:"day_goal"`
	// IsTrainingDay and WasTrainingYesterday describe the day Date belongs
	// to — the day being analyzed, not literally "today". The client can
	// request analysis for a past diary day, in which case both booleans
	// are resolved relative to that date, not the real current date.
	IsTrainingDay        bool `json:"is_training_day"`
	WasTrainingYesterday bool `json:"was_training_yesterday"`
}

// Item is one already-computed food entry (grams × per-100g values, not the
// per-100g values themselves) — the model comments on these, it does not
// recompute them.
type Item struct {
	Name       string  `json:"name"`
	Grams      float64 `json:"grams"`
	Kcal       float64 `json:"kcal"`
	ProteinG   float64 `json:"protein_g"`
	FatG       float64 `json:"fat_g"`
	CarbsG     float64 `json:"carbs_g"`
	IsEstimate bool    `json:"is_estimate"`
}

// Totals is the shared shape for meal_totals/day_totals/day_goal.
type Totals struct {
	Kcal     float64 `json:"kcal"`
	ProteinG float64 `json:"protein_g"`
	FatG     float64 `json:"fat_g"`
	CarbsG   float64 `json:"carbs_g"`
}

// Response is the body of the 200 answer.
type Response struct {
	Comment string `json:"comment"`
}
