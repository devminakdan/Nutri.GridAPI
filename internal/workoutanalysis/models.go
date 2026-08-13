// Package workoutanalysis owns the request/response DTOs for
// POST /v1/workout/analyze. Field names and casing (snake_case) match the
// Kotlin data classes in the Android client, same convention as
// internal/plan and internal/models — not the camelCase used by the
// recipe-sharing endpoints.
//
// There is no store.go or worker.go here on purpose: the endpoint is
// synchronous and one-shot, the client persists the result, the server
// keeps nothing.
package workoutanalysis

// Request is the body of POST /v1/workout/analyze.
type Request struct {
	Date        string     `json:"date"`
	DurationMin int        `json:"duration_min"`
	Exercises   []Exercise `json:"exercises"`
}

// Exercise is one exercise performed this session, plus its recent history.
// Only exercises with at least one completed set in the current workout are
// sent — nothing to comment on otherwise.
type Exercise struct {
	Name        string    `json:"name"`
	MuscleGroup string    `json:"muscle_group"` // raw MuscleGroup enum name
	Equipment   string    `json:"equipment"`    // raw Equipment enum name
	Kind        string    `json:"kind"`         // raw ExerciseKind enum name
	Sets        []SetLog  `json:"sets"`
	History     []Session `json:"history"` // up to 4 past sessions, newest first
}

// SetLog is one completed set. Which fields are populated depends on the
// exercise's kind (WEIGHT_REPS → weight_kg+reps, REPS → reps,
// TIME/TIME_DISTANCE → seconds(+meters)) — pointers so an absent field
// decodes as nil rather than a misleading zero.
type SetLog struct {
	WeightKg *float64 `json:"weight_kg,omitempty"`
	Reps     *int     `json:"reps,omitempty"`
	Seconds  *int     `json:"seconds,omitempty"`
	Meters   *float64 `json:"meters,omitempty"`
}

// Session is one past workout's sets for the same exercise.
type Session struct {
	Date string   `json:"date"`
	Sets []SetLog `json:"sets"`
}

// Response is the body of the 200 answer.
type Response struct {
	Verdict string   `json:"verdict"`
	Notes   []string `json:"notes"`
}
