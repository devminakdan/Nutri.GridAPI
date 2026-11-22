package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/gemini"
	"github.com/danilminakov/nutrigrid-server/internal/mealanalysis"
)

// AnalyzeHandler serves the one-shot meal analysis endpoint. It is synchronous
// and does not persist the result; the Android client keeps it.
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
