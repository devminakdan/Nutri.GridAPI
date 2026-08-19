package plan

import (
	"fmt"
	"time"
)

// Validate enforces the invariants the client relies on. Failures come back
// as errors so the worker can either retry once or mark the job failed with
// a message the user can read.
func Validate(p WeekPlan) error {
	weekStart, err := time.Parse("2006-01-02", p.WeekStart)
	if err != nil {
		return fmt.Errorf("week_start: %w", err)
	}
	if len(p.Days) != 7 {
		return fmt.Errorf("expected 7 days, got %d", len(p.Days))
	}
	if p.Targets.KcalMin <= 0 || p.Targets.KcalMax < p.Targets.KcalMin {
		return fmt.Errorf("targets.kcal invalid: [%d..%d]", p.Targets.KcalMin, p.Targets.KcalMax)
	}

	// Kcal bounds may drift a little from the meals-sum because we round to
	// integers per meal; ±40 kcal per day is well below anything the user
	// would notice.
	const perDaySlack = 40
	// The plan is an estimate. Targets are approximate, and cutting a plan
	// because it lands 30 kcal below the min feels arbitrary — allow slack.
	//
	// Widened from 120: a single Targets range now has to cover a week that
	// mixes rest-day and training-day kcal totals, which can legitimately
	// sit a few hundred kcal apart (see Profile.KcalGoal vs
	// TrainingKcalGoal). The prompt asks the model to size kcal_min/kcal_max
	// to span both, but this is still one shared range rather than a
	// genuine per-day-type range, so extra slack absorbs cases where the
	// model anchors the range too tightly around one day type instead of
	// rejecting an otherwise-correct plan.
	const totalSlack = 300

	for i, d := range p.Days {
		want := weekStart.AddDate(0, 0, i).Format("2006-01-02")
		if d.Date != want {
			return fmt.Errorf("day %d: expected date %s, got %s", i, want, d.Date)
		}

		sum := 0
		for _, m := range d.Meals {
			if m.Kcal < 0 {
				return fmt.Errorf("day %d meal %q: negative kcal", i, m.Title)
			}
			// Optional meals are shown separately and MUST NOT be summed
			// into total_kcal — that's a rule the client depends on.
			if m.Condition == "" {
				sum += m.Kcal
			}
		}
		if abs(sum-d.TotalKcal) > perDaySlack {
			return fmt.Errorf("day %d: meals sum %d ≠ total_kcal %d", i, sum, d.TotalKcal)
		}
		if d.TotalKcal+totalSlack < p.Targets.KcalMin || d.TotalKcal-totalSlack > p.Targets.KcalMax {
			return fmt.Errorf(
				"day %d: total_kcal %d out of [%d..%d]",
				i, d.TotalKcal, p.Targets.KcalMin, p.Targets.KcalMax,
			)
		}
	}
	return nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
