package dailylog

import (
	"encoding/json"
	"strings"
	"testing"
)

func str(s string) *string { return &s }

func TestResolveMuscleGroups(t *testing.T) {
	for _, tc := range []struct {
		legacy  string
		id      *string
		want    string
		invalid bool
	}{
		{" ГРУДЬ ", nil, "chest", false}, {"\tFULL_BODY\n", nil, "full_body", false},
		{"все тело", nil, "full_body", false}, {"full body", nil, "full_body", false},
		{"Бицепс", nil, "", false}, {"arms", str("chest"), "chest", false},
		{"chest", str(""), "", true}, {"chest", str("CHEST"), "", true}, {"chest", str(" chest "), "", true},
	} {
		got, err := ResolveMuscleGroup(Exercise{MuscleGroup: tc.legacy, MuscleGroupID: tc.id})
		if got != tc.want || (err != nil) != tc.invalid {
			t.Fatalf("%+v: %s %v", tc, got, err)
		}
	}
	for id, name := range muscleGroupNames {
		for _, s := range []string{id, name, strings.ToUpper(name)} {
			got, err := ResolveMuscleGroup(Exercise{MuscleGroup: s})
			if err != nil || got != id {
				t.Fatalf("%s: %s %v", s, got, err)
			}
		}
	}
}

func TestNullableID(t *testing.T) {
	for _, s := range []string{`{}`, `{"muscle_group_id":null}`} {
		var e Exercise
		if err := json.Unmarshal([]byte(s), &e); err != nil || e.MuscleGroupID != nil {
			t.Fatal(s, err)
		}
	}
	var e Exercise
	if json.Unmarshal([]byte(`{"muscle_group_id":1}`), &e) == nil {
		t.Fatal("numeric ID accepted")
	}
	err := ValidateWorkoutGroups([]Workout{{}, {Exercises: []Exercise{{MuscleGroupID: str("")}}}})
	if err == nil || err.Error() != "unknown muscle_group_id:  (workouts[1].exercises[0])" {
		t.Fatal(err)
	}
}

// Expectations are independent of the runtime map and match the agreed catalog.
func TestLegacyMuscleGroupCatalogCompatibility(t *testing.T) {
	cases := []struct{ id, name string }{
		{"chest", "Грудь"}, {"back", "Спина"}, {"legs", "Ноги"}, {"shoulders", "Плечи"},
		{"arms", "Руки"}, {"core", "Кор"}, {"full_body", "Всё тело"}, {"cardio", "Кардио"},
	}
	if len(muscleGroupNames) != len(cases) {
		t.Fatalf("unexpected canonical groups: %v", muscleGroupNames)
	}
	for _, tc := range cases {
		if muscleGroupNames[tc.id] != tc.name {
			t.Errorf("canonical %s=%q want %q", tc.id, muscleGroupNames[tc.id], tc.name)
		}
		for _, label := range []string{tc.id, strings.ToUpper(tc.id), tc.name, strings.ToUpper(tc.name), " \t" + strings.ToLower(tc.name) + "\n "} {
			id, err := ResolveMuscleGroup(Exercise{MuscleGroup: label})
			if err != nil || id != tc.id {
				t.Errorf("%q resolved to %q, %v; want %q", label, id, err, tc.id)
			}
		}
	}
	for _, tc := range []struct{ label, want string }{
		{"Пресс", "core"}, {" ПРЕСС ", "core"}, {"кор", "core"}, {"\tКОР\n", "core"},
		{"все тело", "full_body"}, {" ВСЕ ТЕЛО ", "full_body"}, {" full BODY ", "full_body"},
		{"unknown", ""}, {"Бицепс", ""}, {"", ""},
	} {
		got, err := ResolveMuscleGroup(Exercise{MuscleGroup: tc.label})
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q %v, want %q", tc.label, got, err, tc.want)
		}
	}
}
