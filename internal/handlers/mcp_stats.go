package handlers

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type workoutTotals struct {
	FailedAttempts int     `json:"failed_attempts"`
	Sets           int     `json:"set_count"`
	Working        int     `json:"working_sets"`
	Reps           int     `json:"total_reps"`
	Volume         float64 `json:"volume_kg"`
	WorkingVolume  float64 `json:"working_volume_kg"`
}

func muscleID(e dailylog.Exercise) string {
	if id, _ := dailylog.ResolveMuscleGroup(e); id != "" {
		return id
	}
	if name := normalized(e.MuscleGroup); name != "" {
		return name
	}
	return "unknown"
}

func (t *workoutTotals) add(e dailylog.Exercise) {
	strength := muscleID(e) != "cardio" && !strings.EqualFold(e.Kind, "TIME_DISTANCE")
	for _, s := range e.Sets {
		if s.SetType == dailylog.FailedAttempt {
			t.FailedAttempts++
			continue
		}
		t.Sets++
		var volume float64
		if s.Reps != nil && *s.Reps > 0 {
			t.Reps += *s.Reps
			if s.WeightKg != nil && *s.WeightKg > 0 {
				volume = *s.WeightKg * float64(*s.Reps)
			}
		}
		t.Volume += volume
		if strength && s.SetType != "WARMUP" {
			t.Working++
			t.WorkingVolume += volume
		}
	}
}

type groupVolume struct {
	Group string `json:"muscle_group"`
	workoutTotals
}
type volumeResult struct {
	historyDates
	Sessions int           `json:"workout_count"`
	Groups   []groupVolume `json:"groups"`
}

func (h historyTools) volume(ctx context.Context, uid uuid.UUID, in historyDates) (volumeResult, error) {
	q, err := in.query()
	if err != nil {
		return volumeResult{}, err
	}
	out := volumeResult{historyDates: in, Groups: []groupVolume{}}
	groups := map[string]*groupVolume{}
	err = h.visit(ctx, uid, q, func(w dailylog.Workout) {
		out.Sessions++
		for _, e := range w.Exercises {
			if len(e.Sets) == 0 {
				continue
			}
			id := muscleID(e)
			if groups[id] == nil {
				groups[id] = &groupVolume{Group: id}
			}
			groups[id].add(e)
		}
	})
	for _, v := range groups {
		out.Groups = append(out.Groups, *v)
	}
	slices.SortFunc(out.Groups, func(a, b groupVolume) int { return cmp.Compare(a.Group, b.Group) })
	return out, err
}

// Workout snapshots have no durable exercise ID. Equipment and kind distinguish
// variants with the same name. Historical muscle group edits don't split a lift.
type exerciseRef struct {
	Name      string `json:"name"`
	Equipment string `json:"equipment"`
	Kind      string `json:"kind"`
}

func ref(e dailylog.Exercise) exerciseRef { return exerciseRef{e.Name, e.Equipment, e.Kind} }
func (r exerciseRef) key() exerciseRef {
	return exerciseRef{normalized(r.Name), normalized(r.Equipment), normalized(r.Kind)}
}
func compareExercise(a, b exerciseRef) int {
	a, b = a.key(), b.key()
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Equipment, b.Equipment), cmp.Compare(a.Kind, b.Kind))
}

// Match Android BestSet: load precedes repetitions. A timed hold and a
// time-distance event have different primary metrics.
func score(kind string, s dailylog.SetLog) (float64, int) {
	if s.SetType == dailylog.FailedAttempt {
		return 0, 0
	}
	switch strings.ToUpper(kind) {
	case "TIME":
		if s.Seconds != nil {
			return float64(*s.Seconds), 0
		}
	case "TIME_DISTANCE":
		if s.Meters != nil {
			return *s.Meters, 0
		}
	case "REPS":
		if s.Reps != nil {
			return float64(*s.Reps), 0
		}
	default:
		if s.WeightKg != nil && s.Reps != nil && *s.Reps > 0 {
			return *s.WeightKg, *s.Reps
		}
	}
	return 0, 0
}
func better(kind string, s dailylog.SetLog, old *dailylog.SetLog) bool {
	v, reps := score(kind, s)
	if v <= 0 {
		return false
	}
	if old == nil {
		return true
	}
	prev, n := score(kind, *old)
	return v > prev || v == prev && reps > n
}

type personalRecord struct {
	exerciseRef
	sessionInfo
	Best dailylog.SetLog `json:"best_set"`
}

// Keep the most recent occurrence on ties, since visits are newest first.
func updateRecord(old *personalRecord, info sessionInfo, e dailylog.Exercise) *personalRecord {
	var best *dailylog.SetLog
	if old != nil {
		best = &old.Best
	}
	for _, set := range e.Sets {
		if better(e.Kind, set, best) {
			old = &personalRecord{ref(e), info, set}
			best = &old.Best
		}
	}
	return old
}

func matchesName(name, query string) bool {
	for _, word := range strings.Fields(query) {
		if !strings.Contains(name, word) {
			return false
		}
	}
	return true
}

type recordsResult struct {
	Records    []personalRecord `json:"records"`
	NextOffset *int             `json:"next_offset,omitempty"`
}

func (h historyTools) records(ctx context.Context, uid uuid.UUID, in recordInput) (recordsResult, error) {
	if in.Offset < 0 {
		return recordsResult{}, errors.New("offset must be non-negative")
	}
	query := normalized(in.Name)
	best := map[exerciseRef]*personalRecord{}
	err := h.visit(ctx, uid, dailylog.HistoryQuery{}, func(w dailylog.Workout) {
		for _, e := range w.Exercises {
			k := ref(e).key()
			if !matchesName(k.Name, query) {
				continue
			}
			if result := updateRecord(best[k], sessionInfo{w.LocalID, w.Date}, e); result != nil {
				best[k] = result
			}
		}
	})
	if err != nil {
		return recordsResult{}, err
	}
	items := make([]personalRecord, 0, len(best))
	for _, r := range best {
		items = append(items, *r)
	}
	slices.SortFunc(items, func(a, b personalRecord) int { return compareExercise(a.exerciseRef, b.exerciseRef) })
	out := recordsResult{Records: items[min(len(items), in.Offset):]}
	const pageSize = 50
	if len(out.Records) > pageSize {
		out.Records = out.Records[:pageSize]
		out.NextOffset = new(in.Offset + pageSize)
	}
	return out, nil
}

type performance struct {
	sessionInfo
	workoutTotals
	Best       *dailylog.SetLog  `json:"best_set,omitempty"`
	SetsLogged []dailylog.SetLog `json:"sets,omitempty"`
}

func (p *performance) addExercise(e dailylog.Exercise, includeSets bool) {
	p.add(e)
	if includeSets {
		p.SetsLogged = append(p.SetsLogged, e.Sets...)
	}
	for _, s := range e.Sets {
		if better(e.Kind, s, p.Best) {
			p.Best = &s
		}
	}
}

type change struct {
	Weight    *float64 `json:"best_weight_kg,omitempty"`
	Reps      *int     `json:"best_set_reps,omitempty"`
	Seconds   *int     `json:"best_seconds,omitempty"`
	Meters    *float64 `json:"best_meters,omitempty"`
	TotalReps int      `json:"total_reps"`
	Volume    float64  `json:"volume_kg"`
	Working   int      `json:"working_sets"`
}

func difference(now, prev performance) *change {
	d := &change{TotalReps: now.Reps - prev.Reps, Volume: now.Volume - prev.Volume, Working: now.Working - prev.Working}
	a, b := now.Best, prev.Best
	if a != nil && b != nil {
		if a.WeightKg != nil && b.WeightKg != nil {
			d.Weight = new(*a.WeightKg - *b.WeightKg)
		}
		if a.Reps != nil && b.Reps != nil {
			d.Reps = new(*a.Reps - *b.Reps)
		}
		if a.Seconds != nil && b.Seconds != nil {
			d.Seconds = new(*a.Seconds - *b.Seconds)
		}
		if a.Meters != nil && b.Meters != nil {
			d.Meters = new(*a.Meters - *b.Meters)
		}
	}
	return d
}

const historyDepth = 5

type exerciseTrend struct {
	exerciseRef
	Current        performance     `json:"current"`
	Previous       []performance   `json:"previous"`
	Delta          *change         `json:"change_vs_previous,omitempty"`
	PreviousRecord *personalRecord `json:"previous_record,omitempty"`
	NewRecord      bool            `json:"new_record"`
}

func (t *exerciseTrend) finish() {
	if len(t.Previous) > 0 {
		t.Delta = difference(t.Current, t.Previous[0])
	}
	if t.PreviousRecord != nil && t.Current.Best != nil {
		t.NewRecord = better(t.Kind, *t.Current.Best, &t.PreviousRecord.Best)
	}
}

type analysisResult struct {
	Workout     *workoutDetails  `json:"workout"`
	Comparisons []*exerciseTrend `json:"comparisons"`
}

func (h historyTools) analysis(ctx context.Context, uid uuid.UUID, _ noArgs) (analysisResult, error) {
	out := analysisResult{Comparisons: []*exerciseTrend{}}
	trends := map[exerciseRef]*exerciseTrend{}
	// Scan once in reverse chronological order. Keep at most five prior summaries
	// per current exercise and only its best result from the rest of the log.
	err := h.visit(ctx, uid, dailylog.HistoryQuery{}, func(w dailylog.Workout) {
		current := out.Workout == nil
		if current {
			out.Workout = new(details(w))
		}
		info := sessionInfo{w.LocalID, w.Date}
		for _, e := range w.Exercises {
			if len(e.Sets) == 0 {
				continue
			}
			key := ref(e).key()
			t := trends[key]
			if current {
				if t == nil {
					t = &exerciseTrend{exerciseRef: ref(e), Current: performance{sessionInfo: info}, Previous: []performance{}}
					trends[key] = t
					out.Comparisons = append(out.Comparisons, t)
				}
				t.Current.addExercise(e, false)
				continue
			}
			if t == nil {
				continue
			}
			appendSession(&t.Previous, info, e, false)
			t.PreviousRecord = updateRecord(t.PreviousRecord, info, e)
		}
	})
	for _, t := range out.Comparisons {
		t.finish()
	}
	return out, err
}

// Multiple entries for the same exercise in a session count as one visit.
func appendSession(rows *[]performance, info sessionInfo, e dailylog.Exercise, withSets bool) {
	n := len(*rows)
	if n == 0 || (*rows)[n-1].LocalID != info.LocalID {
		if n >= historyDepth {
			return
		}
		*rows = append(*rows, performance{sessionInfo: info})
	}
	(*rows)[len(*rows)-1].addExercise(e, withSets)
}

type exerciseProgress struct {
	exerciseRef
	Sessions []performance `json:"sessions"`
	Delta    *change       `json:"change_vs_previous,omitempty"`
}
type progressResult struct {
	Matches []*exerciseProgress `json:"matches"`
}

func (h historyTools) progress(ctx context.Context, uid uuid.UUID, in exerciseInput) (progressResult, error) {
	name, equipment, kind := normalized(in.Name), normalized(in.Equipment), normalized(in.Kind)
	if name == "" {
		return progressResult{}, errors.New("exercise_name is required")
	}
	const maxVariants = 10
	byKey := map[exerciseRef]*exerciseProgress{}
	exact := false
	err := h.visit(ctx, uid, dailylog.HistoryQuery{}, func(w dailylog.Workout) {
		for _, e := range w.Exercises {
			if len(e.Sets) == 0 {
				continue
			}
			key := ref(e).key()
			if (equipment != "" && equipment != key.Equipment) || (kind != "" && kind != key.Kind) {
				continue
			}
			if key.Name == name && !exact {
				clear(byKey)
				exact = true
			}
			if key.Name != name && (exact || !matchesName(key.Name, name)) {
				continue
			}
			p := byKey[key]
			if p == nil {
				if len(byKey) > maxVariants {
					continue
				}
				p = &exerciseProgress{exerciseRef: ref(e)}
				byKey[key] = p
			}
			appendSession(&p.Sessions, sessionInfo{w.LocalID, w.Date}, e, true)
		}
	})
	if err != nil {
		return progressResult{}, err
	}
	if len(byKey) > maxVariants {
		return progressResult{}, errors.New("more than 10 exercise variants matched. Specify a longer name, equipment or kind")
	}
	out := progressResult{Matches: []*exerciseProgress{}}
	for _, p := range byKey {
		if len(p.Sessions) > 1 {
			p.Delta = difference(p.Sessions[0], p.Sessions[1])
		}
		out.Matches = append(out.Matches, p)
	}
	slices.SortFunc(out.Matches, func(a, b *exerciseProgress) int { return compareExercise(a.exerciseRef, b.exerciseRef) })
	return out, nil
}
