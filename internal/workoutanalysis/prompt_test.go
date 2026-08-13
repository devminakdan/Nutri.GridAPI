package workoutanalysis

import (
	"encoding/json"
	"strings"
	"testing"
)

func f64(v float64) *float64 { return &v }
func i(v int) *int           { return &v }

func TestFormatSet(t *testing.T) {
	tests := []struct {
		name string
		set  SetLog
		want string
	}{
		{
			name: "weight and reps",
			set:  SetLog{WeightKg: f64(60), Reps: i(8)},
			want: "60.0 кг, 8 повт.",
		},
		{
			name: "reps only",
			set:  SetLog{Reps: i(15)},
			want: "15 повт.",
		},
		{
			name: "time only",
			set:  SetLog{Seconds: i(45)},
			want: "45 с",
		},
		{
			name: "time and distance",
			set:  SetLog{Seconds: i(300), Meters: f64(1000)},
			want: "300 с, 1000 м",
		},
		{
			name: "no fields populated",
			set:  SetLog{},
			want: "—",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatSet(tt.set); got != tt.want {
				t.Errorf("formatSet(%+v) = %q, want %q", tt.set, got, tt.want)
			}
		})
	}
}

func TestFormatSets(t *testing.T) {
	tests := []struct {
		name string
		sets []SetLog
		want string
	}{
		{
			name: "empty",
			sets: nil,
			want: "нет данных",
		},
		{
			name: "multiple sets joined",
			sets: []SetLog{
				{WeightKg: f64(60), Reps: i(8)},
				{WeightKg: f64(60), Reps: i(7)},
			},
			want: "60.0 кг, 8 повт.; 60.0 кг, 7 повт.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatSets(tt.sets); got != tt.want {
				t.Errorf("formatSets() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildUserPrompt(t *testing.T) {
	req := Request{
		Date:        "2026-08-13",
		DurationMin: 54,
		Exercises: []Exercise{
			{
				Name:        "Жим лёжа",
				MuscleGroup: "CHEST",
				Equipment:   "BARBELL",
				Kind:        "WEIGHT_REPS",
				Sets: []SetLog{
					{WeightKg: f64(60), Reps: i(8)},
					{WeightKg: f64(60), Reps: i(7)},
				},
				History: []Session{
					{Date: "2026-08-06", Sets: []SetLog{{WeightKg: f64(57.5), Reps: i(8)}}},
					{Date: "2026-07-30", Sets: []SetLog{{WeightKg: f64(55), Reps: i(8)}}},
				},
			},
			{
				Name:        "Планка",
				MuscleGroup: "CORE",
				Equipment:   "BODYWEIGHT",
				Kind:        "TIME",
				Sets:        []SetLog{{Seconds: i(60)}},
				History:     nil, // first time doing this exercise
			},
		},
	}

	got := BuildUserPrompt(req)

	wantContains := []string{
		"2026-08-13",
		"54 мин",
		"Жим лёжа",
		"CHEST",
		"BARBELL",
		"WEIGHT_REPS",
		"60.0 кг, 8 повт.",
		"2026-08-06",
		"57.5 кг, 8 повт.",
		"Планка",
		"60 с",
		"нет прошлых тренировок", // exercise with empty History
	}
	for _, want := range wantContains {
		if !strings.Contains(got, want) {
			t.Errorf("BuildUserPrompt() missing %q in:\n%s", want, got)
		}
	}
}

func TestBuildUserPromptEmptyExercises(t *testing.T) {
	req := Request{Date: "2026-08-13", DurationMin: 10}
	got := BuildUserPrompt(req)
	if got == "" {
		t.Fatal("BuildUserPrompt() returned empty string for empty exercises")
	}
}

func TestResponseSchema(t *testing.T) {
	schema := ResponseSchema()

	buf, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(buf, &decoded); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	if decoded["type"] != "object" {
		t.Errorf("schema type = %v, want object", decoded["type"])
	}
	props, ok := decoded["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties missing or wrong type: %#v", decoded["properties"])
	}

	verdict, ok := props["verdict"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties.verdict missing or wrong type: %#v", props["verdict"])
	}
	if verdict["type"] != "string" {
		t.Errorf("verdict.type = %v, want string", verdict["type"])
	}
	if maxLen, ok := verdict["maxLength"].(float64); !ok || int(maxLen) != VerdictMaxLen {
		t.Errorf("verdict.maxLength = %v, want %d", verdict["maxLength"], VerdictMaxLen)
	}

	notes, ok := props["notes"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties.notes missing or wrong type: %#v", props["notes"])
	}
	if notes["type"] != "array" {
		t.Errorf("notes.type = %v, want array", notes["type"])
	}
	if maxItems, ok := notes["maxItems"].(float64); !ok || int(maxItems) != MaxNotes {
		t.Errorf("notes.maxItems = %v, want %d", notes["maxItems"], MaxNotes)
	}

	required, ok := decoded["required"].([]any)
	if !ok || len(required) != 2 {
		t.Fatalf("schema required = %v, want [verdict notes]", decoded["required"])
	}
	got := map[string]bool{}
	for _, r := range required {
		got[r.(string)] = true
	}
	if !got["verdict"] || !got["notes"] {
		t.Errorf("schema required = %v, want both verdict and notes", decoded["required"])
	}
}
