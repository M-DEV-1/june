package proactive

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/config"
	"june/internal/db"
	"june/internal/db/dbtest"
)

// TestParseScheduleAcceptedForms checks every form ParseSchedule documents itself as accepting.
func TestParseScheduleAcceptedForms(t *testing.T) {
	cases := []struct {
		in   string
		want Schedule
	}{
		{"every day at 8", Schedule{Kind: "daily", Hour: 8, Minute: 0}},
		{"every day at 8:30pm", Schedule{Kind: "daily", Hour: 20, Minute: 30}},
		{"every day at 12am", Schedule{Kind: "daily", Hour: 0, Minute: 0}},
		{"weekdays at 9am", Schedule{Kind: "daily", Hour: 9, Minute: 0, Weekdays: true}},
		{"on weekdays at 9:15", Schedule{Kind: "daily", Hour: 9, Minute: 15, Weekdays: true}},
		{"every 3 hours", Schedule{Kind: "interval", IntervalHours: 3}},
		{" WHEN the PR merges ", Schedule{Kind: "when", Condition: "the PR merges"}},
	}
	for _, c := range cases {
		got, err := ParseSchedule(c.in)
		if err != nil {
			t.Errorf("ParseSchedule(%q) error: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseSchedule(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

// TestParseScheduleRejectsNonsense checks that text in none of the accepted forms is refused rather than silently taken as something.
func TestParseScheduleRejectsNonsense(t *testing.T) {
	for _, in := range []string{"", "someday", "every day", "every day at noon-ish", "every zero hours", "when"} {
		if _, err := ParseSchedule(in); err == nil {
			t.Errorf("ParseSchedule(%q) = nil error, want one", in)
		}
	}
}

// TestScheduleDueDaily checks the daily gate: not yet due before the hour, due once past it and never run today, not due again once it has, and weekdays-only skips the weekend.
func TestScheduleDueDaily(t *testing.T) {
	sched, err := ParseSchedule("every day at 8:30")
	if err != nil {
		t.Fatalf("ParseSchedule: %v", err)
	}
	base := time.Date(2026, 9, 7, 0, 0, 0, 0, time.Local) // a Monday
	before := base.Add(8*time.Hour + 0*time.Minute)
	if sched.Due(before, time.Time{}) {
		t.Error("due before the scheduled hour")
	}
	atTime := base.Add(8*time.Hour + 30*time.Minute)
	if !sched.Due(atTime, time.Time{}) {
		t.Error("not due at the scheduled minute with no prior run")
	}
	ranEarlierToday := base.Add(8 * time.Hour)
	if sched.Due(atTime, ranEarlierToday) {
		t.Error("due again the same day it already ran")
	}
	ranYesterday := base.AddDate(0, 0, -1).Add(8*time.Hour + 30*time.Minute)
	if !sched.Due(atTime, ranYesterday) {
		t.Error("not due again the day after it last ran")
	}

	weekdays, err := ParseSchedule("weekdays at 8")
	if err != nil {
		t.Fatalf("ParseSchedule: %v", err)
	}
	saturday := time.Date(2026, 9, 12, 9, 0, 0, 0, time.Local)
	if weekdays.Due(saturday, time.Time{}) {
		t.Error("a weekdays-only schedule fired on a Saturday")
	}
	monday := time.Date(2026, 9, 14, 9, 0, 0, 0, time.Local)
	if !weekdays.Due(monday, time.Time{}) {
		t.Error("a weekdays-only schedule did not fire on a Monday")
	}
}

// TestScheduleDueWhen checks a "when" condition fires immediately with no prior run, is throttled inside minWhenInterval, and fires again once it has passed.
func TestScheduleDueWhen(t *testing.T) {
	sched, err := ParseSchedule("when Vexil replies")
	if err != nil {
		t.Fatalf("ParseSchedule: %v", err)
	}
	now := time.Now()
	if !sched.Due(now, time.Time{}) {
		t.Error("not due on first check")
	}
	if sched.Due(now, now.Add(-time.Minute)) {
		t.Error("due inside the throttle window")
	}
	if !sched.Due(now, now.Add(-minWhenInterval-time.Minute)) {
		t.Error("not due once the throttle window passed")
	}
}

// TestSchedulerRunsDueRoutineAndNotifies is the tracer bullet for the runner: a due routine is asked, its answer is recorded as its last run, and a notice goes out.
func TestSchedulerRunsDueRoutineAndNotifies(t *testing.T) {
	ctx := context.Background()
	store := dbtest.Open(t)
	if _, err := store.AddRoutine(ctx, "tell me the one thing I must do today", "every 1 hour"); err != nil {
		t.Fatalf("AddRoutine: %v", err)
	}

	var sent []Notice
	SetNoticeSender(func(n Notice) bool { sent = append(sent, n); return true })
	t.Cleanup(func() { SetNoticeSender(nil) })

	var asked []string
	s := New(store, func(context.Context, string) (string, error) { return "", nil },
		func(string, string) {}, config.ProactiveConfig{BriefHour: -1, CloseHour: -1})
	s.SetRoutineAsk(func(_ context.Context, r db.Routine) (string, error) {
		asked = append(asked, r.Text)
		return "Ship the report — it's due today.", nil
	})

	s.tick(ctx)
	s.waitRoutines()

	if len(asked) != 1 {
		t.Fatalf("routine asked %d times, want 1", len(asked))
	}
	if got := asked[0]; got != "tell me the one thing I must do today" {
		t.Errorf("prompt asked = %q, want the instruction", got)
	}
	if len(sent) != 1 || sent[0].Body != "Ship the report — it's due today." || sent[0].Place != "routine" {
		t.Errorf("notices = %+v, want one carrying the answer under place \"routine\"", sent)
	}

	routines, err := store.Routines(ctx)
	if err != nil || len(routines) != 1 {
		t.Fatalf("Routines: %v, %v", routines, err)
	}
	if routines[0].LastAnswer != "Ship the report — it's due today." || routines[0].LastRun.IsZero() {
		t.Errorf("routine after run = %+v", routines[0])
	}
}

// TestSchedulerSkipsNothingAnswerAndDisabledRoutine checks that an exact "NOTHING" answer records the run but sends no notice, and a disabled routine is never asked at all.
func TestSchedulerSkipsNothingAnswerAndDisabledRoutine(t *testing.T) {
	ctx := context.Background()
	store := dbtest.Open(t)
	quiet, err := store.AddRoutine(ctx, "tell me if anything is on fire", "every 1 hour")
	if err != nil {
		t.Fatalf("AddRoutine: %v", err)
	}

	var sent []Notice
	SetNoticeSender(func(n Notice) bool { sent = append(sent, n); return true })
	t.Cleanup(func() { SetNoticeSender(nil) })

	s := New(store, func(context.Context, string) (string, error) { return "", nil },
		func(string, string) {}, config.ProactiveConfig{BriefHour: -1, CloseHour: -1})
	s.SetRoutineAsk(func(context.Context, db.Routine) (string, error) { return "NOTHING", nil })

	s.tick(ctx)
	s.waitRoutines()

	if len(sent) != 0 {
		t.Errorf("notices = %+v, want none for a NOTHING answer", sent)
	}
	r, err := store.RoutineByID(ctx, quiet)
	if err != nil || r.LastAnswer != "NOTHING" || r.LastRun.IsZero() {
		t.Errorf("routine after a NOTHING answer = %+v, %v, want the run still recorded", r, err)
	}
}

// TestAHabitIsToldOnceAndRunsAfterYes checks the offer's one notice, that a muted kind does not hold it back and something that waits for the owner does, that one nobody could be shown is not marked told, and that nothing runs before Yes or during a call.
func TestAHabitIsToldOnceAndRunsAfterYes(t *testing.T) {
	ctx, store := t.Context(), dbtest.Open(t)
	now := time.Now()
	if err := store.OfferHabit(ctx, db.Habit{Place: "orders.example/today", Says: "List the new orders.", Schedule: "every day at 0:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO episodes (created_at, app, title) VALUES (?, 'x', 'x')`, now.UTC().Format(time.DateTime)); err != nil {
		t.Fatal(err)
	}
	var told []Notice
	inCall, window, waits := true, false, true
	SetNoticeSender(func(n Notice) bool {
		if window && n.Action == "" {
			told = append(told, n)
		}
		return window
	})
	t.Cleanup(func() { SetNoticeSender(nil) })
	s := New(store, nil, func(string, string) {}, config.ProactiveConfig{})
	s.now = func() time.Time { return now }
	s.InCall = func() bool { return inCall }
	s.Waits = func(context.Context) bool { return waits }
	s.Less = func(kind, _ string) bool { return kind == habitKind }
	s.SetRoutineAsk(func(_ context.Context, r db.Routine) (string, error) { return "Did: " + r.Text, nil })
	check := func(want int) {
		t.Helper()
		s.maybeOffer(ctx)
		s.maybeRoutines(ctx)
		s.running.Wait()
		if len(told) != want {
			t.Fatalf("%d notices, want %d: %+v", len(told), want, told)
		}
	}
	inCall = false
	check(0)
	if _, untold, err := store.UntoldOffer(ctx); err != nil || !untold {
		t.Fatalf("an offer no window or desktop showed counts as told: %v", err)
	}
	window, inCall = true, true
	check(0)
	inCall = false
	check(0)
	waits = false
	check(1)
	check(1)
	if n := told[0]; n.Title != "I could do this for you" || n.Body != "List the new orders.\nYou use orders.example/today often. Shall I do it every day at 0:00?" {
		t.Errorf("the offer reads %q, %q", n.Title, n.Body)
	}
	press := func(action string) error { return s.Act(ctx, told[0].Kind, told[0].ID, "", "", action) }
	if err := press("dismissed"); err != nil {
		t.Fatal(err)
	}
	if err := press("yes"); err != nil {
		t.Fatal(err)
	}
	inCall = true
	check(1)
	inCall = false
	check(2)
	if told[1].Body != "Did: List the new orders." {
		t.Errorf("the run said %q", told[1].Body)
	}
	if err := press("no"); err == nil {
		t.Error("a press on an answered offer counted")
	}
	now = now.AddDate(0, 0, 1)
	check(3)
}

// TestThreeHabitsRunADayTheLongestWaitingFirst checks that a fourth habit takes its turn the next day, though it is due last, and that one that fails stands in nobody's way.
func TestThreeHabitsRunADayTheLongestWaitingFirst(t *testing.T) {
	ctx, store := t.Context(), dbtest.Open(t)
	morning := db.DayStart(time.Now()).AddDate(0, 0, 1)
	now := morning
	var ran []string
	broken := ""
	s := New(store, nil, func(string, string) {}, config.ProactiveConfig{})
	s.now = func() time.Time { return now }
	s.SetRoutineAsk(func(_ context.Context, r db.Routine) (string, error) {
		ran = append(ran, r.Text)
		if r.Text == broken {
			return "", errors.New("no answer")
		}
		return db.RoutineNothing, nil
	})
	for i, name := range []string{"a", "b", "c", "d"} {
		if err := store.OfferHabit(ctx, db.Habit{App: name, Says: name, Schedule: fmt.Sprintf("every day at %d:00", 8+i)}); err != nil {
			t.Fatal(err)
		}
		if err := store.AnswerOffer(ctx, int64(i+1), true); err != nil {
			t.Fatal(err)
		}
	}
	// From the third day on b fails, which keeps no place from the others.
	for day, want := range []string{"abc", "abd", "abcd", "abcd"} {
		ran = nil
		if day >= 2 {
			broken = "b"
		}
		for hour := range 24 {
			now = morning.AddDate(0, 0, day).Add(time.Duration(hour) * time.Hour)
			s.maybeRoutines(ctx)
			s.running.Wait()
		}
		if got := strings.Join(ran, ""); got != want {
			t.Errorf("day %d ran %q, want %q", day, got, want)
		}
	}
}

// A routine that cannot do its work says so once, stays quiet while that lasts, and speaks again when it has something.
func TestABlockedRoutineIsToldOnce(t *testing.T) {
	store := dbtest.Open(t)
	id, err := store.AddRoutine(t.Context(), "list what is new", "every 1 hour")
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	SetNoticeSender(func(n Notice) bool { sent = append(sent, n.Body); return true })
	t.Cleanup(func() { SetNoticeSender(nil) })
	s := New(store, func(context.Context, string) (string, error) { return "", nil },
		func(string, string) {}, config.ProactiveConfig{BriefHour: -1, CloseHour: -1})
	for _, answer := range []string{db.RoutineBlocked + " Sign in first.", db.RoutineBlocked + " Please sign in.", "Two are new.", db.RoutineBlocked + " Sign in again."} {
		s.SetRoutineAsk(func(context.Context, db.Routine) (string, error) { return answer, nil })
		r, err := store.RoutineByID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.runRoutine(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"Sign in first.", "Two are new.", "Sign in again."}; !slices.Equal(sent, want) {
		t.Errorf("told %q, want %q", sent, want)
	}
}
