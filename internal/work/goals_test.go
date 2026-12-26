package work

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// A goal keeps its id from one page to the next when the writer gives it again, a new or repeated id is replaced by a fresh one, a name the owner chose is never changed or dropped, and only real items and threads are kept.
func TestGoalsKeepTheirIdsAndTheOwnersNames(t *testing.T) {
	list := List{Items: []Item{{ID: "session:a"}, {ID: "job:b"}}}
	current := []Goal{{ID: "g1", Name: "Lantern"}, {ID: "g4", Name: "Tax return", Named: true}, {ID: "g2", Name: "Mum's move", Named: true}}
	threads := []Thread{{ID: 7, Subject: "x"}}
	drawn := []drawnGoal{{ID: "g1", Name: "Lantern launch", Items: []int{1, 9}, Threads: []int64{7, 8}}, {ID: "g4", Name: "Taxes"}, {ID: "g1", Name: "Invoices", Items: []int{2}}, {ID: "made-up", Name: "Garden"}, {ID: "", Name: "A name of far too many words"}}
	got := goals(drawn, current, list, threads)
	var ids, names []string
	for _, g := range got {
		ids, names = append(ids, g.ID), append(names, g.Name)
	}
	if !slices.Equal(ids, []string{"g1", "g4", "g5", "g6", "g2"}) || !slices.Equal(names, []string{"Lantern launch", "Tax return", "Invoices", "Garden", "Mum's move"}) {
		t.Fatalf("ids %v, names %v", ids, names)
	}
	if !slices.Equal(got[0].Items, []string{"session:a"}) || !slices.Equal(got[0].Threads, []int64{7}) || !got[1].Named {
		t.Fatalf("goals = %+v", got)
	}
	var many []drawnGoal
	for range 9 {
		many = append(many, drawnGoal{Name: "Goal"})
	}
	if n := len(goals(many, nil, list, nil)); n != goalsMost {
		t.Fatalf("%d goals", n)
	}
}

// The two sentences are held to their word counts by dropping whole sentences, and what June has ready is said only when something is.
func TestCheckHoldsTheLeadAndAheadToTheirRules(t *testing.T) {
	now := time.Now()
	list := List{Items: []Item{{ID: "session:a", Title: "One", State: NeedsYou}}}
	answer := `{"lead":"Lantern takes bookings now. The invoices still lose the last row of every single export they make.","ahead":"I have a reply ready.","parts":[{"item":1,"tier":"now","text":"One waits."}],"goals":[{"id":"","name":"Lantern","items":[1]}]}`
	page, err := check(answer, list, now, nil, nil)
	if err != nil || page.Lead != "Lantern takes bookings now." || page.Ahead != "" || len(page.Goals) != 1 || page.Goals[0].ID != "g1" {
		t.Fatalf("page = %+v, error %v", page, err)
	}
	list.Items = append(list.Items, Item{ID: "draft:1", Source: "draft", Draft: "Thursday.", State: NeedsYou})
	if page, _ = check(answer, list, now, nil, nil); page.Ahead != "I have a reply ready." {
		t.Fatalf("ahead = %q", page.Ahead)
	}
	if got := arrange(page, factsOf(list.Items), list.Items[:1], now); got.Ahead != "" || len(got.Goals) != 1 {
		t.Fatalf("with the draft gone: ahead %q, goals %+v", got.Ahead, got.Goals)
	}
	if p := prompt(list, nil, "", now, []Goal{{ID: "g3", Name: "Lantern", Named: true}}, []Thread{{ID: 7, Subject: "Booking page"}}); !strings.Contains(p, `goal {"id":"g3","name":"Lantern","named_by_owner":true}`) || !strings.Contains(p, `thread {"id":7,"subject":"Booking page"}`) {
		t.Fatal(p[:600])
	}
}

// The day is ten-minute stretches of yesterday and today, each with the goal most of its captures belong to and nothing else about them.
func TestDayGroupsCapturesIntoStretchesByGoal(t *testing.T) {
	now := time.Date(2026, 3, 4, 15, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return time.Date(2026, 3, 4, h, m, 0, 0, time.UTC) }
	goals := []Goal{{ID: "g1", Threads: []int64{7}}, {ID: "g2", Threads: []int64{9}}}
	moments := []Moment{{at(9, 1), []int64{7}}, {at(9, 4), []int64{9}}, {at(9, 8), []int64{9}}, {at(9, 12), nil}, {at(9, 1).AddDate(0, 0, -3), []int64{7}}, {at(16, 0), []int64{7}}}
	got := day(moments, goals, now)
	want := []Stretch{{at(9, 0), 10, 3, "g2"}, {at(9, 10), 10, 1, ""}}
	if !slices.Equal(got, want) {
		t.Fatalf("day = %+v", got)
	}
}
