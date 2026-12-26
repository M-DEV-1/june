// habits.go counts the places the owner goes to on many days and keeps the habits June offered to prepare for.
package db

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrNoHabit is returned for a habit id that is not there.
var ErrNoHabit = errors.New("no such habit")

const (
	HabitOffered = "offered"
	HabitOn      = "on"
	HabitOff     = "off"

	// habitWindowDays is how many days are counted. A place needs habitMinDays of them, with habitMinSpan days from the first to the last.
	habitWindowDays = 14
	habitMinDays    = 3
	habitMinSpan    = 7
	// habitDayStart is the local hour a day starts at, so work past midnight belongs to the evening before.
	habitDayStart = 5
	// offerLasts is how long after it was told an offer waits for an answer.
	offerLasts = 7 * 24 * time.Hour
)

// Place is somewhere the owner goes on many days. Exactly one of App and Place is set; Place is a web address's host and first path part. Start is the minute of the day by which a quarter of the days' first visits had begun. Titles are the most frequent first.
type Place struct {
	App, Place string
	Days       int
	Weekend    bool
	Start      int
	Titles     []string
}

// Habit is a place June offered to prepare for. Says is what she would prepare, Goal the instruction for it, and Schedule when, in the form proactive.ParseSchedule reads.
type Habit struct {
	ID                               int64
	App, Place, Says, Goal, Schedule string
	State                            string
}

// Where is the address or app the habit is about.
func (h Habit) Where() string { return cmp.Or(h.Place, h.App) }

// privateWindow matches the mark browsers put in the title of a private window. The capture does not tell such a window apart, so its rows are left out here.
// ponytail: English marks only; the lasting fix is for the capture to leave private windows out.
var privateWindow = regexp.MustCompile(`(?i)\bincognito\b|\binprivate\b|\bprivate (browsing|window)\b|\(private\)`)

// webPlace is the host and first path part of a web address, or "".
func webPlace(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	return strings.TrimSuffix(strings.ToLower(u.Host)+"/"+first, "/")
}

// Places counts where the owner went in the days before now and returns the places that pass for a habit and were never offered, most days first. leaveOut says which app or address must not be counted.
func (s *Store) Places(ctx context.Context, now time.Time, leaveOut func(string) bool) ([]Place, error) {
	type key struct{ app, place string }
	known := map[key]bool{}
	habits, err := s.Habits(ctx)
	if err != nil {
		return nil, err
	}
	for _, h := range habits {
		known[key{h.App, h.Place}] = true
	}
	rows, err := s.db.QueryContext(ctx, `SELECT app, url, title, created_at FROM episodes WHERE created_at >= ? AND created_at <= ?`, sqliteUTC(now.AddDate(0, 0, -habitWindowDays)), sqliteUTC(now))
	if err != nil {
		return nil, fmt.Errorf("places: %w", err)
	}
	defer rows.Close()

	type count struct {
		first  map[string]int
		titles map[string]int
	}
	counts := map[key]*count{}
	hasPages := map[string]bool{}
	for rows.Next() {
		var app, address, title string
		var at time.Time
		if err := rows.Scan(&app, &address, &title, &at); err != nil {
			return nil, fmt.Errorf("scan place: %w", err)
		}
		k := key{app: app}
		if address != "" {
			hasPages[app] = true
			k = key{place: webPlace(address)}
		}
		if k == (key{}) || known[k] || privateWindow.MatchString(title) || leaveOut(app) || leaveOut(k.place) {
			continue
		}
		c := counts[k]
		if c == nil {
			c = &count{map[string]int{}, map[string]int{}}
			counts[k] = c
		}
		// Counted from the day's start, so that 1:00 at night is late in the day and not early.
		at = at.Local().Add(-habitDayStart * time.Hour)
		day, minute := at.Format(time.DateOnly), at.Hour()*60+at.Minute()
		if was, ok := c.first[day]; !ok || minute < was {
			c.first[day] = minute
		}
		c.titles[title]++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("places: %w", err)
	}

	var out []Place
	for k, c := range counts {
		// A browser is no place of its own; the pages in it are.
		if len(c.first) < habitMinDays || k.app != "" && hasPages[k.app] {
			continue
		}
		p := Place{App: k.app, Place: k.place, Days: len(c.first)}
		var days []time.Time
		var starts []int
		for day, minute := range c.first {
			d, _ := time.Parse(time.DateOnly, day)
			days, starts = append(days, d), append(starts, minute)
			p.Weekend = p.Weekend || d.Weekday() == time.Saturday || d.Weekday() == time.Sunday
		}
		slices.SortFunc(days, time.Time.Compare)
		if days[len(days)-1].Sub(days[0]) < habitMinSpan*24*time.Hour {
			continue
		}
		slices.Sort(starts)
		p.Start = (starts[(len(starts)-1)/4] + habitDayStart*60) % (24 * 60)
		for title := range c.titles {
			p.Titles = append(p.Titles, title)
		}
		slices.SortFunc(p.Titles, func(a, b string) int { return cmp.Or(c.titles[b]-c.titles[a], strings.Compare(a, b)) })
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Place) int {
		return cmp.Or(b.Days-a.Days, strings.Compare(a.Place, b.Place), strings.Compare(a.App, b.App))
	})
	return out, nil
}

// Habits returns every habit, newest first, those the owner refused included.
func (s *Store) Habits(ctx context.Context) ([]Habit, error) {
	return s.habits(ctx, `ORDER BY id DESC`)
}

func (s *Store) habits(ctx context.Context, where string, args ...any) ([]Habit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, app, place, says, goal, schedule, state FROM habits `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("habits: %w", err)
	}
	defer rows.Close()
	var out []Habit
	for rows.Next() {
		var h Habit
		if err := rows.Scan(&h.ID, &h.App, &h.Place, &h.Says, &h.Goal, &h.Schedule, &h.State); err != nil {
			return nil, fmt.Errorf("scan habit: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// OfferStands turns off an offer left unanswered too long and says whether one still waits for an answer.
func (s *Store) OfferStands(ctx context.Context, now time.Time) (bool, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE habits SET state = 'off' WHERE state = 'offered' AND told_at <= ?`, sqliteUTC(now.Add(-offerLasts))); err != nil {
		return false, fmt.Errorf("end old offer: %w", err)
	}
	offers, err := s.habits(ctx, `WHERE state = 'offered'`)
	return len(offers) > 0, err
}

// OfferHabit stores h as the one standing offer. A second one is an error.
func (s *Store) OfferHabit(ctx context.Context, h Habit, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO habits (app, place, says, goal, schedule, state, made_at) VALUES (?, ?, ?, ?, ?, 'offered', ?)`, h.App, h.Place, h.Says, h.Goal, h.Schedule, sqliteUTC(now)); err != nil {
		return fmt.Errorf("offer habit: %w", err)
	}
	return nil
}

// TakeUntoldOffer returns the offer the owner has not been told of yet and marks it told, so that it is told once.
func (s *Store) TakeUntoldOffer(ctx context.Context, now time.Time) (h Habit, ok bool, err error) {
	offers, err := s.habits(ctx, `WHERE state = 'offered' AND told_at IS NULL`)
	if err != nil || len(offers) == 0 {
		return Habit{}, false, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE habits SET told_at = ? WHERE id = ?`, sqliteUTC(now), offers[0].ID); err != nil {
		return Habit{}, false, fmt.Errorf("mark offer told: %w", err)
	}
	return offers[0], true, nil
}

// SetHabit turns a habit on, which adds its routine, or off, which deletes it. Setting it to what it is changes nothing.
func (s *Store) SetHabit(ctx context.Context, id int64, on bool) error {
	return s.changeHabit(ctx, id, func(tx *sql.Tx, h Habit, routine int64) error {
		if !on {
			// The trigger on routines turns off a habit that is on; this also refuses an offer.
			if _, err := tx.ExecContext(ctx, `DELETE FROM routines WHERE id = ?`, routine); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE habits SET state = 'off' WHERE id = ?`, id)
			return err
		}
		if h.State == HabitOn {
			return nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO routines (text, schedule) VALUES (?, ?)`, h.Goal, h.Schedule)
		if err != nil {
			return err
		}
		if routine, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE habits SET state = 'on', routine_id = ? WHERE id = ?`, routine, id)
		return err
	})
}

// ForgetHabit deletes a habit and its routine, after which the place may be offered again.
func (s *Store) ForgetHabit(ctx context.Context, id int64) error {
	return s.changeHabit(ctx, id, func(tx *sql.Tx, _ Habit, routine int64) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM habits WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM routines WHERE id = ?`, routine)
		return err
	})
}

// changeHabit runs change on one habit and the id of its routine in a transaction.
func (s *Store) changeHabit(ctx context.Context, id int64, change func(tx *sql.Tx, h Habit, routine int64) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("change habit: %w", err)
	}
	defer tx.Rollback()
	var h Habit
	var routine int64
	// Reading with an UPDATE takes the write lock first, so that another write at the same moment is waited for.
	err = tx.QueryRowContext(ctx, `UPDATE habits SET id = id WHERE id = ? RETURNING goal, schedule, state, routine_id`, id).Scan(&h.Goal, &h.Schedule, &h.State, &routine)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoHabit
	}
	if err == nil {
		err = change(tx, h, routine)
	}
	if err != nil {
		return fmt.Errorf("change habit: %w", err)
	}
	return tx.Commit()
}
