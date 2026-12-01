package dailylog

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// MuscleGroup is the shared, language-independent category reference.
type MuscleGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Emoji     string `json:"emoji"`
	SortOrder int    `json:"sort_order"`
}

var muscleGroupNames = map[string]string{
	"chest": "Грудь", "back": "Спина", "legs": "Ноги", "shoulders": "Плечи",
	"arms": "Руки", "core": "Кор", "full_body": "Всё тело", "cardio": "Кардио",
}

// ResolveMuscleGroup preserves exact explicit IDs; legacy labels alone are normalized.
func ResolveMuscleGroup(e Exercise) (string, error) {
	if e.MuscleGroupID != nil {
		if _, ok := muscleGroupNames[*e.MuscleGroupID]; !ok {
			return "", fmt.Errorf("unknown muscle_group_id: %s", *e.MuscleGroupID)
		}
		return *e.MuscleGroupID, nil
	}
	label := strings.ToLower(strings.TrimSpace(e.MuscleGroup))
	if label == "пресс" {
		return "core", nil
	}
	if label == "все тело" || label == "full body" {
		return "full_body", nil
	}
	for id, name := range muscleGroupNames {
		if label == id || label == strings.ToLower(name) {
			return id, nil
		}
	}
	return "", nil
}

type InvalidMuscleGroupError struct {
	Workout, Exercise int
	Value             string
}

func (e *InvalidMuscleGroupError) Error() string {
	return fmt.Sprintf("unknown muscle_group_id: %s (workouts[%d].exercises[%d])", e.Value, e.Workout, e.Exercise)
}

// ValidateWorkoutGroups runs before any push writes, even for obsolete versions.
func ValidateWorkoutGroups(rows []Workout) error {
	for i, w := range rows {
		for j, e := range w.Exercises {
			if _, err := ResolveMuscleGroup(e); err != nil {
				return &InvalidMuscleGroupError{i, j, *e.MuscleGroupID}
			}
		}
	}
	return nil
}

func (s *Store) GetMuscleGroups(ctx context.Context) ([]MuscleGroup, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,name,emoji,sort_order FROM muscle_groups ORDER BY sort_order,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MuscleGroup{}
	for rows.Next() {
		var g MuscleGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Emoji, &g.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// WorkoutResult deliberately excludes deletion metadata and any client-provided groups.
type WorkoutResult struct {
	LocalID      int64         `json:"local_id"`
	Date         string        `json:"date"`
	DurationMin  int           `json:"duration_min"`
	UpdatedAt    time.Time     `json:"updated_at"`
	Exercises    []Exercise    `json:"exercises"`
	MuscleGroups []MuscleGroup `json:"muscle_groups"`
}
