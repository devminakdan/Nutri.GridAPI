package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type LogHandler struct {
	Store *dailylog.Store
}

type logPushRequest struct {
	Workouts []dailylog.Workout `json:"workouts"`
	Meals    []dailylog.Meal    `json:"meals"`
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

	if err := h.Store.UpsertWorkouts(r.Context(), userID, body.Workouts); err != nil {
		writeError(w, http.StatusInternalServerError, "workouts: "+err.Error())
		return
	}
	if err := h.Store.UpsertMeals(r.Context(), userID, body.Meals); err != nil {
		writeError(w, http.StatusInternalServerError, "meals: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"workouts": len(body.Workouts),
		"meals":    len(body.Meals),
	})
}
