package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
	"github.com/danilminakov/nutrigrid-server/internal/testdb"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestPushRejectsInvalidIDsBeforeDatabaseAccess(t *testing.T) {
	h := LogHandler{Store: &dailylog.Store{}}
	for _, tc := range []struct{ value, want string }{
		{`"bad"`, "unknown muscle_group_id: bad (workouts[0].exercises[0])"},
		{`""`, "unknown muscle_group_id:  (workouts[0].exercises[0])"},
		{`42`, "invalid body"},
	} {
		req := httptest.NewRequest("POST", "/v1/log/push", strings.NewReader(`{"workouts":[{"exercises":[{"muscle_group":"chest","muscle_group_id":`+tc.value+`}]}],"meals":[{}]}`))
		req = req.WithContext(auth.WithUser(req.Context(), uuid.New()))
		rec := httptest.NewRecorder()
		h.Push(rec, req)
		var body map[string]string
		json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != 400 || body["error"] != tc.want {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
}

func TestMuscleGroupsHTTP(t *testing.T) {
	p := testdb.Open(t, nil)
	ctx := context.Background()
	u := uuid.New()
	if _, err := p.Exec(ctx, `INSERT INTO users(id,handle,token_hash) VALUES($1,'http','test')`, u); err != nil {
		t.Fatal(err)
	}
	h := LogHandler{Store: &dailylog.Store{DB: p}}
	key := []byte(strings.Repeat("k", 32))
	router := chi.NewRouter()
	router.Group(func(r chi.Router) {
		r.Use(auth.Middleware(key))
		r.Get("/v1/muscle-groups", h.MuscleGroups)
		r.Post("/v1/log/push", h.Push)
	})
	request := func(method, path, body string, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if authorized {
			req.Header.Set("Authorization", "Bearer "+auth.IssueBearer(u, key))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	if rec := request("GET", "/v1/muscle-groups", "", false); rec.Code != 401 {
		t.Fatal(rec.Code)
	}
	rec := request("GET", "/v1/muscle-groups", "", true)
	var catalog struct {
		Groups []dailylog.MuscleGroup `json:"muscle_groups"`
	}
	expected := []dailylog.MuscleGroup{
		{ID: "chest", Name: "Грудь", Emoji: "🏋️", SortOrder: 10},
		{ID: "back", Name: "Спина", Emoji: "🧗", SortOrder: 20},
		{ID: "legs", Name: "Ноги", Emoji: "🦵", SortOrder: 30},
		{ID: "shoulders", Name: "Плечи", Emoji: "🙋", SortOrder: 40},
		{ID: "arms", Name: "Руки", Emoji: "💪", SortOrder: 50},
		{ID: "core", Name: "Кор", Emoji: "🧘", SortOrder: 60},
		{ID: "full_body", Name: "Всё тело", Emoji: "🤸", SortOrder: 70},
		{ID: "cardio", Name: "Кардио", Emoji: "🏃", SortOrder: 80},
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil || rec.Code != 200 || !reflect.DeepEqual(catalog.Groups, expected) {
		t.Fatalf("catalog=%s want=%+v err=%v", rec.Body.String(), expected, err)
	}

	push := func(body string) map[string]json.RawMessage {
		t.Helper()
		rec := request("POST", "/v1/log/push", body, true)
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	legacy := `{"workouts":[{"local_id":1,"date":"2026-12-01","duration_min":40,"exercises":[{"name":"press","muscle_group":"Грудь","sets":[]}],"updated_at":"2026-12-01T10:00:00.123456Z","muscle_groups":[{"id":"legs"}]}],"meals":[]}`
	result := push(legacy)
	if string(result["workouts"]) != "1" || string(result["meals"]) != "0" || strings.Contains(string(result["workout_results"]), "deleted_at") {
		t.Fatal(result)
	}
	var workouts []dailylog.WorkoutResult
	if err := json.Unmarshal(result["workout_results"], &workouts); err != nil || len(workouts) != 1 || len(workouts[0].MuscleGroups) != 1 || workouts[0].MuscleGroups[0].ID != "chest" {
		t.Fatal(workouts, err)
	}
	// A losing push returns persisted exercises, not the incoming ones.
	result = push(strings.ReplaceAll(legacy, "Грудь", "Ноги"))
	if !strings.Contains(string(result["workout_results"]), "Грудь") || strings.Contains(string(result["workout_results"]), "Ноги") {
		t.Fatal(result)
	}
	result = push(`{}`)
	if string(result["workout_results"]) != "[]" {
		t.Fatal(result)
	}
	// Group validation precedes all writes, including otherwise valid workouts/meals.
	rec = request("POST", "/v1/log/push", `{"workouts":[{"local_id":2,"date":"2026-12-01","updated_at":"2026-12-01T12:00:00Z","exercises":[]},{"local_id":1,"exercises":[{"muscle_group_id":"BAD"}]}],"meals":[{"local_id":2,"date":"2026-12-01","updated_at":"2026-12-01T12:00:00Z"}]}`, true)
	if rec.Code != 400 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var count int
	if err := p.QueryRow(ctx, `SELECT (SELECT count(*) FROM workout_logs WHERE local_id=2)+(SELECT count(*) FROM meal_logs)`).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	// Existing atomicity boundary: meals may fail after workouts commit; retry is safe.
	partial := `{"workouts":[{"local_id":3,"date":"2026-12-01","updated_at":"2026-12-01T12:00:00Z","exercises":[{"muscle_group":"legs"}]}],"meals":[{"date":"invalid"}]}`
	for range 2 {
		rec = request("POST", "/v1/log/push", partial, true)
		if rec.Code != 500 {
			t.Fatal(rec.Code)
		}
	}
	if err := p.QueryRow(ctx, `SELECT count(*) FROM workout_muscle_groups WHERE user_id=$1 AND workout_local_id=3`, u).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	// The catalog must surface a DB failure rather than pretend it is empty.
	p.Close()
	rec = request("GET", "/v1/muscle-groups", "", true)
	if rec.Code != http.StatusInternalServerError {
		t.Fatal(rec.Code, rec.Body.String())
	}
}
