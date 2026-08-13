package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/gemini"
	"github.com/danilminakov/nutrigrid-server/internal/mealanalysis"
	"github.com/danilminakov/nutrigrid-server/internal/workoutanalysis"
)

// AnalyzeHandler serves the two one-shot AI endpoints: a comment on an
// already-computed meal and a verdict on a finished workout. Both are
// synchronous, single-call, no persistence — same shape as RecognizeHandler,
// not the async 202/polling shape of PlanHandler.
type AnalyzeHandler struct {
	Gemini *gemini.Client
}

// Meal POST /v1/meal/analyze — one Gemini call, returns a short comment.
func (h *AnalyzeHandler) Meal(w http.ResponseWriter, r *http.Request) {
	var req mealanalysis.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if len(req.Items) == 0 {
		writeError(w, http.StatusBadRequest, "items required")
		return
	}
	if _, err := time.Parse("2006-01-02", req.Date); err != nil {
		writeError(w, http.StatusBadRequest, "bad date")
		return
	}

	comment, err := h.Gemini.AnalyzeMeal(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mealanalysis.Response{Comment: mealanalysis.Clamp(comment)})
}

// Workout POST /v1/workout/analyze — one Gemini call, returns a verdict and
// up to three notes.
func (h *AnalyzeHandler) Workout(w http.ResponseWriter, r *http.Request) {
	var req workoutanalysis.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if len(req.Exercises) == 0 {
		writeError(w, http.StatusBadRequest, "exercises required")
		return
	}
	if _, err := time.Parse("2006-01-02", req.Date); err != nil {
		writeError(w, http.StatusBadRequest, "bad date")
		return
	}

	out, err := h.Gemini.AnalyzeWorkout(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, workoutanalysis.Clamp(out))
}
