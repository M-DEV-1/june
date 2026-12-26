package ipc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"june/internal/agent"
	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/pulls"
)

// TestHabitRoutes checks each press, and that a habit's routine run by hand uses the ask that can only read.
func TestHabitRoutes(t *testing.T) {
	store := dbtest.Open(t)
	if err := store.OfferHabit(t.Context(), db.Habit{Place: "ledger.example", Says: "List what is unpaid. " + pulls.Offer, Schedule: "weekdays at 9:00"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for pattern, h := range Habits(store) {
		mux.HandleFunc(pattern, h)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	state := func() string {
		var list []HabitView
		getJSON(t, srv, "/habits", &list)
		if len(list) == 0 {
			return ""
		}
		return list[0].State
	}
	for _, step := range []struct{ press, want string }{{"yes", "on"}, {"off", "off"}, {"yes", "on"}, {"no", "off"}, {"yes", "on"}} {
		if code := postJSON(t, srv, "/habits/1/"+step.press, `{}`, nil); code != http.StatusNoContent || state() != step.want {
			t.Fatalf("%s answered %d and left the habit %q, want %q", step.press, code, state(), step.want)
		}
	}
	routines, err := store.Routines(t.Context())
	if err != nil || len(routines) != 1 {
		t.Fatalf("routines = %+v, %v, want one", routines, err)
	}
	s, routineSrv := newRoutinesServer(t, &fakeAsker{}, store)
	prepared, reviews, asked := make(chan []string, 1), 0, ""
	s.ReviewPulls = func() { reviews++ }
	s.Prepare = func(_ context.Context, q string, links []string) (agent.TurnTrace, error) {
		asked = q
		prepared <- links
		return agent.TurnTrace{Answer: db.RoutineNothing}, nil
	}
	postJSON(t, routineSrv, "/routines/"+strconv.FormatInt(routines[0].ID, 10)+"/run", `{}`, nil)
	select {
	case links := <-prepared:
		if len(links) != 1 || links[0] != "https://ledger.example" {
			t.Errorf("the ask may open %v, want only the habit's page", links)
		}
		if reviews != 1 || strings.Contains(asked, pulls.Offer) {
			t.Errorf("%d looks for pull requests, want one, and none asked of the text:\n%s", reviews, asked)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the habit's routine did not go to the ask that can only read")
	}
	if code := postJSON(t, srv, "/habits/1/forget", `{}`, nil); code != http.StatusNoContent || state() != "" {
		t.Errorf("forget answered %d", code)
	}
	if code := postJSON(t, srv, "/habits/1/yes", `{}`, nil); code != http.StatusNotFound {
		t.Errorf("a forgotten habit answered %d, want 404", code)
	}
}
