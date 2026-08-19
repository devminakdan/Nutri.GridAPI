package plan

import (
	"strings"
	"testing"
)

func TestBuildUserPrompt(t *testing.T) {
	goalWeight := 72.0
	req := Request{
		WeekStart: "2026-08-10",
		Profile: Profile{
			Sex:              "MALE",
			Age:              32,
			HeightCm:         181,
			WeightKg:         78.4,
			GoalWeightKg:     &goalWeight,
			ActivityFactor:   1.375,
			PaceKgPerWeek:    -0.5,
			KcalGoal:         2178,
			TrainingKcalGoal: 2450,
		},
		TrainingDays: []string{"2026-08-11", "2026-08-13"},
		Weight: []Point{
			{Date: "2026-08-03", Kg: 78.9},
		},
		Nutrition: Nutrition{
			DaysLogged:  6,
			AvgKcal:     2050,
			AvgProteinG: 150,
			AvgFatG:     70,
			AvgCarbsG:   190,
		},
	}

	got := BuildUserPrompt(req)

	wantContains := []string{
		"2026-08-10", // week start, in the opening line
		"MALE",
		"72.0", // goal weight
		"2178", // rest-day kcal goal
		"2450", // training-day kcal goal
		"Тренировочные дни на этой неделе:",
		"2026-08-11",
		"2026-08-13",
		"78.9", // weight history point
		"2050", // nutrition aggregate
	}
	for _, want := range wantContains {
		if !strings.Contains(got, want) {
			t.Errorf("BuildUserPrompt() missing %q in:\n%s", want, got)
		}
	}

	// The two kcal goals must be labeled distinctly, not just both present
	// as bare numbers — otherwise the model has no way to tell which is
	// which.
	restLine, trainLine := "", ""
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "2178") {
			restLine = line
		}
		if strings.Contains(line, "2450") {
			trainLine = line
		}
	}
	if !strings.Contains(restLine, "отдых") {
		t.Errorf("rest-day kcal line not labeled as rest day: %q", restLine)
	}
	if !strings.Contains(trainLine, "тренировоч") {
		t.Errorf("training-day kcal line not labeled as training day: %q", trainLine)
	}
}

func TestBuildUserPromptNoTrainingDays(t *testing.T) {
	// An empty TrainingDays list must not render a dangling/empty header —
	// same "skip the section entirely" convention as the existing
	// weight-history block when there's no data.
	req := Request{
		WeekStart: "2026-08-10",
		Profile:   Profile{KcalGoal: 2178, TrainingKcalGoal: 2450},
	}
	got := BuildUserPrompt(req)
	if strings.Contains(got, "Тренировочные дни") {
		t.Errorf("BuildUserPrompt() rendered a training-days section with an empty list:\n%s", got)
	}
}

func TestBuildUserPromptMinimalRequest(t *testing.T) {
	// Handler validation rejects most of this before it ever reaches here,
	// but the prompt builder itself should not panic on zero-value fields.
	req := Request{WeekStart: "2026-08-10"}
	got := BuildUserPrompt(req)
	if got == "" {
		t.Fatal("BuildUserPrompt() returned empty string for a minimal request")
	}
}

func TestSystemPromptMentionsTrainingDays(t *testing.T) {
	// Guards the acceptance-criterion-6 instruction: the model must be told
	// to use the actual injected training-days list and both kcal numbers,
	// not a hypothetical example. This can't verify prompt *quality*, only
	// that the guidance text is present.
	sp := SystemPrompt()
	for _, want := range []string{"тренировочн", "total_kcal"} {
		if !strings.Contains(sp, want) {
			t.Errorf("SystemPrompt() missing expected guidance substring %q", want)
		}
	}
}
