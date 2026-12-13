package dailylog

import (
	"context"
	"github.com/danilminakov/nutrigrid-server/internal/testdb"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestTrainingOptionValidation(t *testing.T) {
	id := uuid.NewString()
	for _, e := range []Exercise{
		{SupersetID: id, Sets: []SetLog{{}}},
		{Sets: []SetLog{{SetType: "UNKNOWN"}}},
		{Sets: []SetLog{{SetType: "FAILURE", RIR: new(1)}}},
		{Sets: []SetLog{{RIR: new(6)}}},
		{Sets: []SetLog{{RIR: new(-1)}}},
	} {
		if validateTrainingOptions([]Workout{{Exercises: []Exercise{e}}}) == nil {
			t.Fatalf("accepted invalid options: %+v", e)
		}
	}
}

func TestFailedAttemptValidation(t *testing.T) {
	valid := SetLog{SetType: FailedAttempt, WeightKg: new(100.0), Reps: new(0)}
	for _, tc := range []struct {
		kind   string
		mutate func(*SetLog)
	}{
		{"TIME", func(s *SetLog) {}},
		{"WEIGHT_REPS", func(s *SetLog) { s.Reps = nil }},
		{"WEIGHT_REPS", func(s *SetLog) { s.Reps = new(1) }},
		{"WEIGHT_REPS", func(s *SetLog) { s.WeightKg = nil }},
		{"WEIGHT_REPS", func(s *SetLog) { s.WeightKg = new(0.0) }},
		{"WEIGHT_REPS", func(s *SetLog) { s.RIR = new(0) }},
		{"WEIGHT_REPS", func(s *SetLog) { s.Seconds = new(30) }},
	} {
		set := valid
		tc.mutate(&set)
		e := Exercise{Kind: tc.kind, Sets: []SetLog{set}}
		if validateTrainingOptions([]Workout{{Exercises: []Exercise{e}}}) != ErrTrainingOptions {
			t.Fatalf("accepted invalid failed attempt: %+v", e)
		}
	}
}

func TestTrainingOptionRoundTrip(t *testing.T) {
	db := testdb.Open(t, nil)
	store := Store{DB: db}
	id := uuid.NewString()
	row := Workout{LocalID: 1, Date: "2026-12-13", UpdatedAt: time.Now(), Exercises: []Exercise{
		{Name: "Press", SupersetID: id, Sets: []SetLog{{SetType: "WARMUP"}, {SetType: "WORK", RIR: new(2)}}},
		{Name: "Row", SupersetID: id, Sets: []SetLog{{SetType: "FAILURE", RIR: new(0)}}},
	}}
	results, err := store.UpsertWorkouts(context.Background(), addUser(t, db), []Workout{row})
	if err != nil {
		t.Fatal(err)
	}
	e := results[0].Exercises
	if e[0].SupersetID != id || e[1].SupersetID != id || e[0].Sets[0].SetType != "WARMUP" || *e[0].Sets[1].RIR != 2 || *e[1].Sets[0].RIR != 0 {
		t.Fatal(e)
	}
}
