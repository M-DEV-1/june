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

	calls, prompt := 0, ""
	reply := `{"n":1,"says":"The new orders and what is due today","goal":"List the new orders"}`
	r := New(store, func(_ context.Context, p string) (string, error) { calls++; prompt = p; return reply, nil }, Probes{}, 23, 9)
	r.now = func() time.Time { return now }
	r.Blocked = func(name string) bool { return name == "Vault" }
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

	for _, bad := range []string{`{"n":0}`, `{"n":2,"says":"a","goal":"b"}`, `{"n":1,"says":"two\nlines","goal":"b"}`, `{"n":1,"says":"` + strings.Repeat("a", maxSaysRunes+1) + `","goal":"b"}`, `{"n":1,"says":"a","goal":""}`} {
		good := reply
		reply = bad
		if got := night(1); len(got) != 0 {
			t.Fatalf("the reply %s made an offer: %+v", bad, got)
		}
		reply = good
	}
	habits := night(1)
	if !strings.Contains(prompt, "1. orders.example/today, 6 days, around 7:46") || strings.Contains(prompt, "2. ") {
		t.Fatalf("the brain was asked about other places than the one habit:\n%s", prompt)
	}
	if len(habits) != 1 || habits[0].State != db.HabitOffered || habits[0].Schedule != "every day at 7:46" {
		t.Fatalf("habits = %+v, want the orders page offered", habits)
	}
	if got := night(0); len(got) != 1 {
		t.Fatalf("a second offer was made: %+v", got)
	}
	if err := store.OfferHabit(ctx, db.Habit{App: "Editor"}, now); err == nil {
		t.Fatal("the store took a second offer beside the first")
	}

	id := habits[0].ID
	for range 2 {
		if err := store.SetHabit(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}
	routines, err := store.Routines(ctx)
	if err != nil || len(routines) != 1 || !routines[0].Habit || routines[0].Text != "List the new orders" {
		t.Fatalf("routines = %+v, %v, want one for the habit", routines, err)
	}
	sched, err := proactive.ParseSchedule(routines[0].Schedule)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 7, 45, 0, 0, time.Local)
	if sched.Due(at, time.Time{}) || !sched.Due(at.Add(time.Minute), time.Time{}) {
		t.Errorf("%q is not due from 7:46", routines[0].Schedule)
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
	if _, ok, err := store.TakeUntoldOffer(ctx, now); !ok || err != nil {
		t.Fatalf("the offer was not there to tell: %v", err)
	}
	now = now.AddDate(0, 0, 7)
	if got := night(0); len(got) != 1 || got[0].State != db.HabitOff {
		t.Errorf("an offer unanswered for 7 days is not off, or the place came back: %+v", got)
	}
}
