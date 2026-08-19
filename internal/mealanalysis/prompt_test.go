package mealanalysis

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMealLabel(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"BREAKFAST", "завтрак"},
		{"LUNCH", "обед"},
		{"DINNER", "ужин"},
		{"SNACK", "перекус"},
		{"lunch", "обед"},                        // case-insensitive
		{"SECOND_BREAKFAST", "second_breakfast"}, // unknown: passthrough lowercased, not a crash
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := mealLabel(tt.in); got != tt.want {
				t.Errorf("mealLabel(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestBuildUserPrompt(t *testing.T) {
	req := Request{
		Date: "2026-08-13",
		Meal: "LUNCH",
		Items: []Item{
			{Name: "Гречка отварная", Grams: 180, Kcal: 238, ProteinG: 8.1, FatG: 2.0, CarbsG: 45.0},
			{Name: "Курица гриль", Grams: 120, Kcal: 200, ProteinG: 30, FatG: 8, CarbsG: 0, IsEstimate: true},
		},
		MealTotals: Totals{Kcal: 438, ProteinG: 38.1, FatG: 10, CarbsG: 45},
		DayTotals:  Totals{Kcal: 1450, ProteinG: 90, FatG: 45, CarbsG: 160},
		DayGoal:    Totals{Kcal: 2178, ProteinG: 163, FatG: 65, CarbsG: 218},
	}

	got := BuildUserPrompt(req)

	wantContains := []string{
		"обед",       // translated meal label
		"2026-08-13", // date, appears at least for the meal header
		"Гречка отварная",
		"Курица гриль",
		"(оценка по фото)",     // only the second item is an estimate
		"438",                  // meal total kcal
		"1450",                 // day total kcal
		"2178",                 // day goal kcal
		"Сегодня день отдыха.", // req leaves IsTrainingDay/WasTrainingYesterday
		"Вчера был день отдыха.", // at their zero value (false, false)
	}
	for _, want := range wantContains {
		if !strings.Contains(got, want) {
			t.Errorf("BuildUserPrompt() missing %q in:\n%s", want, got)
		}
	}

	// The first item is not an estimate — its line must not be tagged as one.
	// (Only check the substring immediately after that item's name, not the
	// whole prompt, since the second item legitimately contains the tag.)
	lines := strings.Split(got, "\n")
	found := false
	for _, line := range lines {
		if strings.Contains(line, "Гречка отварная") {
			found = true
			if strings.Contains(line, "оценка по фото") {
				t.Errorf("non-estimate item line wrongly tagged as estimate: %q", line)
			}
		}
	}
	if !found {
		t.Fatalf("could not find the Гречка отварная line in prompt")
	}
}

func TestBuildUserPromptEmptyItems(t *testing.T) {
	// Handler validation rejects empty items before this is ever called, but
	// the prompt builder itself should not panic on an empty slice.
	req := Request{Date: "2026-08-13", Meal: "SNACK"}
	got := BuildUserPrompt(req)
	if got == "" {
		t.Fatal("BuildUserPrompt() returned empty string for empty items")
	}
}

func TestBuildUserPromptDayType(t *testing.T) {
	// IsTrainingDay/WasTrainingYesterday describe the analyzed day (req.Date),
	// not the real current date — the rendered lines must reflect exactly
	// what was passed in, for all four combinations.
	tests := []struct {
		name                 string
		isTrainingDay        bool
		wasTrainingYesterday bool
		wantToday            string
		wantYesterday        string
	}{
		{
			name:          "training today, training yesterday",
			isTrainingDay: true, wasTrainingYesterday: true,
			wantToday: "Сегодня тренировочный день.", wantYesterday: "Вчера был тренировочный день.",
		},
		{
			name:          "training today, rest yesterday",
			isTrainingDay: true, wasTrainingYesterday: false,
			wantToday: "Сегодня тренировочный день.", wantYesterday: "Вчера был день отдыха.",
		},
		{
			name:          "rest today, training yesterday",
			isTrainingDay: false, wasTrainingYesterday: true,
			wantToday: "Сегодня день отдыха.", wantYesterday: "Вчера был тренировочный день.",
		},
		{
			name:          "rest today, rest yesterday",
			isTrainingDay: false, wasTrainingYesterday: false,
			wantToday: "Сегодня день отдыха.", wantYesterday: "Вчера был день отдыха.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := Request{
				Date:                 "2026-08-18",
				Meal:                 "LUNCH",
				IsTrainingDay:        tt.isTrainingDay,
				WasTrainingYesterday: tt.wasTrainingYesterday,
			}
			got := BuildUserPrompt(req)
			if !strings.Contains(got, tt.wantToday) {
				t.Errorf("BuildUserPrompt() missing %q in:\n%s", tt.wantToday, got)
			}
			if !strings.Contains(got, tt.wantYesterday) {
				t.Errorf("BuildUserPrompt() missing %q in:\n%s", tt.wantYesterday, got)
			}
		})
	}
}

func TestSystemPromptMentionsDayType(t *testing.T) {
	// Guards the acceptance-criterion-5 instruction: the model must be told
	// not to flag deviations that are explained by day type (e.g. lower
	// carbs on a rest day). This can't verify prompt *quality*, only that
	// the guidance text is actually present in the system prompt.
	//
	// The prompt constant is hard-wrapped for source readability, so a
	// phrase can straddle a literal newline (e.g. "не считай\nнедостатком")
	// — normalize whitespace before matching so the test doesn't depend on
	// exactly where each line happens to break.
	sp := strings.Join(strings.Fields(SystemPrompt()), " ")
	for _, want := range []string{"тип дня", "не считай недостатком"} {
		if !strings.Contains(sp, want) {
			t.Errorf("SystemPrompt() missing day-type guidance substring %q", want)
		}
	}
}

func TestResponseSchema(t *testing.T) {
	schema := ResponseSchema()

	// Round-trip through JSON like the gemini client's toSchema does, and
	// check the shape a caller actually depends on.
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
	comment, ok := props["comment"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties.comment missing or wrong type: %#v", props["comment"])
	}
	if comment["type"] != "string" {
		t.Errorf("comment.type = %v, want string", comment["type"])
	}
	if maxLen, ok := comment["maxLength"].(float64); !ok || int(maxLen) != CommentMaxLen {
		t.Errorf("comment.maxLength = %v, want %d", comment["maxLength"], CommentMaxLen)
	}

	required, ok := decoded["required"].([]any)
	if !ok || len(required) != 1 || required[0] != "comment" {
		t.Errorf("schema required = %v, want [comment]", decoded["required"])
	}
}
