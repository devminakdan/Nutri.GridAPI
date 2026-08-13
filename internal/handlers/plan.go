package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"

	"github.com/danilminakov/nutrigrid-server/internal/plan"
)

type PlanHandler struct {
	Store  *plan.Store
	Worker *plan.Worker
}

// Start POST /v1/plan/week — accepts profile+summary, returns 202 with planId.
// Second POST for the same week (force=false) returns the existing planId.
func (h *PlanHandler) Start(w http.ResponseWriter, r *http.Request) {
	var req plan.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if _, err := time.Parse("2006-01-02", req.WeekStart); err != nil {
		writeError(w, http.StatusBadRequest, "bad week_start")
		return
	}
	if req.Profile.KcalGoal <= 0 {
		writeError(w, http.StatusBadRequest, "profile.kcal_goal required")
		return
	}

	id := ulid.Make().String()
	row, created, err := h.Store.InsertPending(r.Context(), id, req.WeekStart, req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db: "+err.Error())
		return
	}
	if created {
		h.Worker.Run(row.ID, req)
	}
	writeJSON(w, http.StatusAccepted, plan.Accepted{
		PlanID: row.ID,
		Status: row.Status,
	})
}

// Status GET /v1/plan/{planId}
func (h *PlanHandler) Status(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "planId")
	if id == "" {
		writeError(w, http.StatusBadRequest, "planId required")
		return
	}
	row, err := h.Store.GetByID(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "unknown planId")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db")
		return
	}

	out := plan.Status{Status: row.Status}
	switch row.Status {
	case plan.StatusReady:
		out.Plan = row.Plan
	case plan.StatusFailed:
		out.Error = row.Error
	}
	writeJSON(w, http.StatusOK, out)
}
