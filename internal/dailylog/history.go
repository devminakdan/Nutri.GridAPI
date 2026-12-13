package dailylog

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// HistoryQuery uses inclusive calendar dates. Empty bounds and zero limit
// allow a streaming reduction (for example an all-time record) in one snapshot.
type HistoryQuery struct {
	StartDate, EndDate string
	Limit, Offset      int
}

// VisitWorkouts reads only the authenticated user's completed log entries.
// The client syncs completed sets only. Local IDs break ties on a calendar
// day so editing an old workout doesn't move it ahead of a newer session.
func (s *Store) VisitWorkouts(ctx context.Context, userID uuid.UUID, q HistoryQuery, visit func(Workout)) error {
	rows, err := s.DB.Query(ctx, `
 SELECT local_id, to_char(date,'YYYY-MM-DD'), duration_min, exercises
 FROM workout_logs
 WHERE user_id=$1 AND deleted_at IS NULL
   AND date >= COALESCE(NULLIF($2::text,'')::date, '-infinity'::date)
   AND date <= COALESCE(NULLIF($3::text,'')::date, 'infinity'::date)
   AND exercises @? '$[*].sets[0]'
 ORDER BY date DESC, local_id DESC
 LIMIT NULLIF($4::bigint,0) OFFSET $5`, userID, q.StartDate, q.EndDate, q.Limit, q.Offset)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var w Workout
		var raw []byte
		if err := rows.Scan(&w.LocalID, &w.Date, &w.DurationMin, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &w.Exercises); err != nil {
			return err
		}
		w.UserID = userID
		visit(w)
	}
	return rows.Err()
}
