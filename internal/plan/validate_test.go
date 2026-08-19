package plan

import (
	"strings"
	"testing"
	"time"
)

// dayPlan builds a Day whose (non-conditional) meals sum exactly to
// totalKcal, optionally with one extra conditional (training-only) meal
// that must be excluded from the sum.
func dayPlan(date string, totalKcal, extraConditionalKcal int) Day {
	meals := []Meal{
		{Title: "Приём", Items: []string{"еда"}, Kcal: totalKcal},
	}
	if extraConditionalKcal > 0 {
		meals = append(meals, Meal{
			Title:     "Доп. приём",
			Items:     []string{"батончик"},
			Kcal:      extraConditionalKcal,
			Condition: "только в тренировочный день",
		})
	}
	return Day{Date: date, Meals: meals, TotalKcal: totalKcal, TotalProteinG: 150}
}

// weekDays builds 7 consecutive Days starting at weekStart, one per element
// of totals.
func weekDays(weekStart string, totals [7]int) []Day {
	start, _ := time.Parse("2006-01-02", weekStart)
	days := make([]Day, 7)
	for i, kcal := range totals {
		days[i] = dayPlan(start.AddDate(0, 0, i).Format("2006-01-02"), kcal, 0)
	}
	return days
}

// basePlan is a valid week centered on a single rest-day kcal number
// (2178), targets a tight range around it, and no conditional meals — the
// baseline every test below mutates.
func basePlan() WeekPlan {
	return WeekPlan{
		WeekStart: "2026-08-10",
		Targets: Targets{
			KcalMin: 2100, KcalMax: 2250,
			ProteinMin: 140, ProteinMax: 180,
			FatMin: 50, FatMax: 90,
			CarbsMin: 150, CarbsMax: 250,
		},
		Days: weekDays("2026-08-10", [7]int{2178, 2178, 2178, 2178, 2178, 2178, 2178}),
	}
}

func TestValidate_Valid(t *testing.T) {
	if err := Validate(basePlan()); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestValidate_TrainingDayWithinWidenedSlack(t *testing.T) {
	// Targets stays anchored around the rest-day goal (2178, as a model
	// might reasonably produce when it doesn't widen the range enough on
	// its own); a training day at 2450 sits outside kcal_max (2250) but
	// within the widened totalSlack (300). This is exactly the scenario
	// totalSlack was widened from 120 to absorb — see the comment in
	// validate.go.
	wp := basePlan()
	wp.Days = weekDays(wp.WeekStart, [7]int{2178, 2178, 2178, 2178, 2178, 2178, 2450})
	if err := Validate(wp); err != nil {
		t.Fatalf("Validate() = %v, want nil (training day within widened slack)", err)
	}
}

func TestValidate_WildlyOffDayStillRejected(t *testing.T) {
	// The widened slack must not swallow genuinely broken plans — a day
	// nowhere near either the rest-day or training-day goal still fails.
	wp := basePlan()
	wp.Days = weekDays(wp.WeekStart, [7]int{2178, 2178, 2178, 2178, 2178, 2178, 1200})
	if err := Validate(wp); err == nil {
		t.Fatal("Validate() = nil, want error for a day wildly outside targets")
	}
}

func TestValidate_ConditionalMealExcludedFromSum(t *testing.T) {
	wp := basePlan()
	days := weekDays(wp.WeekStart, [7]int{2178, 2178, 2178, 2178, 2178, 2178, 2178})
	days[6] = dayPlan(days[6].Date, 2178, 300) // + a training-only 300 kcal extra
	wp.Days = days
	if err := Validate(wp); err != nil {
		t.Fatalf("Validate() = %v, want nil (conditional meal excluded from total_kcal sum)", err)
	}
}

func TestValidate_Errors(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(wp WeekPlan) WeekPlan
		wantErr string
	}{
		{
			name: "bad week_start",
			mutate: func(wp WeekPlan) WeekPlan {
				wp.WeekStart = "not-a-date"
				return wp
			},
			wantErr: "week_start",
		},
		{
			name: "wrong day count",
			mutate: func(wp WeekPlan) WeekPlan {
				wp.Days = wp.Days[:6]
				return wp
			},
			wantErr: "expected 7 days",
		},
		{
			name: "inverted targets range",
			mutate: func(wp WeekPlan) WeekPlan {
				wp.Targets.KcalMax = wp.Targets.KcalMin - 1
				return wp
			},
			wantErr: "targets.kcal invalid",
		},
		{
			name: "day out of sequence",
			mutate: func(wp WeekPlan) WeekPlan {
				wp.Days[3].Date = "2099-01-01"
				return wp
			},
			wantErr: "expected date",
		},
		{
			name: "meals sum mismatch beyond per-day slack",
			mutate: func(wp WeekPlan) WeekPlan {
				wp.Days[0].Meals[0].Kcal = wp.Days[0].TotalKcal + 200
				return wp
			},
			wantErr: "meals sum",
		},
		{
			name: "negative meal kcal",
			mutate: func(wp WeekPlan) WeekPlan {
				wp.Days[0].Meals[0].Kcal = -1
				return wp
			},
			wantErr: "negative kcal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.mutate(basePlan()))
			if err == nil {
				t.Fatalf("Validate() = nil, want error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}
