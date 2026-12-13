package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type workoutHistoryReader interface {
	VisitWorkouts(context.Context, uuid.UUID, dailylog.HistoryQuery, func(dailylog.Workout)) error
}

func readTool(name, description, scope string) *mcp.Tool {
	return &mcp.Tool{
		Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false), OpenWorldHint: new(false), IdempotentHint: true},
		Meta:        mcp.Meta{"securitySchemes": []any{map[string]any{"type": "oauth2", "scopes": []string{scope}}}},
	}
}

type historyTools struct{ data workoutHistoryReader }
type noArgs struct{}

func addHistoryTool[I, O any](s *mcp.Server, name, desc string, run func(context.Context, uuid.UUID, I) (O, error)) {
	mcp.AddTool(s, readTool(name, desc, mcpScopeWorkouts), func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, O, error) {
		uid, err := mcpPrincipal(ctx, mcpScopeWorkouts)
		if err != nil {
			var empty O
			return nil, empty, err
		}
		out, err := run(ctx, uid, in)
		return nil, out, err
	})
}

func registerWorkoutTools(s *mcp.Server, data workoutHistoryReader) {
	h := historyTools{data}
	addHistoryTool(s, "get_latest_workout", "Get the latest completed workout with every logged set in order. Use when the user does not know the date.", h.latest)
	addHistoryTool(s, "get_recent_workouts", "List recent completed workouts with all sets, newest first. Defaults to five. Continue with next_offset when present.", h.recent)
	addHistoryTool(s, "get_workouts_by_period", "List completed workouts with all sets in an inclusive calendar date range, newest first. Continue with next_offset when present.", h.period)
	addHistoryTool(s, "get_exercise_progress", "Get the five most recent sessions containing a named exercise, with sets and changes since the previous session. Matches words in the name, preferring exact names. Variants are separate.", h.progress)
	addHistoryTool(s, "get_personal_records", "Get all-time best sets, optionally filtered by exercise name. Rank by kg then reps, or by reps, seconds or meters for unweighted activities. Continue with next_offset when present.", h.records)
	addHistoryTool(s, "get_muscle_group_volume", "Sum completed sets, working sets and tonnage by primary muscle group over an inclusive date range. Working sets exclude warm-ups, cardio and time-distance exercises.", h.volume)
	addHistoryTool(s, "get_workout_analysis", "Use for a post-workout review. Returns the latest session, up to five earlier sessions per exercise, changes since last time and all-time record checks. FAILED_ATTEMPT means zero successful reps. Report these separately from completed sets and records.", h.analysis)
}

type historyPage struct {
	Limit  *int `json:"limit,omitempty" jsonschema:"Number of workouts to return (1-20). Defaults to 5."`
	Offset int  `json:"offset,omitempty" jsonschema:"Number of workouts to skip. Defaults to zero."`
}
type historyDates struct {
	Start string `json:"start_date" jsonschema:"First day, YYYY-MM-DD inclusive."`
	End   string `json:"end_date" jsonschema:"Last day, YYYY-MM-DD inclusive."`
}
type periodInput struct {
	historyDates
	historyPage
}
type exerciseInput struct {
	Name      string `json:"exercise_name" jsonschema:"Exercise name or fragment as logged, e.g. жим лёжа."`
	Equipment string `json:"equipment,omitempty" jsonschema:"Optional equipment code from the workout log."`
	Kind      string `json:"kind,omitempty" jsonschema:"Optional exercise kind, e.g. WEIGHT_REPS or REPS."`
}
type recordInput struct {
	Name   string `json:"exercise_name,omitempty" jsonschema:"Optional case-insensitive name or fragment."`
	Offset int    `json:"offset,omitempty" jsonschema:"Number of records to skip. Defaults to zero."`
}

func (d historyDates) query() (dailylog.HistoryQuery, error) {
	for _, v := range []string{d.Start, d.End} {
		if date, err := time.Parse(time.DateOnly, v); err != nil || date.Year() < 1 {
			return dailylog.HistoryQuery{}, errors.New("dates must be valid YYYY-MM-DD calendar dates")
		}
	}
	if d.Start > d.End {
		return dailylog.HistoryQuery{}, errors.New("start_date must be on or before end_date")
	}
	return dailylog.HistoryQuery{StartDate: d.Start, EndDate: d.End}, nil
}

type sessionInfo struct {
	LocalID int64  `json:"local_id"`
	Date    string `json:"date"`
}
type workoutDetails struct {
	sessionInfo
	Duration  int                 `json:"duration_min"`
	Totals    workoutTotals       `json:"totals"`
	Exercises []dailylog.Exercise `json:"exercises"`
}
type latestResult struct {
	Workout *workoutDetails `json:"workout"`
}
type workoutList struct {
	Workouts   []workoutDetails `json:"workouts"`
	NextOffset *int             `json:"next_offset,omitempty"`
}

func details(w dailylog.Workout) workoutDetails {
	out := workoutDetails{sessionInfo: sessionInfo{w.LocalID, w.Date}, Duration: w.DurationMin, Exercises: w.Exercises}
	for _, e := range w.Exercises {
		out.Totals.add(e)
	}
	return out
}

func (h historyTools) visit(ctx context.Context, uid uuid.UUID, q dailylog.HistoryQuery, f func(dailylog.Workout)) error {
	if err := h.data.VisitWorkouts(ctx, uid, q, f); err != nil {
		return errors.New("could not read workout history")
	}
	return nil
}
func (h historyTools) latest(ctx context.Context, uid uuid.UUID, _ noArgs) (latestResult, error) {
	var out latestResult
	err := h.visit(ctx, uid, dailylog.HistoryQuery{Limit: 1}, func(w dailylog.Workout) { out.Workout = new(details(w)) })
	return out, err
}
func (h historyTools) recent(ctx context.Context, uid uuid.UUID, in historyPage) (workoutList, error) {
	return h.list(ctx, uid, dailylog.HistoryQuery{}, in)
}
func (h historyTools) period(ctx context.Context, uid uuid.UUID, in periodInput) (workoutList, error) {
	q, err := in.query()
	if err != nil {
		return workoutList{}, err
	}
	return h.list(ctx, uid, q, in.historyPage)
}
func (h historyTools) list(ctx context.Context, uid uuid.UUID, q dailylog.HistoryQuery, in historyPage) (workoutList, error) {
	n := 5
	if in.Limit != nil {
		n = *in.Limit
	}
	if n < 1 || n > 20 || in.Offset < 0 {
		return workoutList{}, errors.New("limit must be 1..20 and offset must be non-negative")
	}
	q.Limit = n + 1
	q.Offset = in.Offset
	out := workoutList{Workouts: []workoutDetails{}}
	err := h.visit(ctx, uid, q, func(w dailylog.Workout) {
		if len(out.Workouts) == n {
			out.NextOffset = new(in.Offset + n)
			return
		}
		out.Workouts = append(out.Workouts, details(w))
	})
	return out, err
}

func normalized(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(s), " ")), "ё", "е")
}
