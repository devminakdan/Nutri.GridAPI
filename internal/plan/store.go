package plan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ DB *pgxpool.Pool }

// Row is the projection the handlers actually need — no raw request payload
// (that's only touched by the worker on creation).
type Row struct {
	ID        string
	WeekStart time.Time
	Status    string
	Plan      *WeekPlan
	Error     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// InsertPending atomically inserts a new pending job or, if the week already
// exists and force=false, returns the existing row without touching it.
// When force=true and a row exists, the existing job is reset to pending and
// its stored plan/error cleared — the returned id stays the same.
func (s *Store) InsertPending(ctx context.Context, id, weekStart string, req Request) (Row, bool, error) {
	reqJSON, err := json.Marshal(req)
	if err != nil {
		return Row{}, false, err
	}

	if req.Force {
		// UPDATE first; if no row matched we fall through to INSERT.
		var out Row
		var planBytes []byte
		err := s.DB.QueryRow(ctx, `
			UPDATE plan_jobs
			   SET status = $2, request = $3, result = NULL, error = NULL,
			       updated_at = now()
			 WHERE week_start = $1
		 RETURNING id, week_start, status, result, coalesce(error, ''),
		           created_at, updated_at`,
			weekStart, StatusPending, reqJSON,
		).Scan(&out.ID, &out.WeekStart, &out.Status, &planBytes, &out.Error,
			&out.CreatedAt, &out.UpdatedAt)
		if err == nil {
			if len(planBytes) > 0 {
				var wp WeekPlan
				if json.Unmarshal(planBytes, &wp) == nil {
					out.Plan = &wp
				}
			}
			return out, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Row{}, false, err
		}
	}

	// Insert; if the week already exists and force=false, return the
	// existing row unchanged.
	tag, err := s.DB.Exec(ctx, `
		INSERT INTO plan_jobs (id, week_start, status, request)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (week_start) DO NOTHING`,
		id, weekStart, StatusPending, reqJSON,
	)
	if err != nil {
		return Row{}, false, err
	}
	if tag.RowsAffected() == 0 {
		row, err := s.GetByWeek(ctx, weekStart)
		if err != nil {
			return Row{}, false, err
		}
		return row, false, nil
	}
	row, err := s.GetByID(ctx, id)
	if err != nil {
		return Row{}, false, err
	}
	return row, true, nil
}

func (s *Store) GetByID(ctx context.Context, id string) (Row, error) {
	return s.scanOne(ctx, `WHERE id = $1`, id)
}

func (s *Store) GetByWeek(ctx context.Context, weekStart string) (Row, error) {
	return s.scanOne(ctx, `WHERE week_start = $1`, weekStart)
}

func (s *Store) scanOne(ctx context.Context, where string, args ...any) (Row, error) {
	var out Row
	var planBytes []byte
	err := s.DB.QueryRow(ctx, fmt.Sprintf(`
		SELECT id, week_start, status, result, coalesce(error, ''),
		       created_at, updated_at
		  FROM plan_jobs %s`, where), args...,
	).Scan(&out.ID, &out.WeekStart, &out.Status, &planBytes, &out.Error,
		&out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return Row{}, err
	}
	if len(planBytes) > 0 {
		var wp WeekPlan
		if err := json.Unmarshal(planBytes, &wp); err == nil {
			out.Plan = &wp
		}
	}
	return out, nil
}

func (s *Store) MarkReady(ctx context.Context, id string, wp WeekPlan) error {
	body, err := json.Marshal(wp)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `
		UPDATE plan_jobs
		   SET status = $2, result = $3, error = NULL, updated_at = now()
		 WHERE id = $1`,
		id, StatusReady, body)
	return err
}

func (s *Store) MarkFailed(ctx context.Context, id, reason string) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE plan_jobs
		   SET status = $2, error = $3, updated_at = now()
		 WHERE id = $1`,
		id, StatusFailed, reason)
	return err
}

// SweepStale marks any job that was left pending across a restart as failed.
// Called once at startup — the worker goroutines don't survive process death,
// so anything older than staleAfter is definitely lost.
func (s *Store) SweepStale(ctx context.Context, staleAfter time.Duration) (int64, error) {
	tag, err := s.DB.Exec(ctx, `
		UPDATE plan_jobs
		   SET status = $1, error = $2, updated_at = now()
		 WHERE status = 'pending'
		   AND created_at < now() - $3::interval`,
		StatusFailed,
		"Сервер перезапустился до готового ответа. Попробуйте ещё раз.",
		fmt.Sprintf("%d seconds", int(staleAfter.Seconds())),
	)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
