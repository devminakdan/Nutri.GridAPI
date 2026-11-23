package dailylog

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ DB *pgxpool.Pool }

// UpsertWorkouts writes rows for userID in one transaction — same
// (user_id, local_id) upsert-if-newer semantics as the product/recipe push
// in internal/handlers/sync.go.
func (s *Store) UpsertWorkouts(ctx context.Context, userID uuid.UUID, rows []Workout) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, w := range rows {
		exercisesJSON, err := json.Marshal(w.Exercises)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO workout_logs
			  (user_id, local_id, date, duration_min, exercises, updated_at, deleted_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (user_id, local_id) DO UPDATE SET
			  date         = EXCLUDED.date,
			  duration_min = EXCLUDED.duration_min,
			  exercises    = EXCLUDED.exercises,
			  updated_at   = EXCLUDED.updated_at,
			  deleted_at   = EXCLUDED.deleted_at
			WHERE workout_logs.updated_at < EXCLUDED.updated_at`,
			userID, w.LocalID, w.Date, w.DurationMin, exercisesJSON, w.UpdatedAt, w.DeletedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// UpsertMeals writes rows for userID in one transaction, same semantics as
// UpsertWorkouts.
func (s *Store) UpsertMeals(ctx context.Context, userID uuid.UUID, rows []Meal) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, m := range rows {
		itemsJSON, err := json.Marshal(m.Items)
		if err != nil {
			return err
		}
		totalsJSON, err := json.Marshal(m.Totals)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO meal_logs
			  (user_id, local_id, date, meal, items, totals, updated_at, deleted_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (user_id, local_id) DO UPDATE SET
			  date       = EXCLUDED.date,
			  meal       = EXCLUDED.meal,
			  items      = EXCLUDED.items,
			  totals     = EXCLUDED.totals,
			  updated_at = EXCLUDED.updated_at,
			  deleted_at = EXCLUDED.deleted_at
			WHERE meal_logs.updated_at < EXCLUDED.updated_at`,
			userID, m.LocalID, m.Date, m.Meal, itemsJSON, totalsJSON, m.UpdatedAt, m.DeletedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// GetWorkoutsByDate returns userID's non-deleted logged workouts on date
// (YYYY-MM-DD), most recently updated first.
func (s *Store) GetWorkoutsByDate(ctx context.Context, userID uuid.UUID, date string) ([]Workout, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT local_id, date, duration_min, exercises, updated_at
		  FROM workout_logs
		 WHERE user_id = $1 AND date = $2 AND deleted_at IS NULL
		 ORDER BY updated_at DESC`, userID, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWorkouts(rows, userID)
}

func scanWorkouts(rows pgx.Rows, userID uuid.UUID) ([]Workout, error) {
	var out []Workout
	for rows.Next() {
		var w Workout
		var exercisesJSON []byte
		if err := rows.Scan(&w.LocalID, &w.Date, &w.DurationMin, &exercisesJSON, &w.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(exercisesJSON, &w.Exercises); err != nil {
			return nil, err
		}
		w.UserID = userID
		out = append(out, w)
	}
	return out, rows.Err()
}

// CreateWeightMeasurement records body weight for userID.
func (s *Store) CreateWeightMeasurement(ctx context.Context, userID uuid.UUID, weightKG float64, measuredAt time.Time) (WeightMeasurement, error) {
	var measurement WeightMeasurement
	err := s.DB.QueryRow(ctx, `
		INSERT INTO weight_logs (user_id, weight_kg, measured_at)
		VALUES ($1, $2, $3)
		RETURNING id, weight_kg, measured_at`, userID, weightKG, measuredAt,
	).Scan(&measurement.ID, &measurement.WeightKG, &measurement.MeasuredAt)
	return measurement, err
}

// GetLatestWeight returns the most recently measured body weight for userID.
func (s *Store) GetLatestWeight(ctx context.Context, userID uuid.UUID) (WeightMeasurement, error) {
	var measurement WeightMeasurement
	err := s.DB.QueryRow(ctx, `
		SELECT id, weight_kg, measured_at
		  FROM weight_logs
		 WHERE user_id = $1
		 ORDER BY measured_at DESC, created_at DESC
		 LIMIT 1`, userID,
	).Scan(&measurement.ID, &measurement.WeightKG, &measurement.MeasuredAt)
	return measurement, err
}

// GetMealsByDate returns userID's non-deleted logged meals on date
// (YYYY-MM-DD), most recently updated first.
func (s *Store) GetMealsByDate(ctx context.Context, userID uuid.UUID, date string) ([]Meal, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT local_id, date, meal, items, totals, updated_at
		  FROM meal_logs
		 WHERE user_id = $1 AND date = $2 AND deleted_at IS NULL
		 ORDER BY updated_at DESC`, userID, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Meal
	for rows.Next() {
		var m Meal
		var itemsJSON, totalsJSON []byte
		if err := rows.Scan(&m.LocalID, &m.Date, &m.Meal, &itemsJSON, &totalsJSON, &m.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(itemsJSON, &m.Items); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(totalsJSON, &m.Totals); err != nil {
			return nil, err
		}
		m.UserID = userID
		out = append(out, m)
	}
	return out, rows.Err()
}
