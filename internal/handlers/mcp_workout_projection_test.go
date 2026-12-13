package handlers

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
	"github.com/google/uuid"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPWorkoutProjectionOverHTTP(t *testing.T) {
	user := uuid.New()
	id := "chest"
	weight, meters := 52.5, 120.5
	reps, seconds := 8, 40
	timestamp := time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)
	full := dailylog.Workout{
		UserID: user, LocalID: 77, Date: "2026-12-01", DurationMin: 45, UpdatedAt: timestamp, DeletedAt: &timestamp,
		MuscleGroups: []dailylog.MuscleGroup{{ID: "chest", Name: "Грудь", Emoji: "🫁", SortOrder: 10}},
		Exercises:    []dailylog.Exercise{{Name: "Press", MuscleGroup: "Руки", MuscleGroupID: &id, Equipment: "barbell", Kind: "strength", SupersetID: uuid.NewString(), Sets: []dailylog.SetLog{{SetType: "WARMUP", RIR: new(3), WeightKg: &weight, Reps: &reps, Seconds: &seconds, Meters: &meters}}}},
	}
	for _, tc := range []struct {
		name  string
		input []dailylog.Workout
		want  string
	}{
		{"populated", []dailylog.Workout{full}, `[{"local_id":77,"date":"2026-12-01","duration_min":45,"exercises":[{"name":"Press","muscle_group":"Руки","equipment":"barbell","kind":"strength","sets":[{"weight_kg":52.5,"reps":8,"seconds":40,"meters":120.5}]}],"updated_at":"2026-12-01T10:00:00.123456Z","deleted_at":"2026-12-01T10:00:00.123456Z"}]`},
		{"nil outer", nil, `[]`},
		{"empty outer", []dailylog.Workout{}, `[]`},
		{"nil exercises", []dailylog.Workout{{LocalID: 1, UpdatedAt: timestamp}}, `[{"local_id":1,"date":"","duration_min":0,"exercises":null,"updated_at":"2026-12-01T10:00:00.123456Z"}]`},
		{"empty exercises", []dailylog.Workout{{LocalID: 1, UpdatedAt: timestamp, Exercises: []dailylog.Exercise{}}}, `[{"local_id":1,"date":"","duration_min":0,"exercises":[],"updated_at":"2026-12-01T10:00:00.123456Z"}]`},
		{"nil and empty sets", []dailylog.Workout{{UpdatedAt: timestamp, Exercises: []dailylog.Exercise{{Name: "nil"}, {Name: "empty", Sets: []dailylog.SetLog{}}}}}, `[{"local_id":0,"date":"","duration_min":0,"exercises":[{"name":"nil","muscle_group":"","equipment":"","kind":"","sets":null},{"name":"empty","muscle_group":"","equipment":"","kind":"","sets":[]}],"updated_at":"2026-12-01T10:00:00.123456Z"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := json.Marshal(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			data := &fakeMCPData{workouts: tc.input}
			verifier := fakeMCPVerifier{"projection": &mcpauth.TokenInfo{Scopes: []string{"workouts:read"}, Expiration: time.Now().Add(time.Hour), UserID: user.String(), Extra: map[string]any{"nutrigrid_user_id": user.String()}}}
			server := newMCPTestHTTPServer(t, data, verifier)
			defer server.Close()
			session := connectMCPTestClient(t, server.URL+"/mcp", "projection")
			defer session.Close()
			tools, err := session.ListTools(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			names := []string{}
			for _, tool := range tools.Tools {
				names = append(names, tool.Name)
				wire, err := json.Marshal(tool)
				if err != nil {
					t.Fatal(err)
				}
				var object map[string]json.RawMessage
				if err := json.Unmarshal(wire, &object); err != nil {
					t.Fatal(err)
				}
				if _, present := object["outputSchema"]; present && (tool.Name == "get_workouts_by_date" || tool.Name == "get_latest_weight" || tool.Name == "get_meals_by_date") {
					t.Fatalf("unexpected outputSchema: %s", wire)
				}
			}
			sort.Strings(names)
			if !reflect.DeepEqual(names, []string{"get_exercise_progress", "get_latest_weight", "get_latest_workout", "get_meals_by_date", "get_muscle_group_volume", "get_personal_records", "get_recent_workouts", "get_workout_analysis", "get_workouts_by_date", "get_workouts_by_period"}) {
				t.Fatal(names)
			}
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_workouts_by_date", Arguments: map[string]any{"date": "2026-12-01"}})
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError {
				t.Fatalf("tool error: %+v", result)
			}
			body, err := json.Marshal(result.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			assertLegacyJSON(t, body, tc.want)
			if len(result.Content) != 1 {
				t.Fatalf("unexpected content: %+v", result.Content)
			}
			text, ok := result.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("unexpected content type %T", result.Content[0])
			}
			assertLegacyJSON(t, []byte(text.Text), tc.want)
			after, err := json.Marshal(data.workouts)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatalf("projection mutated source: before %s after %s", before, after)
			}
		})
	}
}

func assertLegacyJSON(t *testing.T, body []byte, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(body, &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("legacy JSON mismatch\n got %s\nwant %s", body, want)
	}
}
