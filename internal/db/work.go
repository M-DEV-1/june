package db

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// SetWorkMark stores the user's mark on one work item, and an empty mark removes it.
func (s *Store) SetWorkMark(ctx context.Context, itemID, mark string) error {
	var err error
	if mark == "" {
		_, err = s.db.ExecContext(ctx, `DELETE FROM work_marks WHERE item_id = ?`, itemID)
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO work_marks (item_id, mark, at) VALUES (?, ?, ?)`, itemID, mark, time.Now().UTC())
	}
	if err != nil {
		return fmt.Errorf("set work mark: %w", err)
	}
	return nil
}

// WorkMark is what the user decided about one work item, and when.
type WorkMark struct {
	Mark string
	At   time.Time
}

// WorkMarks returns every mark, keyed by item id.
func (s *Store) WorkMarks(ctx context.Context) (map[string]WorkMark, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item_id, mark, at FROM work_marks`)
	if err != nil {
		return nil, fmt.Errorf("work marks: %w", err)
	}
	defer rows.Close()
	out := map[string]WorkMark{}
	for rows.Next() {
		var id string
		var mark WorkMark
		if err := rows.Scan(&id, &mark.Mark, &mark.At); err != nil {
			return nil, fmt.Errorf("work marks: %w", err)
		}
		out[id] = mark
	}
	return out, rows.Err()
}

// JobRow is one job's row with the time it was created.
type JobRow struct {
	ActJobRow
	Started time.Time
}

// JobsByBrain returns the jobs that run on one of the named brains, newest first.
func (s *Store) JobsByBrain(ctx context.Context, brains ...string) ([]JobRow, error) {
	args := make([]any, len(brains))
	for i, b := range brains {
		args[i] = b
	}
	rows, err := s.db.QueryContext(ctx, `SELECT job_id, question, model, job_state, job_json, started_at FROM act_runs WHERE job_id != '' AND model IN (?`+strings.Repeat(",?", len(brains)-1)+`) ORDER BY id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("jobs by brain: %w", err)
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		var j JobRow
		var checkpoint string
		if err := rows.Scan(&j.ID, &j.Goal, &j.Brain, &j.State, &checkpoint, &j.Started); err != nil {
			return nil, fmt.Errorf("jobs by brain: %w", err)
		}
		j.Checkpoint = []byte(checkpoint)
		out = append(out, j)
	}
	return out, rows.Err()
}
