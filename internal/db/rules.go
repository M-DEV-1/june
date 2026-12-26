package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrNoRule is returned for a rule id that is not there.
var ErrNoRule = errors.New("no such rule")

// PressWindow is how long a press counts and is kept, and how long a rule lasts.
const PressWindow = 30 * 24 * time.Hour

// Rule is one thing June leaves out because of the owner's presses. Count is how many presses it was made from.
type Rule struct {
	ID        int64
	Kind, Key string
	On        bool
	Made      time.Time
	Count     int
}

// AddPress records one press and drops the presses that are too old to keep.
func (s *Store) AddPress(ctx context.Context, kind, key, press string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO presses (at, kind, key, press) VALUES (?, ?, ?, ?)`, at.UTC(), kind, key, press); err != nil {
		return fmt.Errorf("add press: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM presses WHERE at < ?`, at.Add(-PressWindow).UTC()); err != nil {
		return fmt.Errorf("drop old presses: %w", err)
	}
	return nil
}

// TakeBack takes away the newest put-off on the key, and the rule if that press made it.
func (s *Store) TakeBack(ctx context.Context, kind, key string) error {
	const newest = `(SELECT MAX(id) FROM presses WHERE kind = ?1 AND key = ?2 AND press = 'later')`
	for _, q := range []string{
		`DELETE FROM rules WHERE kind = ?1 AND key = ?2 AND state = 'on' AND made_at = (SELECT at FROM presses WHERE id = ` + newest + `)`,
		`DELETE FROM presses WHERE id = ` + newest,
	} {
		if _, err := s.db.ExecContext(ctx, q, kind, key); err != nil {
			return fmt.Errorf("take back press: %w", err)
		}
	}
	return nil
}

// CountPresses counts the presses after since that put something off or left it unused, since anything of the kind and key was last used.
func (s *Store) CountPresses(ctx context.Context, kind, key string, since time.Time) (count int, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM presses WHERE kind = ?1 AND key = ?2 AND at > ?3 AND press IN ('later', 'ignored')
		AND id > COALESCE((SELECT MAX(id) FROM presses WHERE kind = ?1 AND key = ?2 AND press = 'took'), 0)`,
		kind, key, since.UTC()).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count presses: %w", err)
	}
	return count, nil
}

// RuleMade says when the rule for this kind and key was made, or the zero time when there is none.
func (s *Store) RuleMade(ctx context.Context, kind, key string) (time.Time, error) {
	var made time.Time
	err := s.db.QueryRowContext(ctx, `SELECT made_at FROM rules WHERE kind = ? AND key = ?`, kind, key).Scan(&made)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, fmt.Errorf("rule made: %w", err)
	}
	return made, nil
}

// HasRule says whether a rule made after since is on for the key.
func (s *Store) HasRule(ctx context.Context, kind, key string, since time.Time) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM rules WHERE kind = ? AND key = ? AND state = 'on' AND made_at > ?)`, kind, key, since.UTC()).Scan(&on)
	if err != nil {
		return false, fmt.Errorf("has rule: %w", err)
	}
	return on, nil
}

// AddRule makes a rule, or makes again one that was made before since. It says false when the rule is already on or the owner turned it off.
func (s *Store) AddRule(ctx context.Context, r Rule, since time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO rules (kind, key, state, made_at, count) VALUES (?1, ?2, 'on', ?3, ?4)
		ON CONFLICT (kind, key) DO UPDATE SET made_at = ?3, count = ?4 WHERE state = 'on' AND made_at <= ?5`,
		r.Kind, r.Key, r.Made.UTC(), r.Count, since.UTC())
	if err != nil {
		return false, fmt.Errorf("add rule: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DropRule deletes the rule for the key if it is on.
func (s *Store) DropRule(ctx context.Context, kind, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM rules WHERE kind = ? AND key = ? AND state = 'on'`, kind, key); err != nil {
		return fmt.Errorf("drop rule: %w", err)
	}
	return nil
}

// Rules returns the rules that are off and those on and made after since, newest first.
func (s *Store) Rules(ctx context.Context, since time.Time) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, key, state = 'on', made_at, count FROM rules WHERE state = 'off' OR made_at > ? ORDER BY made_at DESC, id DESC`, since.UTC())
	if err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.ID, &r.Kind, &r.Key, &r.On, &r.Made, &r.Count); err != nil {
			return nil, fmt.Errorf("scan rule: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetRule turns a rule on or off. A rule turned on counts as made at now.
func (s *Store) SetRule(ctx context.Context, id int64, on bool, now time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE rules SET state = IIF(?1, 'on', 'off'), made_at = IIF(?1, ?2, made_at) WHERE id = ?3`, on, now.UTC(), id)
	if err != nil {
		return fmt.Errorf("set rule: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNoRule
}

// ForgetRule deletes a rule and the presses of its key.
func (s *Store) ForgetRule(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("forget rule: %w", err)
	}
	defer tx.Rollback()
	var kind, key string
	switch err := tx.QueryRowContext(ctx, `DELETE FROM rules WHERE id = ? RETURNING kind, key`, id).Scan(&kind, &key); {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNoRule
	case err != nil:
		return fmt.Errorf("forget rule: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM presses WHERE kind = ? AND key = ?`, kind, key); err != nil {
		return fmt.Errorf("forget presses: %w", err)
	}
	return tx.Commit()
}
