package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type WeightHandler struct {
	Store *dailylog.Store
}

type weightRequest struct {
	WeightKG   float64   `json:"weight_kg"`
	MeasuredAt time.Time `json:"measured_at"`
}

type weightResponse = dailylog.WeightMeasurement

// Create POST /v1/weight — record the authenticated user's body weight.
func (h *WeightHandler) Create(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "no user")
		return
	}

	var body weightRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if body.WeightKG <= 0 || body.WeightKG > 500 {
		writeError(w, http.StatusBadRequest, "weight_kg must be greater than 0 and at most 500")
		return
	}
	if body.MeasuredAt.IsZero() {
		writeError(w, http.StatusBadRequest, "measured_at is required")
		return
	}

	result, err := h.Store.CreateWeightMeasurement(r.Context(), userID, body.WeightKG, body.MeasuredAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	writeJSON(w, http.StatusCreated, result)
}

// Latest GET /v1/weight/latest — return the latest recorded measurement.
func (h *WeightHandler) Latest(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "no user")
		return
	}

	result, err := h.Store.GetLatestWeight(r.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no weight measurements")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	writeJSON(w, http.StatusOK, result)
}
