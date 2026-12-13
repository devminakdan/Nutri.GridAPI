package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type LogHandler struct {
	Store *dailylog.Store
}

type logPushRequest struct {
	Workouts []workoutInput  `json:"workouts"`
	Meals    []dailylog.Meal `json:"meals"`
}

// workoutInput excludes the derived muscle_groups field from the wire input.
type workoutInput struct {
	LocalID     int64               `json:"local_id"`
	Date        string              `json:"date"`
	DurationMin int                 `json:"duration_min"`
	Exercises   []dailylog.Exercise `json:"exercises"`
	UpdatedAt   time.Time           `json:"updated_at"`
	DeletedAt   *time.Time          `json:"deleted_at,omitempty"`
}

// Push POST /v1/log/push — client uploads its own logged workouts & meals
// (upsert keyed on (user_id, local_id), same convention as SyncHandler.Push).
func (h *LogHandler) Push(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "no user")
		return
	}

	var body logPushRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}

	workouts := make([]dailylog.Workout, len(body.Workouts))
	for i, w := range body.Workouts {
		workouts[i] = dailylog.Workout{LocalID: w.LocalID, Date: w.Date, DurationMin: w.DurationMin, Exercises: w.Exercises, UpdatedAt: w.UpdatedAt, DeletedAt: w.DeletedAt}
	}
	results, err := h.Store.UpsertWorkouts(r.Context(), userID, workouts)
	if err != nil {
		if errors.Is(err, dailylog.ErrTrainingOptions) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var invalid *dailylog.InvalidMuscleGroupError
		if errors.As(err, &invalid) {
			writeError(w, http.StatusBadRequest, invalid.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "workouts: "+err.Error())
		return
	}
	if err := h.Store.UpsertMeals(r.Context(), userID, body.Meals); err != nil {
		writeError(w, http.StatusInternalServerError, "meals: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"workouts":        len(body.Workouts),
		"workout_results": results,
		"meals":           len(body.Meals),
	})
}

func (h *LogHandler) MuscleGroups(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.UserFrom(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "no user")
		return
	}
	groups, err := h.Store.GetMuscleGroups(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read muscle groups")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"muscle_groups": groups})
}
