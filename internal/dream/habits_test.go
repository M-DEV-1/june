package dream

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/proactive"
)

// TestAHabitIsFoundOfferedOnceAndRefusedForGood follows a florist's store from the count to the offer, the routine and the refusal.
func TestAHabitIsFoundOfferedOnceAndRefusedForGood(t *testing.T) {
	ctx, store := t.Context(), dbtest.Open(t)
	now := time.Date(2026, 12, 20, 23, 30, 0, 0, time.Local) // a Sunday
	visit := func(daysAgo, hour, minute int, app, url, title string) {
		t.Helper()
		at := time.Date(2026, 12, 20-daysAgo, hour, minute, 0, 0, time.Local)
		if _, err := store.DB().Exec(`INSERT INTO episodes (created_at, app, title, url) VALUES (?, ?, ?, ?)`, at.UTC().Format(time.DateTime), app, title, url); err != nil {
			t.Fatal(err)
		}
	}
	for i, day := range []int{9, 7, 6, 4, 2, 1} {
		visit(day, 7, 45+i, "Browser", "https://orders.example/today/"+fmt.Sprint(i), "Orders")
		visit(day, 15, 0, "Browser", "https://orders.example/today", "Orders")
		visit(day, 9, 0, "Browser", "", "New Tab")
		visit(day, 9, 0, "Browser", "https://gifts.example/", "Gifts - Browser (Incognito)")
		visit(day, 9, 0, "Vault", "", "Passwords")
	}
	for day := range 3 {
		visit(day, 10, 0, "Browser", "https://news.example/", "News")
	}
	for i := range 40 {
		visit(i%14, 12, 0, "Browser", fmt.Sprintf("https://once%d.example/", i), "Once")
	}

	if _, err := store.DB().Exec(`INSERT INTO hypotheses (statement, status, born) VALUES ('Pays with card 4111 1111 1111 1111', 'promoted', '2026-12-01')`); err != nil {
		t.Fatal(err)
	}
	const says, also = "List the new orders and what is due today.", "Count the stock."
	seen := func(day time.Time) {
		for _, ago := range []int{1, 5, 9} {
			at := day.AddDate(0, 0, -ago)
			if _, err := store.DB().Exec(`INSERT INTO episodes (created_at, app, title, url) VALUES (?, 'Browser', 'Orders', 'https://orders.example/today')`, at.UTC().Format(time.DateTime)); err != nil {
				t.Fatal(err)
			}
		}
	}
	calls, prompt := 0, ""
	reply := `{"n":1,"says":"` + says + `"}`
	r := New(store, func(_ context.Context, p string) (string, error) { calls++; prompt = p; return reply, nil }, Probes{}, 23, 9)
	r.now = func() time.Time { return now }
	r.Blocked = func(name string) bool { return name == "Vault" }
	r.Also = func(place string) string { return map[string]string{"orders.example/today": also}[place] }
	night := func(wantCalls int) []db.Habit {
		t.Helper()
		calls = 0
		if err := r.habitsStage(ctx, "2026-12-20"); err != nil {
			t.Fatal(err)
		}
		if calls != wantCalls {
			t.Fatalf("%d calls to the brain, want %d", calls, wantCalls)
		}
		habits, err := store.Habits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return habits
	}

	for _, bad := range []string{`{"n":0}`, `{"n":2,"says":"a"}`, `{"n":1,"says":"two\nlines"}`, `{"n":1,"says":"hid\u200bden"}`, `{"n":1,"says":"` + strings.Repeat("a", maxSaysRunes+1) + `"}`, `{"n":1,"says":""}`} {
		good := reply
		reply = bad
		if got := night(1); len(got) != 0 {
			t.Fatalf("the reply %s made an offer: %+v", bad, got)
		}
		reply = good
	}
	habits := night(1)
	if !strings.Contains(prompt, "1. orders.example/today, 6 days, around 7:46") || strings.Contains(prompt, "2. ") || strings.Contains(prompt, "4111") {
		t.Fatalf("the brain was asked about other places than the one habit, or read a card number:\n%s", prompt)
	}
	if len(habits) != 1 || habits[0].State != db.HabitOffered || habits[0].Schedule != "every day at 7:45" {
		t.Fatalf("habits = %+v, want the orders page offered", habits)
	}
	if got := night(0); len(got) != 1 {
		t.Fatalf("a second offer was made: %+v", got)
	}
	if err := store.OfferHabit(ctx, db.Habit{App: "Editor"}); err == nil {
		t.Fatal("the store took a second offer beside the first")
	}

	id := habits[0].ID
	for range 2 {
		if err := store.SetHabit(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}
	routines, err := store.Routines(ctx)
	if err != nil || len(routines) != 1 || !routines[0].Habit || routines[0].Text != says+" "+also {
		t.Fatalf("routines = %+v, %v, want one for the habit", routines, err)
	}
	sched, err := proactive.ParseSchedule(routines[0].Schedule)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 7, 44, 0, 0, time.Local)
	if sched.Due(at, time.Time{}) || !sched.Due(at.Add(time.Minute), time.Time{}) {
		t.Errorf("%q is not due from 7:45", routines[0].Schedule)
	}

	if err := store.DeleteRoutine(ctx, routines[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := night(0); got[0].State != db.HabitOff {
		t.Errorf("the habit is %q after its routine was deleted, want off", got[0].State)
	}
	if err := store.ForgetHabit(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := night(1); len(got) != 1 || got[0].State != db.HabitOffered {
		t.Fatalf("a forgotten place was not offered again: %+v", got)
	}
	offered := now
	if err := store.MarkOfferTold(ctx, newest(t, store).ID, now); err != nil {
		t.Fatal(err)
	}
	now = offered.AddDate(0, 0, 7)
	if got := night(0); len(got) != 0 {
		t.Errorf("an offer unanswered for 7 days still stands, or the place came back at once: %+v", got)
	}
	seen(now.AddDate(0, 0, 30))
	now = now.AddDate(0, 0, 29)
	if got := night(0); len(got) != 0 {
		t.Errorf("a missed place came back before 30 days: %+v", got)
	}
	now = now.AddDate(0, 0, 1)
	if got := night(1); len(got) != 1 {
		t.Fatal("a missed place never came back")
	}
	if err := store.AnswerOffer(ctx, newest(t, store).ID, false); err != nil {
		t.Fatal(err)
	}
	seen(now.AddDate(1, 0, 0))
	now = now.AddDate(1, 0, 0)
	if got := night(0); len(got) != 1 || got[0].State != db.HabitOff {
		t.Errorf("a refused place came back: %+v", got)
	}
}

// newest is the newest habit in the store.
func newest(t *testing.T, store *db.Store) db.Habit {
	t.Helper()
	habits, err := store.Habits(t.Context())
	if err != nil || len(habits) == 0 {
		t.Fatalf("no habit: %v", err)
	}
	return habits[0]
}

// TestAVisitPastMidnightIsPreparedForEveryDay checks that evenings of weekdays that start after midnight are not scheduled for weekdays, which would miss Friday's.
func TestAVisitPastMidnightIsPreparedForEveryDay(t *testing.T) {
	store := dbtest.Open(t)
	now := time.Date(2026, 12, 18, 23, 0, 0, 0, time.Local) // a Friday
	for _, c := range []struct {
		app  string
		hour int
		want string
	}{{"Late", 25, "every day at 1:00"}, {"Early", 9, "on weekdays at 9:00"}} {
		for _, day := range []int{8, 9, 10, 16} {
			at := time.Date(2026, 12, day, c.hour, 0, 0, 0, time.Local)
			if _, err := store.DB().Exec(`INSERT INTO episodes (created_at, app, title) VALUES (?, ?, 'x')`, at.UTC().Format(time.DateTime), c.app); err != nil {
				t.Fatal(err)
			}
		}
		places, err := store.Places(t.Context(), now, func(app string) bool { return app != "" && app != c.app })
		if err != nil || len(places) != 1 || schedule(places[0]) != c.want {
			t.Errorf("%s: %+v, %v, want %q", c.app, places, err, c.want)
		}
	}
}
