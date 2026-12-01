package dailylog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func addUser(t *testing.T, p *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := p.Exec(context.Background(), `INSERT INTO users(id,handle,token_hash) VALUES($1,$2,'test')`, id, id.String()); err != nil {
		t.Fatal(err)
	}
	return id
}
func groupIDs(groups []MuscleGroup) []string {
	out := []string{}
	for _, g := range groups {
		out = append(out, g.ID)
	}
	return out
}

func TestStoreWorkoutGroups(t *testing.T) {
	p := testdb.Open(t, nil)
	s := Store{DB: p}
	ctx := context.Background()
	u := addUser(t, p)
	other := addUser(t, p)
	now := time.Date(2026, 12, 1, 12, 0, 0, 123456000, time.UTC)
	w := Workout{LocalID: 1, Date: "2026-12-01", UpdatedAt: now, Exercises: []Exercise{{Name: "a", MuscleGroup: "Руки"}, {MuscleGroup: "Грудь"}, {MuscleGroup: "arms"}, {MuscleGroup: "unknown"}}}
	push := func(rows ...Workout) []WorkoutResult {
		t.Helper()
		r, err := s.UpsertWorkouts(ctx, u, rows)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := push(w)
	if len(r) != 1 || !reflect.DeepEqual(groupIDs(r[0].MuscleGroups), []string{"chest", "arms"}) || !r[0].UpdatedAt.Equal(now) {
		t.Fatalf("%+v", r)
	}
	w.Exercises = []Exercise{{MuscleGroup: "legs"}} // equal and stale version must return winner
	for _, ts := range []time.Time{now, now.Add(-time.Hour)} {
		w.UpdatedAt = ts
		r = push(w)
		if !reflect.DeepEqual(groupIDs(r[0].MuscleGroups), []string{"chest", "arms"}) || r[0].Exercises[0].Name != "a" {
			t.Fatal(r)
		}
	}
	w.UpdatedAt = now.Add(time.Hour)
	r = push(w)
	if !reflect.DeepEqual(groupIDs(r[0].MuscleGroups), []string{"legs"}) {
		t.Fatal(r)
	}
	if _, err := s.UpsertWorkouts(ctx, other, []Workout{w}); err != nil {
		t.Fatal(err)
	}
	w.Exercises = []Exercise{}
	w.UpdatedAt = now.Add(2 * time.Hour)
	r = push(w)
	b, _ := json.Marshal(r)
	if !strings.Contains(string(b), `"muscle_groups":[]`) || !strings.Contains(string(b), `"exercises":[]`) || strings.Contains(string(b), "deleted_at") {
		t.Fatal(string(b))
	}
	others, err := s.GetWorkoutsByDate(ctx, other, w.Date)
	if err != nil || len(others) != 1 || len(others[0].MuscleGroups) != 1 {
		t.Fatal(others, err)
	}
	// Repeated local IDs keep input order on equal versions and emit one ordered result.
	second := w
	second.LocalID = 2
	second.Exercises = []Exercise{{MuscleGroup: "back"}}
	third := second
	third.Exercises = []Exercise{{MuscleGroup: "cardio"}}
	r = push(second, third, w)
	if len(r) != 2 || r[0].LocalID != 1 || !reflect.DeepEqual(groupIDs(r[1].MuscleGroups), []string{"back"}) {
		t.Fatal(r)
	}
	invalid := w
	invalid.MuscleGroups = []MuscleGroup{{ID: "arms"}}
	invalid.Exercises = []Exercise{{MuscleGroupID: str("bad")}}
	invalid.UpdatedAt = now
	if _, err := s.UpsertWorkouts(ctx, u, []Workout{second, invalid}); err == nil {
		t.Fatal("obsolete invalid ID accepted")
	}
	// A later DB failure rolls back earlier rows and their links in the workout batch.
	valid := second
	valid.LocalID = 9
	broken := second
	broken.LocalID = 10
	broken.Date = "not-a-date"
	if _, err := s.UpsertWorkouts(ctx, u, []Workout{valid, broken}); err == nil {
		t.Fatal("invalid date accepted")
	}
	var count int
	p.QueryRow(ctx, `SELECT count(*) FROM workout_logs WHERE user_id=$1 AND local_id=9`, u).Scan(&count)
	if count != 0 {
		t.Fatal("partial batch committed")
	}
	w.DeletedAt = &now
	w.UpdatedAt = now.Add(3 * time.Hour)
	if len(push(w)) != 0 {
		t.Fatal("deleted result exposed")
	}
	found, err := s.GetWorkoutsByDate(ctx, u, w.Date)
	if err != nil || len(found) != 1 || found[0].LocalID != 2 {
		t.Fatal(found, err)
	}
	// Concurrent overlapping batches in opposite order must converge on newest versions.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			a := second
			a.LocalID = 20
			a.UpdatedAt = now.Add(time.Duration(i) * time.Minute)
			a.Exercises = []Exercise{{MuscleGroup: "core"}}
			b := a
			b.LocalID = 21
			rows := []Workout{a, b}
			if i%2 == 0 {
				rows = []Workout{b, a}
			}
			_, err := s.UpsertWorkouts(ctx, u, rows)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.GetWorkoutsByDate(ctx, u, w.Date)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.LocalID >= 20 && (!r.UpdatedAt.Equal(now.Add(7*time.Minute)) || !reflect.DeepEqual(groupIDs(r.MuscleGroups), []string{"core"})) {
			t.Fatal(r)
		}
	}
	// FK integrity and physical cascade.
	if _, err := p.Exec(ctx, `INSERT INTO workout_muscle_groups VALUES($1,999,'chest')`, u); err == nil {
		t.Fatal("missing workout FK")
	}
	if _, err := p.Exec(ctx, `INSERT INTO workout_muscle_groups VALUES($1,2,'unknown')`, u); err == nil {
		t.Fatal("missing group FK")
	}
	if _, err := p.Exec(ctx, `INSERT INTO workout_muscle_groups VALUES($1,2,'back')`, u); err == nil {
		t.Fatal("missing uniqueness")
	}
	if _, err := p.Exec(ctx, `DELETE FROM muscle_groups WHERE id='back'`); err == nil {
		t.Fatal("group delete was not restricted")
	}
	p.Exec(ctx, `DELETE FROM workout_logs WHERE user_id=$1 AND local_id=2`, u)
	p.QueryRow(ctx, `SELECT count(*) FROM workout_muscle_groups WHERE user_id=$1 AND workout_local_id=2`, u).Scan(&count)
	if count != 0 {
		t.Fatal("no cascade")
	}
}

func TestBackfillMatchesResolver(t *testing.T) {
	ctx := context.Background()
	u := uuid.New()
	fixtures := []string{}
	for id, name := range muscleGroupNames {
		for _, s := range []string{id, strings.ToUpper(id), name, strings.ToUpper(name), "\u00a0" + name + "\t"} {
			b, _ := json.Marshal(Exercise{MuscleGroup: s})
			fixtures = append(fixtures, string(b))
		}
	}
	fixtures = append(fixtures, `{"muscle_group":"full body"}`, `{"muscle_group":"все тело"}`, `{"muscle_group":"legs","muscle_group_id":"arms"}`, `{"muscle_group":"legs","muscle_group_id":null}`, `{"muscle_group":"legs","muscle_group_id":""}`, `{"muscle_group":"legs","muscle_group_id":"bad"}`, `{"muscle_group":"legs","muscle_group_id":3}`, `{"muscle_group":3}`, `null`, `3`, `[]`, `{}`)
	raw := map[int]string{}
	p := testdb.Open(t, func(p *pgxpool.Pool) {
		if _, err := p.Exec(ctx, `INSERT INTO users(id,handle,token_hash) VALUES($1,'legacy','test')`, u); err != nil {
			t.Fatal(err)
		}
		for i, f := range fixtures {
			raw[i] = "[" + f + "," + f + "]"
		}
		raw[len(fixtures)] = `{"broken":true}`
		for i, data := range raw {
			if _, err := p.Exec(ctx, `INSERT INTO workout_logs VALUES($1,$2,'2026-12-01',30,$3,'2026-12-01T10:00:00Z','2026-12-01T11:00:00Z')`, u, i, data); err != nil {
				t.Fatal(err)
			}
		}
	})
	for i, f := range fixtures {
		want := []string{}
		var e Exercise
		if err := json.Unmarshal([]byte(f), &e); err == nil {
			if id, err := ResolveMuscleGroup(e); err == nil && id != "" {
				want = append(want, id)
			}
		}
		rows, err := p.Query(ctx, `SELECT muscle_group_id FROM workout_muscle_groups WHERE user_id=$1 AND workout_local_id=$2`, u, i)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			got = append(got, id)
		}
		rows.Close()
		sort.Strings(got)
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("fixture %s: want %v got %v", f, want, got)
		}
	}
	for i, data := range raw {
		var same bool
		err := p.QueryRow(ctx, `SELECT exercises=$3::jsonb AND updated_at='2026-12-01T10:00:00Z' AND deleted_at='2026-12-01T11:00:00Z' FROM workout_logs WHERE user_id=$1 AND local_id=$2`, u, i, data).Scan(&same)
		if err != nil || !same {
			t.Fatal("historical row changed", err)
		}
	}
	var count int
	p.QueryRow(ctx, `SELECT count(*) FROM workout_muscle_groups WHERE workout_local_id=$1`, len(fixtures)).Scan(&count)
	if count != 0 {
		t.Fatal("non-array backfilled")
	}
	sql, err := os.ReadFile("../../migrations/007_muscle_groups.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := p.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, strings.Split(string(sql), "-- +goose Down")[1]); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.QueryRow(ctx, `SELECT count(*) FROM workout_logs`).Scan(&count); err != nil || count != len(raw) {
		t.Fatal(fmt.Sprint("down lost data ", count, err))
	}
}

// Fixed expectations catch a shared error in both the SQL and runtime resolver.
func TestCoreAliasesBackfillAndPush(t *testing.T) {
	ctx := context.Background()
	type fixture struct {
		user    uuid.UUID
		localID int64
		raw     string
		want    []string
	}
	owner, other := uuid.New(), uuid.New()
	fixtures := []fixture{
		{owner, 1, `[{"muscle_group":"Кор"}]`, []string{"core"}},
		{owner, 2, `[{"muscle_group":"Пресс"}]`, []string{"core"}},
		{owner, 3, `[{"muscle_group":"Кор"},{"muscle_group":"Пресс"},{"muscle_group":" КОР "},{"muscle_group":"пресс"},{"muscle_group":"unknown"}]`, []string{"core"}},
		{owner, 4, `[{"muscle_group":"unknown"}]`, []string{}},
		{other, 1, `[{"muscle_group":"unknown"}]`, []string{}},
		{other, 3, `[{"muscle_group":"CHEST"},{"muscle_group":"core"}]`, []string{"chest", "core"}},
	}
	timestamp := time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)
	deleted := timestamp.Add(time.Hour)
	p := testdb.Open(t, func(p *pgxpool.Pool) {
		for _, u := range []uuid.UUID{owner, other} {
			if _, err := p.Exec(ctx, `INSERT INTO users(id,handle,token_hash) VALUES($1,$2,'test')`, u, u.String()); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range fixtures {
			if _, err := p.Exec(ctx, `INSERT INTO workout_logs(user_id,local_id,date,duration_min,exercises,updated_at,deleted_at) VALUES($1,$2,'2026-12-01',45,$3,$4,$5)`, f.user, f.localID, f.raw, timestamp, deleted); err != nil {
				t.Fatal(err)
			}
		}
	})
	for _, f := range fixtures {
		var preserved bool
		if err := p.QueryRow(ctx, `SELECT exercises=$3::jsonb AND updated_at=$4 AND deleted_at=$5 AND date='2026-12-01' AND duration_min=45 FROM workout_logs WHERE user_id=$1 AND local_id=$2`, f.user, f.localID, f.raw, timestamp, deleted).Scan(&preserved); err != nil || !preserved {
			t.Fatalf("history changed: %+v %v", f, err)
		}
		rows, err := p.Query(ctx, `SELECT muscle_group_id FROM workout_muscle_groups WHERE user_id=$1 AND workout_local_id=$2 ORDER BY muscle_group_id`, f.user, f.localID)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			got = append(got, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, f.want) {
			t.Fatalf("%+v: got %v want %v", f, got, f.want)
		}
	}
	s := Store{DB: p}
	expected := []MuscleGroup{{ID: "core", Name: "Кор", Emoji: "🧘", SortOrder: 60}}
	for i, label := range []string{"Кор", "Пресс"} {
		w := Workout{LocalID: int64(10 + i), Date: "2026-12-01", UpdatedAt: timestamp, Exercises: []Exercise{{MuscleGroup: label}, {MuscleGroup: label}}}
		result, err := s.UpsertWorkouts(ctx, owner, []Workout{w})
		if err != nil || len(result) != 1 {
			t.Fatal(result, err)
		}
		if !reflect.DeepEqual(result[0].MuscleGroups, expected) || result[0].Exercises[0].MuscleGroup != label {
			t.Fatal(result)
		}
		// Repeated/equal/stale pushes cannot replace this core set with another group.
		for _, delta := range []time.Duration{0, -time.Hour} {
			stale := w
			stale.UpdatedAt = timestamp.Add(delta)
			stale.Exercises = []Exercise{{MuscleGroup: "legs"}}
			result, err = s.UpsertWorkouts(ctx, owner, []Workout{stale})
			if err != nil || len(result) != 1 || !reflect.DeepEqual(result[0].MuscleGroups, expected) || result[0].Exercises[0].MuscleGroup != label {
				t.Fatal(result, err)
			}
		}
		// Accepted edits rebuild the relation; both aliases and duplicates yield one core.
		w.UpdatedAt = timestamp.Add(time.Hour)
		w.Exercises = []Exercise{{MuscleGroup: "Кор"}, {MuscleGroup: "Пресс"}, {MuscleGroup: "Пресс"}}
		for range 2 {
			result, err = s.UpsertWorkouts(ctx, owner, []Workout{w})
			if err != nil || len(result) != 1 || !reflect.DeepEqual(result[0].MuscleGroups, expected) {
				t.Fatal(result, err)
			}
		}
		w.UpdatedAt = timestamp.Add(2 * time.Hour)
		w.Exercises = []Exercise{{MuscleGroup: "unknown"}}
		result, err = s.UpsertWorkouts(ctx, owner, []Workout{w})
		if err != nil || len(result) != 1 || len(result[0].MuscleGroups) != 0 {
			t.Fatal(result, err)
		}
	}
}
