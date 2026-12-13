package dailylog

import (
	"errors"
	"github.com/google/uuid"
)

const FailedAttempt = "FAILED_ATTEMPT"

var ErrTrainingOptions = errors.New("invalid superset, set type or RIR")

// Pair keys are scoped to a single workout. The client omits the key if only
// one exercise has a result, since the wire payload excludes unfinished sets.
func validateTrainingOptions(rows []Workout) error {
	for _, row := range rows {
		counts := make(map[string]int)
		for _, e := range row.Exercises {
			if e.SupersetID != "" {
				key, err := uuid.Parse(e.SupersetID)
				if err != nil || key == uuid.Nil || key.String() != e.SupersetID || len(e.Sets) == 0 {
					return ErrTrainingOptions
				}
				counts[e.SupersetID]++
			}
			for _, set := range e.Sets {
				switch set.SetType {
				case FailedAttempt:
					if e.Kind != "WEIGHT_REPS" || set.WeightKg == nil || *set.WeightKg <= 0 ||
						set.Reps == nil || *set.Reps != 0 || set.RIR != nil || set.Seconds != nil || set.Meters != nil {
						return ErrTrainingOptions
					}
				case "", "WORK", "WARMUP", "FAILURE":
				default:
					return ErrTrainingOptions
				}
				if r := set.RIR; r != nil && (*r < 0 || *r > 5 || (set.SetType == "FAILURE" && *r != 0)) {
					return ErrTrainingOptions
				}
			}
		}
		for _, count := range counts {
			if count != 2 {
				return ErrTrainingOptions
			}
		}
	}
	return nil
}
