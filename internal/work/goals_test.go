package work

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/db"
)

// A goal keeps its id from one page to the next when the writer gives it again, no id is ever given twice, the goals the owner named come first and are never changed or crowded out, an item stands in one goal, and only real items and threads are kept.
func TestGoalsKeepTheirIdsAndTheOwnersNames(t *testing.T) {
	list := List{Items: []Item{{ID: "session:a"}, {ID: "job:b"}}}
	current := []Goal{{ID: "g1", Name: "Lantern"}, {ID: "g4", Name: "Tax return", Named: true}, {ID: "g2", Name: "Mum's move", Named: true}}
	threads := []Thread{{ID: 7, Subject: "x"}}
	drawn := []drawnGoal{{ID: "g1", Name: "Lantern launch", Items: []int{1, 9}, Threads: []int64{7, 8}}, {ID: "g4", Name: "Taxes", Items: []int{1, 2}}, {ID: "g1", Name: "Invoices", Items: []int{2}}, {ID: "made-up", Name: "Garden"}, {ID: "", Name: "A name of far too many words"}}
	got, seq := goals(drawn, current, list, threads, 8)
	var ids, names []string
	for _, g := range got {
		ids, names = append(ids, g.ID), append(names, g.Name)
	}
	if !slices.Equal(ids, []string{"g4", "g2", "g1", "g9", "g10"}) || !slices.Equal(names, []string{"Tax return", "Mum's move", "Lantern launch", "Invoices", "Garden"}) || seq != 10 {
		t.Fatalf("ids %v, names %v, seq %d", ids, names, seq)
	}
	if !slices.Equal(got[0].Items, []string{"session:a", "job:b"}) || len(got[2].Items) != 0 || !slices.Equal(got[2].Threads, []int64{7}) || len(got[3].Items) != 0 {
		t.Fatalf("goals = %+v", got)
	}
	var many []drawnGoal
	for range 9 {
		many = append(many, drawnGoal{Name: "Goal"})
	}
	crowded, _ := goals(many, current, list, nil, 0)
	if len(crowded) != goalsMost || crowded[0].ID != "g4" || crowded[1].ID != "g2" {
		t.Fatalf("crowded = %+v", crowded)
	}
	// A page that comes back with no goals does not let the numbers start again.
	if _, seq := goals(nil, nil, list, nil, 10); seq != 10 {
		t.Fatalf("seq = %d", seq)
	}
}

// A name the owner gives while the page is written is kept, an empty name gives the goal back to June, and an unknown goal is refused.
func TestNameGoal(t *testing.T) {
	s := &Service{path: t.TempDir() + "/work.json"}
	s.cache.Page = &Page{Goals: []Goal{{ID: "g1", Name: "Lantern"}}}
	if err := s.NameGoal("g1", "Guesthouse"); err != nil || !s.cache.Page.Goals[0].Named || s.cache.Page.Goals[0].Name != "Guesthouse" {
		t.Fatalf("%+v, %v", s.cache.Page.Goals, err)
	}
	// What write() does after the model call: the goals are read again, so the name given meanwhile stands.
	page, err := check(`{"lead":"Lantern takes bookings.","goals":[{"id":"g1","name":"Lantern site"}]}`, List{}, time.Now(), s.cache.Page.Goals, nil, 1)
	if err != nil || page.Goals[0].Name != "Guesthouse" || !page.Goals[0].Named {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if err := s.NameGoal("g1", ""); err != nil || s.cache.Page.Goals[0].Named || s.cache.Page.Goals[0].Name != "Guesthouse" {
		t.Fatalf("%+v, %v", s.cache.Page.Goals, err)
	}
	if err := s.NameGoal("g9", "x"); err != ErrNoGoal {
		t.Fatalf("err = %v", err)
	}
}

// The two sentences are held to their word counts by dropping whole sentences, and what June has ready is said only about a ready item, while that item is there and unchanged.
func TestCheckHoldsTheLeadAndAheadToTheirRules(t *testing.T) {
	now := time.Now()
	list := List{Items: []Item{{ID: "session:a", Title: "One", State: NeedsYou}, {ID: "draft:1", Source: "draft", Title: "Olu", Draft: "Thursday.", State: NeedsYou}}}
	answer := `{"lead":"Lantern takes bookings now. The invoices still lose the last row of every single export they make.","ahead":"I have a reply ready.","ahead_item":%d,"parts":[{"item":1,"tier":"now","text":"One waits."}],"goals":[{"id":"","name":"Lantern","items":[1]}]}`
	page, err := check(fmt.Sprintf(answer, 1), list, now, nil, nil, 0)
	if err != nil || page.Lead != "Lantern takes bookings now." || page.Ahead != "" || page.AheadItem != "" || len(page.Goals) != 1 || page.Goals[0].ID != "g1" {
		t.Fatalf("page = %+v, error %v", page, err)
	}
	if page, _ = check(fmt.Sprintf(answer, 2), list, now, nil, nil, 0); page.Ahead != "I have a reply ready." || page.AheadItem != "draft:1" {
		t.Fatalf("ahead = %q about %q", page.Ahead, page.AheadItem)
	}
	if got := arrange(page, factsOf(list.Items), list.Items, now); got.Ahead == "" || got.AheadItem != "draft:1" {
		t.Fatalf("ahead went with nothing changed: %+v", got)
	}
	if got := arrange(page, factsOf(list.Items), list.Items[:1], now); got.Ahead != "" || len(got.Goals) != 1 {
		t.Fatalf("with the draft gone: ahead %q, goals %+v", got.Ahead, got.Goals)
	}
	changed := slices.Clone(list.Items)
	changed[1].Title = "Olu asks again"
	if got := arrange(page, factsOf(list.Items), changed, now); got.Ahead != "" {
		t.Fatalf("with the draft changed: ahead %q", got.Ahead)
	}
	if p := prompt(list, nil, "", now, []Goal{{ID: "g3", Name: "Lantern", Named: true}}, []Thread{{ID: 7, Subject: "Booking page"}}); !strings.Contains(p, `goal {"id":"g3","name":"Lantern","named_by_owner":true}`) || !strings.Contains(p, `thread {"id":7,"subject":"Booking page"}`) {
		t.Fatal(p[:600])
	}
}

// The day is today and the last earlier day with captures within a week, in ten-minute stretches of the local clock, also where the zone sits 45 minutes off the hour, each with the goal most of its captures belong to.
func TestSeenDaysGroupsCapturesByLocalClockAndGoal(t *testing.T) {
	zone := time.FixedZone("plus 5:45", 5*3600+45*60)
	now := time.Date(2026, 3, 4, 15, 0, 0, 0, zone)
	at := func(day, h, m int) time.Time { return time.Date(2026, 3, day, h, m, 0, 0, zone) }
	goals := []Goal{{ID: "g1", Threads: []int64{7}}, {ID: "g2", Threads: []int64{9}}}
	moments := []db.EpisodeMoment{{At: at(4, 9, 1).UTC(), Threads: []int64{7}}, {At: at(4, 9, 4).UTC(), Threads: []int64{9}}, {At: at(4, 9, 8).UTC(), Threads: []int64{9}}, {At: at(4, 9, 12).UTC()}, {At: at(1, 23, 55).UTC(), Threads: []int64{7}}, {At: at(2, 0, 3).UTC()}, {At: at(4, 16, 0).UTC()}, {At: at(4, 9, 0).AddDate(0, 0, -9).UTC()}}
	got := seenDays(moments, goals, now)
	want := []Day{{"2026-03-02", []Stretch{{at(2, 0, 0), 1, ""}}}, {"2026-03-04", []Stretch{{at(4, 9, 0), 3, "g2"}, {at(4, 9, 10), 1, ""}}}}
	if len(got) != 2 || got[0].Date != want[0].Date || !slices.Equal(got[0].Stretches, want[0].Stretches) || got[1].Date != want[1].Date || !slices.Equal(got[1].Stretches, want[1].Stretches) {
		t.Fatalf("days = %+v", got)
	}
}
