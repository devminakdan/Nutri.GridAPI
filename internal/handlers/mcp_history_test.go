package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
	"github.com/danilminakov/nutrigrid-server/internal/testdb"
)

func historyClient(t *testing.T, data MCPDataReader, user uuid.UUID, scope string) *mcp.ClientSession {
	t.Helper()
	srv := newMCPTestHTTPServer(t, data, fakeMCPVerifier{"test": &mcpauth.TokenInfo{Scopes: []string{scope}, Expiration: time.Now().Add(time.Hour), UserID: user.String(), Extra: map[string]any{"nutrigrid_user_id": user.String()}}})
	t.Cleanup(srv.Close)
	session := connectMCPTestClient(t, srv.URL+"/mcp", "test")
	t.Cleanup(func() { session.Close() })
	return session
}
func callHistory[T any](t *testing.T, c *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(name, err)
	}
	if res.IsError {
		t.Fatalf("%s: %v", name, res.Content[0].(*mcp.TextContent).Text)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "user_id") || strings.Contains(string(raw), "deleted_at") {
		t.Fatalf("unexpected metadata %s", raw)
	}
	var out T
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func press(weight float64, reps int) dailylog.Exercise {
	return dailylog.Exercise{Name: "Жим штанги лёжа", Equipment: "BARBELL", Kind: "WEIGHT_REPS", MuscleGroup: "Грудь", Sets: []dailylog.SetLog{{WeightKg: &weight, Reps: &reps}}}
}

func TestMCPWorkoutHistoryHTTP(t *testing.T) {
	pool := testdb.Open(t, nil)
	store := &dailylog.Store{DB: pool}
	uid, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{uid, other} {
		if _, err := pool.Exec(t.Context(), "INSERT INTO users (id,handle,token_hash) VALUES ($1,$2,'test')", id, id.String()); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	rows := []dailylog.Workout{}
	for i := 1; i <= 7; i++ {
		e := press(60, 12)
		if i == 1 {
			e = press(105, 1)
		}
		if i == 7 {
			e = press(90, 2)
		}
		rows = append(rows, dailylog.Workout{LocalID: int64(i), Date: fmt.Sprintf("2026-12-%02d", i), UpdatedAt: now, Exercises: []dailylog.Exercise{e}})
	}
	otherLift := press(150, 1)
	otherLift.Equipment = "MACHINE"
	warm := press(20, 10)
	warm.Sets[0].SetType = "WARMUP"
	warm.SupersetID = uuid.NewString()
	pull := dailylog.Exercise{Name: "Подтягивания", Equipment: "BODYWEIGHT", Kind: "REPS", MuscleGroup: "BACK", SupersetID: warm.SupersetID, Sets: []dailylog.SetLog{{Reps: new(12)}}}
	final := press(100, 1)
	final.Sets[0].RIR = new(0)
	final.Sets[0].SetType = "FAILURE"
	rows = append(rows,
		dailylog.Workout{LocalID: 8, Date: "2026-12-08", UpdatedAt: now.Add(time.Hour), Exercises: []dailylog.Exercise{otherLift}},
		dailylog.Workout{LocalID: 9, Date: "2026-12-08", DurationMin: 62, UpdatedAt: now, Exercises: []dailylog.Exercise{warm, pull, press(60, 12), final}},
		dailylog.Workout{LocalID: 10, Date: "2026-12-09", UpdatedAt: now, DeletedAt: &now, Exercises: []dailylog.Exercise{press(180, 1)}},
		dailylog.Workout{LocalID: 11, Date: "2026-12-10", UpdatedAt: now, Exercises: []dailylog.Exercise{}},
	)
	if _, err := store.UpsertWorkouts(t.Context(), uid, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertWorkouts(t.Context(), other, []dailylog.Workout{{LocalID: 9, Date: "2026-12-10", UpdatedAt: now, Exercises: []dailylog.Exercise{press(200, 1)}}}); err != nil {
		t.Fatal(err)
	}
	c := historyClient(t, store, uid, mcpScopeWorkouts)
	last := callHistory[latestResult](t, c, "get_latest_workout", nil).Workout
	if last == nil || last.LocalID != 9 || last.Duration != 62 || len(last.Exercises) != 4 || last.Totals.Sets != 4 || last.Totals.Working != 3 || last.Totals.Volume != 1020 || last.Totals.WorkingVolume != 820 {
		t.Fatalf("latest: %+v", last)
	}
	if last.Exercises[0].SupersetID != warm.SupersetID || last.Exercises[3].Sets[0].RIR == nil || *last.Exercises[3].Sets[0].RIR != 0 {
		t.Fatal("superset or RIR lost")
	}
	recent := callHistory[workoutList](t, c, "get_recent_workouts", nil)
	if len(recent.Workouts) != 5 || recent.Workouts[1].LocalID != 8 || recent.NextOffset == nil || *recent.NextOffset != 5 {
		t.Fatal(recent)
	}
	period := callHistory[workoutList](t, c, "get_workouts_by_period", map[string]any{"start_date": "2026-12-07", "end_date": "2026-12-08", "offset": 1, "limit": 2})
	if len(period.Workouts) != 2 || period.Workouts[0].LocalID != 8 || period.Workouts[1].LocalID != 7 || period.NextOffset != nil {
		t.Fatal(period)
	}
	totals := callHistory[volumeResult](t, c, "get_muscle_group_volume", map[string]any{"start_date": "2026-12-08", "end_date": "2026-12-08"})
	if totals.Sessions != 2 || len(totals.Groups) != 2 || totals.Groups[0].Group != "back" || totals.Groups[1].Group != "chest" || totals.Groups[1].Working != 3 || totals.Groups[1].Volume != 1170 || totals.Groups[1].WorkingVolume != 970 {
		t.Fatal(totals)
	}
	prog := callHistory[progressResult](t, c, "get_exercise_progress", map[string]any{"exercise_name": "  ЖИМ  ШТАНГИ  ЛЕЖА ", "equipment": "barbell"})
	if len(prog.Matches) != 1 {
		t.Fatal(prog)
	}
	p := prog.Matches[0]
	if len(p.Sessions) != 5 || len(p.Sessions[0].SetsLogged) != 3 || p.Sessions[1].LocalID != 7 || p.Sessions[4].LocalID != 4 || p.Delta == nil || *p.Delta.Weight != 10 || *p.Delta.Reps != -1 {
		t.Fatal(p)
	}
	fragment := callHistory[progressResult](t, c, "get_exercise_progress", map[string]any{"exercise_name": "жим лежа"})
	if len(fragment.Matches) != 2 || fragment.Matches[0].Equipment != "BARBELL" || fragment.Matches[1].Equipment != "MACHINE" {
		t.Fatalf("variants: %+v", fragment)
	}
	rec := callHistory[recordsResult](t, c, "get_personal_records", map[string]any{"exercise_name": "жим"})
	if len(rec.Records) != 2 || *rec.Records[0].Best.WeightKg != 105 || rec.Records[0].LocalID != 1 || *rec.Records[1].Best.WeightKg != 150 {
		t.Fatal(rec)
	}
	analysis := callHistory[analysisResult](t, c, "get_workout_analysis", nil)
	if analysis.Workout == nil || analysis.Workout.LocalID != 9 || len(analysis.Comparisons) != 2 {
		t.Fatal(analysis)
	}
	a := analysis.Comparisons[0]
	if a.NewRecord || a.PreviousRecord == nil || a.PreviousRecord.LocalID != 1 || len(a.Previous) != 5 || a.Previous[0].LocalID != 7 || a.Previous[4].LocalID != 3 || *a.Current.Best.WeightKg != 100 || a.Delta == nil || *a.Delta.Weight != 10 {
		t.Fatal(a)
	}
	if b := analysis.Comparisons[1]; b.NewRecord || b.Delta != nil || len(b.Previous) != 0 {
		t.Fatal(b)
	}
}

func TestMCPHistoryPermissionsAndInput(t *testing.T) {
	d := &fakeMCPData{}
	uid := uuid.New()
	denied := historyClient(t, d, uid, "weight:read")
	tools, err := denied.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dates := map[string]any{"start_date": "2026-12-01", "end_date": "2026-12-07"}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s not marked read-only", tool.Name)
		}
		var args map[string]any
		switch tool.Name {
		case "get_latest_weight", "get_workouts_by_date", "get_meals_by_date":
			continue
		case "get_exercise_progress":
			args = map[string]any{"exercise_name": "жим"}
		case "get_workouts_by_period", "get_muscle_group_volume":
			args = dates
		}
		meta, _ := json.Marshal(tool.Meta)
		if !strings.Contains(string(meta), "workouts:read") || tool.OutputSchema == nil {
			t.Fatalf("missing metadata for %s", tool.Name)
		}
		r, err := denied.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.Name, Arguments: args})
		if err != nil || !r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "workouts:read") {
			t.Fatalf("scope %s: %v %v", tool.Name, r, err)
		}
	}
	c := historyClient(t, d, uid, mcpScopeWorkouts)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"get_recent_workouts", map[string]any{"limit": 0}},
		{"get_recent_workouts", map[string]any{"limit": 21}},
		{"get_recent_workouts", map[string]any{"offset": -1}},
		{"get_workouts_by_period", map[string]any{"start_date": "2026-02-29", "end_date": "2026-03-01"}},
		{"get_muscle_group_volume", map[string]any{"start_date": "2026-12-08", "end_date": "2026-12-01"}},
		{"get_exercise_progress", map[string]any{"exercise_name": "  "}},
		{"get_workout_analysis", map[string]any{"user_id": uuid.NewString()}},
	} {
		r, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err == nil && !r.IsError {
			t.Fatalf("accepted %s %v", tc.name, tc.args)
		}
	}
	if d.workoutCalls != 0 {
		t.Fatal("queried history for invalid request")
	}
	if got := callHistory[analysisResult](t, c, "get_workout_analysis", nil); got.Workout != nil || got.Comparisons == nil {
		t.Fatal(got)
	}
	if got := callHistory[latestResult](t, c, "get_latest_workout", nil); got.Workout != nil {
		t.Fatal(got)
	}
	if got := callHistory[workoutList](t, c, "get_workouts_by_period", dates); got.Workouts == nil || len(got.Workouts) > 0 {
		t.Fatal(got)
	}
}

func TestMCPBestSetAndHistory(t *testing.T) {
	for _, tc := range []struct {
		kind              string
		previous, current dailylog.SetLog
	}{
		{"WEIGHT_REPS", press(60, 12).Sets[0], press(100, 1).Sets[0]},
		{"WEIGHT_REPS", press(100, 1).Sets[0], press(100, 2).Sets[0]},
		{"REPS", dailylog.SetLog{Reps: new(9)}, dailylog.SetLog{Reps: new(10)}},
		{"TIME", dailylog.SetLog{Seconds: new(30)}, dailylog.SetLog{Seconds: new(50)}},
		{"TIME_DISTANCE", dailylog.SetLog{Seconds: new(60), Meters: new(100.)}, dailylog.SetLog{Seconds: new(50), Meters: new(110.)}},
	} {
		if !better(tc.kind, tc.current, &tc.previous) || better(tc.kind, tc.previous, &tc.current) || better(tc.kind, tc.current, &tc.current) {
			t.Fatal(tc.kind)
		}
	}
	d := &fakeMCPData{workouts: []dailylog.Workout{
		{LocalID: 3, Exercises: []dailylog.Exercise{press(100, 1)}},
		{LocalID: 2, Exercises: []dailylog.Exercise{press(60, 12)}},
		{LocalID: 1, Exercises: []dailylog.Exercise{press(90, 1)}},
	}}
	out, err := (historyTools{d}).analysis(context.Background(), uuid.New(), noArgs{})
	if err != nil || !out.Comparisons[0].NewRecord || *out.Comparisons[0].PreviousRecord.Best.WeightKg != 90 {
		t.Fatal(out, err)
	}
}

func TestMCPFailedAttempts(t *testing.T) {
	pool := testdb.Open(t, nil)
	store := &dailylog.Store{DB: pool}
	uid := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (id,handle,token_hash) VALUES ($1,$2,'test')", uid, uid.String()); err != nil {
		t.Fatal(err)
	}
	e := press(80, 1)
	e.Sets[0].SetType = "WARMUP"
	miss := dailylog.SetLog{WeightKg: new(100.0), Reps: new(0), SetType: dailylog.FailedAttempt}
	e.Sets = append(e.Sets, press(92.5, 1).Sets[0], miss, miss)
	day := "2026-12-13"
	if _, err := store.UpsertWorkouts(t.Context(), uid, []dailylog.Workout{{LocalID: 1, Date: day, UpdatedAt: time.Now(), Exercises: []dailylog.Exercise{e}}}); err != nil {
		t.Fatal(err)
	}
	c := historyClient(t, store, uid, mcpScopeWorkouts)
	a := callHistory[analysisResult](t, c, "get_workout_analysis", nil)
	want := workoutTotals{Sets: 2, Working: 1, FailedAttempts: 2, Reps: 2, Volume: 172.5, WorkingVolume: 92.5}
	if a.Workout == nil || a.Workout.Totals != want || len(a.Comparisons) != 1 || a.Comparisons[0].Current.workoutTotals != want {
		t.Fatal(a)
	}
	sets := a.Workout.Exercises[0].Sets
	if len(sets) != 4 || sets[2].SetType != dailylog.FailedAttempt || sets[3].SetType != dailylog.FailedAttempt || *sets[3].Reps != 0 || *sets[2].WeightKg != 100 {
		t.Fatal(sets)
	}
	records := callHistory[recordsResult](t, c, "get_personal_records", nil)
	if len(records.Records) != 1 || *records.Records[0].Best.WeightKg != 92.5 {
		t.Fatal(records)
	}
	v := callHistory[volumeResult](t, c, "get_muscle_group_volume", map[string]any{"start_date": day, "end_date": day})
	if len(v.Groups) != 1 || v.Groups[0].workoutTotals != want {
		t.Fatal(v)
	}
}
