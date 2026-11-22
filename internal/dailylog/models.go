// Package dailylog stores the durable, per-user record of logged workouts
// and meals that the AI-analysis endpoints (internal/workoutanalysis,
// internal/mealanalysis) never persisted. Same push/upsert convention as the
// recipe-sharing sync in internal/handlers/sync.go: (user_id, local_id)
// composite key, soft-delete via deleted_at, last-write-wins on updated_at.
package dailylog

import (
	"time"

	"github.com/google/uuid"

	"github.com/danilminakov/nutrigrid-server/internal/mealanalysis"
	"github.com/danilminakov/nutrigrid-server/internal/workoutanalysis"
)

// Workout is one logged session.
type Workout struct {
	UserID      uuid.UUID  `json:"-"`
	LocalID     int64      `json:"local_id"`
	Date        string     `json:"date"`
	DurationMin int        `json:"duration_min"`
	Exercises   []Exercise `json:"exercises"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
}

// Exercise is workoutanalysis.Exercise minus History: a log row records what
// was actually done, not the historical context, since that context is
// itself derived from other stored rows when needed.
type Exercise struct {
	Name        string                   `json:"name"`
	MuscleGroup string                   `json:"muscle_group"`
	Equipment   string                   `json:"equipment"`
	Kind        string                   `json:"kind"`
	Sets        []workoutanalysis.SetLog `json:"sets"`
}

// Meal is one logged meal entry (one BREAKFAST/LUNCH/DINNER/SNACK on one date).
type Meal struct {
	UserID    uuid.UUID           `json:"-"`
	LocalID   int64               `json:"local_id"`
	Date      string              `json:"date"`
	Meal      string              `json:"meal"`
	Items     []mealanalysis.Item `json:"items"`
	Totals    mealanalysis.Totals `json:"totals"`
	UpdatedAt time.Time           `json:"updated_at"`
	DeletedAt *time.Time          `json:"deleted_at,omitempty"`
}
