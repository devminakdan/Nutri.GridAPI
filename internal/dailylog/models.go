// Package dailylog stores the durable, per-user record of logged workouts
// and meals. Same push/upsert convention as the
// recipe-sharing sync in internal/handlers/sync.go: (user_id, local_id)
// composite key, soft-delete via deleted_at, last-write-wins on updated_at.
package dailylog

import (
	"time"

	"github.com/google/uuid"
)

// Workout is one logged session.
type Workout struct {
	MuscleGroups []MuscleGroup `json:"muscle_groups"`
	UserID       uuid.UUID     `json:"-"`
	LocalID      int64         `json:"local_id"`
	Date         string        `json:"date"`
	DurationMin  int           `json:"duration_min"`
	Exercises    []Exercise    `json:"exercises"`
	UpdatedAt    time.Time     `json:"updated_at"`
	DeletedAt    *time.Time    `json:"deleted_at,omitempty"`
}

// SetLog is one recorded set. The fields populated depend on the exercise kind.
type SetLog struct {
	SetType  string   `json:"set_type,omitempty"`
	RIR      *int     `json:"rir,omitempty"`
	WeightKg *float64 `json:"weight_kg,omitempty"`
	Reps     *int     `json:"reps,omitempty"`
	Seconds  *int     `json:"seconds,omitempty"`
	Meters   *float64 `json:"meters,omitempty"`
}

// Exercise is one exercise in a logged workout.
type Exercise struct {
	SupersetID    string   `json:"superset_id,omitempty"`
	MuscleGroupID *string  `json:"muscle_group_id,omitempty"`
	Name          string   `json:"name"`
	MuscleGroup   string   `json:"muscle_group"`
	Equipment     string   `json:"equipment"`
	Kind          string   `json:"kind"`
	Sets          []SetLog `json:"sets"`
}

// Item is one food entry in a logged meal.
type Item struct {
	Name       string  `json:"name"`
	Grams      float64 `json:"grams"`
	Kcal       float64 `json:"kcal"`
	ProteinG   float64 `json:"protein_g"`
	FatG       float64 `json:"fat_g"`
	CarbsG     float64 `json:"carbs_g"`
	IsEstimate bool    `json:"is_estimate"`
}

// Totals contains the nutrient totals for a logged meal.
type Totals struct {
	Kcal     float64 `json:"kcal"`
	ProteinG float64 `json:"protein_g"`
	FatG     float64 `json:"fat_g"`
	CarbsG   float64 `json:"carbs_g"`
}

// WeightMeasurement is one recorded body-weight measurement.
type WeightMeasurement struct {
	ID         uuid.UUID `json:"id"`
	WeightKG   float64   `json:"weight_kg"`
	MeasuredAt time.Time `json:"measured_at"`
}

// Meal is one logged meal entry (one BREAKFAST/LUNCH/DINNER/SNACK on one date).
type Meal struct {
	UserID    uuid.UUID  `json:"-"`
	LocalID   int64      `json:"local_id"`
	Date      string     `json:"date"`
	Meal      string     `json:"meal"`
	Items     []Item     `json:"items"`
	Totals    Totals     `json:"totals"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}
