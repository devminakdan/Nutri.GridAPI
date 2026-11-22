package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
)

type WeightHandler struct {
	DB *pgxpool.Pool
}

type weightRequest struct {
	WeightKG   float64   `json:"weight_kg"`
	MeasuredAt time.Time `json:"measured_at"`
}

type weightResponse struct {
	ID         uuid.UUID `json:"id"`
	WeightKG   float64   `json:"weight_kg"`
	MeasuredAt time.Time `json:"measured_at"`
}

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

	var result weightResponse
	err := h.DB.QueryRow(r.Context(), `
		INSERT INTO weight_logs (user_id, weight_kg, measured_at)
		VALUES ($1, $2, $3)
		RETURNING id, weight_kg, measured_at`,
		userID, body.WeightKG, body.MeasuredAt,
	).Scan(&result.ID, &result.WeightKG, &result.MeasuredAt)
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

	var result weightResponse
	err := h.DB.QueryRow(r.Context(), `
		SELECT id, weight_kg, measured_at
		  FROM weight_logs
		 WHERE user_id = $1
		 ORDER BY measured_at DESC, created_at DESC
		 LIMIT 1`, userID,
	).Scan(&result.ID, &result.WeightKG, &result.MeasuredAt)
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
