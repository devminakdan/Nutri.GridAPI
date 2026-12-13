package handlers

import (
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

// Keep the original MCP wire format independent of the REST/storage models.
// Do not embed those models: new REST fields must not appear in existing tools.
type legacyMCPWorkout struct {
	LocalID     int64               `json:"local_id"`
	Date        string              `json:"date"`
	DurationMin int                 `json:"duration_min"`
	Exercises   []legacyMCPExercise `json:"exercises"`
	UpdatedAt   time.Time           `json:"updated_at"`
	DeletedAt   *time.Time          `json:"deleted_at,omitempty"`
}

type legacyMCPSet struct {
	WeightKg *float64 `json:"weight_kg,omitempty"`
	Reps     *int     `json:"reps,omitempty"`
	Seconds  *int     `json:"seconds,omitempty"`
	Meters   *float64 `json:"meters,omitempty"`
}

type legacyMCPExercise struct {
	Name        string         `json:"name"`
	MuscleGroup string         `json:"muscle_group"`
	Equipment   string         `json:"equipment"`
	Kind        string         `json:"kind"`
	Sets        []legacyMCPSet `json:"sets"`
}

func legacyMCPWorkouts(workouts []dailylog.Workout) []legacyMCPWorkout {
	out := make([]legacyMCPWorkout, 0, len(workouts))
	for _, w := range workouts {
		var exercises []legacyMCPExercise
		if w.Exercises != nil {
			exercises = make([]legacyMCPExercise, 0, len(w.Exercises))
			for _, e := range w.Exercises {
				var sets []legacyMCPSet
				if e.Sets != nil {
					sets = make([]legacyMCPSet, len(e.Sets))
					for i, set := range e.Sets {
						sets[i] = legacyMCPSet{set.WeightKg, set.Reps, set.Seconds, set.Meters}
					}
				}
				exercises = append(exercises, legacyMCPExercise{Name: e.Name, MuscleGroup: e.MuscleGroup, Equipment: e.Equipment, Kind: e.Kind, Sets: sets})
			}
		}
		out = append(out, legacyMCPWorkout{LocalID: w.LocalID, Date: w.Date, DurationMin: w.DurationMin, Exercises: exercises, UpdatedAt: w.UpdatedAt, DeletedAt: w.DeletedAt})
	}
	return out
}
