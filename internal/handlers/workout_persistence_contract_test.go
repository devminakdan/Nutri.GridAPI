package handlers

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
	"github.com/danilminakov/nutrigrid-server/internal/testdb"
	"github.com/google/uuid"
)

func TestRESTWorkoutGroupIDPersistenceRoundTrip(t *testing.T) {
	pool := testdb.Open(t, nil)
	user := uuid.New()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,handle,token_hash) VALUES($1,$2,'test')`, user, user.String()); err != nil {
		t.Fatal(err)
	}
	store := &dailylog.Store{DB: pool}
	h := &LogHandler{Store: store}
	request := func(idField string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/log/push", strings.NewReader(`{"workouts":[{"local_id":42,"date":"2026-12-01","duration_min":45,"updated_at":"2026-12-01T10:00:00.123456Z","exercises":[{"name":"Press","muscle_group":"Руки"`+idField+`,"equipment":"barbell","kind":"strength","sets":[]}]}],"meals":[]}`))
		req = req.WithContext(auth.WithUser(ctx, user))
		rec := httptest.NewRecorder()
		h.Push(rec, req)
		return rec
	}
	response := request(`,"muscle_group_id":"chest"`)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	check := func(exercises []dailylog.Exercise, groups []dailylog.MuscleGroup) {
		t.Helper()
		if len(exercises) != 1 || exercises[0].MuscleGroupID == nil || *exercises[0].MuscleGroupID != "chest" || exercises[0].MuscleGroup != "Руки" {
			t.Fatalf("exercise ID/label lost: %+v", exercises)
		}
		if len(groups) != 1 || groups[0].ID != "chest" {
			t.Fatalf("explicit ID precedence lost: %+v", groups)
		}
	}
	var decoded struct {
		Results []dailylog.WorkoutResult `json:"workout_results"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Results) != 1 {
		t.Fatal(response.Body.String())
	}
	check(decoded.Results[0].Exercises, decoded.Results[0].MuscleGroups)
	var id, label string
	if err := pool.QueryRow(ctx, `SELECT exercises->0->>'muscle_group_id',exercises->0->>'muscle_group' FROM workout_logs WHERE user_id=$1 AND local_id=42`, user).Scan(&id, &label); err != nil || id != "chest" || label != "Руки" {
		t.Fatal(id, label, err)
	}
	saved, err := store.GetWorkoutsByDate(ctx, user, "2026-12-01")
	if err != nil || len(saved) != 1 {
		t.Fatal(saved, err)
	}
	check(saved[0].Exercises, saved[0].MuscleGroups)
	// Equal retries with null/absent IDs must return the stored winning explicit ID.
	for _, field := range []string{"", `,"muscle_group_id":null`} {
		response = request(field)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		if len(decoded.Results) != 1 {
			t.Fatal(response.Body.String())
		}
		check(decoded.Results[0].Exercises, decoded.Results[0].MuscleGroups)
	}
	// An invalid ID remains invalid even on an obsolete or equal update.
	response = request(`,"muscle_group_id":"unknown"`)
	if response.Code != 400 || !strings.Contains(response.Body.String(), "unknown muscle_group_id: unknown (workouts[0].exercises[0])") {
		t.Fatal(response.Code, response.Body.String())
	}
	saved, err = store.GetWorkoutsByDate(ctx, user, "2026-12-01")
	if err != nil || len(saved) != 1 {
		t.Fatal(saved, err)
	}
	check(saved[0].Exercises, saved[0].MuscleGroups)
}
