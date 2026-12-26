package work

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// aheadService is a service whose page names text steps for the given items, with preparing switched on.
func aheadService(t *testing.T, ids ...string) (*Service, []Item) {
	s := stepService(t, t.TempDir())
	s.Ahead = func() bool { return true }
	s.Asker = func(context.Context, string) (string, error) { return "", errors.New("not asked in this test") }
	s.cache.Page = &Page{}
	var items []Item
	for _, id := range ids {
		items = append(items, Item{ID: id, State: NotStarted, Title: "About " + id})
		s.cache.Page.Parts = append(s.cache.Page.Parts, Part{Item: id, Offer: &Offer{Kind: StepAsk, Label: "Draft it", Goal: "Write it."}})
	}
	return s, items
}

func next(s *Service, items []Item) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, _ := s.nextAhead(items)
	return it.ID
}

// June takes the first allowed text step in the page's order, and none while she is switched off, paused or a call is recorded, none beyond three of her own texts standing, none for an item with a result, put off or done, and never a job or an opening.
func TestNextAheadKeepsToItsLimits(t *testing.T) {
	s, items := aheadService(t, "task:1", "task:2", "task:3", "task:4", "task:5")
	if got := next(s, items); got != "task:1" {
		t.Fatalf("first: %q", got)
	}
	for name, set := range map[string]func(on bool){
		"off":    func(on bool) { s.Ahead = func() bool { return !on } },
		"unset":  func(on bool) { s.Ahead = map[bool]func() bool{true: nil, false: func() bool { return true }}[on] },
		"paused": func(on bool) { s.Paused = func() bool { return on } },
		"a call": func(on bool) { s.Recording = func() bool { return on } },
	} {
		set(true)
		if got := next(s, items); got != "" {
			t.Fatalf("%s: took %q", name, got)
		}
		set(false)
	}
	s.cache.Page.Parts[0].Offer.Kind = StepJob
	s.cache.Page.Parts[1].Offer.Kind = StepOpen
	items[2].State = SetAside
	s.cache.Ready = map[string]Ready{"task:4": {Text: "Hi."}}
	if got := next(s, items); got != "task:5" {
		t.Fatalf("after a job, an opening, one put off and one with a result: %q", got)
	}
	fresh, stale := time.Now().Add(-time.Hour), time.Now().Add(-aheadFor-time.Hour)
	s.cache.Ready = map[string]Ready{"a": {Ahead: true, At: fresh}, "b": {Ahead: true, At: fresh}, "c": {Ahead: true, Note: "x", At: fresh}}
	if got := next(s, items); got != "" {
		t.Fatalf("with three of her own standing: %q", got)
	}
	// A text of hers the owner has not read for two days no longer holds a place.
	s.cache.Ready = map[string]Ready{"a": {Ahead: true, At: fresh}, "b": {Ahead: true, At: fresh}, "c": {Ahead: true, At: stale}}
	if got := next(s, items); got != "task:4" {
		t.Fatalf("with one of her three gone stale: %q", got)
	}
	s.cache.Ready = map[string]Ready{"a": {Ahead: true, At: fresh}, "b": {Ahead: true, At: fresh}, "c": {Text: "pressed by the owner", At: fresh}}
	if got := next(s, items); got != "task:4" {
		t.Fatalf("with two of her own and one the owner pressed: %q", got)
	}
}

// A step June failed at by herself is not taken again while the item is as it was, however the page words it; another kind of step or an item that has moved is taken; a press while she prepares is taken as a press and told how it ended; and what she made alone is marked as hers.
func TestPrepareTakesAStepOnceAndAPressJoinsIt(t *testing.T) {
	s, items := aheadService(t, "task:1")
	s.cache.Tried = map[string]tried{"task:1": {StepAsk, items[0].fact()}}
	s.cache.Page.Parts[0].Offer = &Offer{Kind: StepAsk, Label: "Write the note", Goal: "Other words for the same thing."}
	if got := next(s, items); got != "" {
		t.Fatalf("a reworded step ran again: %q", got)
	}
	moved := []Item{items[0]}
	moved[0].Title = "About task:1, now with a date"
	if got := next(s, moved); got != "task:1" {
		t.Fatalf("an item that moved: %q", got)
	}
	s.cache.Tried["task:1"] = tried{StepJob, items[0].fact()}
	if got := next(s, items); got != "task:1" {
		t.Fatalf("another kind of step: %q", got)
	}

	// The whole run, on an item the list really has: a failure is remembered, and a press during the run joins it.
	s, _ = aheadService(t)
	s.cache.Page = &Page{Parts: []Part{{Item: "task:1", Offer: &Offer{Kind: StepAsk, Label: "Draft it", Goal: "Write it."}}}}
	if _, err := s.store.AddUserTask(context.Background(), "Send Mira the numbers", 0); err != nil {
		t.Fatalf("no task could be made: %v", err)
	}
	asked, answer := make(chan bool, 4), make(chan string)
	ahead := 0
	s.Asker = func(context.Context, string) (string, error) {
		t.Error("a text of her own was asked as a pressed one")
		return "", nil
	}
	s.AskerAhead = func(context.Context, string) (string, error) {
		ahead++
		asked <- true
		if a := <-answer; a != "" {
			return a, nil
		}
		return "", errors.New("no model")
	}
	ran := make(chan bool)
	go func() { s.prepare(context.Background()); ran <- true }()
	<-asked
	told := make(chan error, 1)
	if err := s.Take(context.Background(), "task:1", "Another label", nil); err != ErrStepTaken {
		t.Fatalf("a press for a step that is not the one running: %v", err)
	}
	if err := s.Take(context.Background(), "task:1", "Draft it", func(_ Ready, err error) { told <- err }); err != nil {
		t.Fatalf("a press while she prepares: %v", err)
	}
	answer <- ""
	select {
	case err := <-told:
		if err == nil {
			t.Fatal("the press was told of a text that failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the press was never told")
	}
	<-ran
	if ahead != 1 || len(s.cache.Tried) != 1 {
		t.Fatalf("%d asks, tried %+v", ahead, s.cache.Tried)
	}
	// The owner pressed, so the failure is theirs and the part says so.
	s.mu.Lock()
	why := s.stepFailed["task:1"]
	s.stepFailed, s.cache.Tried = map[string]string{}, nil
	s.mu.Unlock()
	if why == "" {
		t.Fatal("a pressed step that failed says nothing")
	}
	// A failure of a step nobody pressed is not told: the part offers the step as before, and it is not taken again.
	go func() { s.prepare(context.Background()); ran <- true }()
	<-asked
	answer <- ""
	<-ran
	s.mu.Lock()
	why, running := s.stepFailed["task:1"], s.stepping["task:1"]
	s.mu.Unlock()
	if why != "" || running || ahead != 2 || len(s.cache.Tried) != 1 {
		t.Fatalf("after her own failure: note %q, running %v, %d asks, tried %+v", why, running, ahead, s.cache.Tried)
	}
	go func() { s.prepare(context.Background()); ran <- true }()
	<-ran
	if ahead != 2 {
		t.Fatalf("the failed step ran again: %d asks", ahead)
	}
	s.mu.Lock()
	s.cache.Tried = nil
	s.mu.Unlock()
	go func() { s.prepare(context.Background()); ran <- true }()
	<-asked
	answer <- `{"text": "Hi Mira.", "note": ""}`
	<-ran
	if r := s.cache.Ready["task:1"]; r.Text != "Hi Mira." || !r.Ahead {
		t.Fatalf("what she made alone: %+v", r)
	}
}

// A page that is written sets June to prepare the text step it names, with no press.
func TestAWrittenPageIsPreparedFor(t *testing.T) {
	s, _ := aheadService(t)
	s.cache.Page = nil
	if _, err := s.store.AddUserTask(context.Background(), "Send Mira the numbers", 0); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	s.running = ctx
	s.ready.Store(true)
	s.Brain = func(context.Context, string) (string, error) {
		return `{"lead":"Mira waits for the numbers.","parts":[{"item":1,"tier":"next","text":"Send Mira the numbers","offer":{"kind":"ask","label":"Draft the message","goal":"Write Mira a short message."}}]}`, nil
	}
	asked := make(chan string, 1)
	s.AskerAhead = func(_ context.Context, q string) (string, error) {
		asked <- q
		return `{"text": "Hi Mira.", "note": ""}`, nil
	}
	s.write()
	select {
	case q := <-asked:
		if !strings.Contains(q, "Write Mira a short message.") {
			t.Fatalf("asked %q", q)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the page was written and nothing was prepared")
	}
	for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		r := s.cache.Ready["task:1"]
		s.mu.Unlock()
		if r.Text == "Hi Mira." && r.Ahead {
			return
		}
	}
	t.Fatal("what she prepared was not kept as hers")
}

// A step cut off because June stops is not a step she failed at.
func TestAStepCutOffByAStopIsTakenAgain(t *testing.T) {
	s, _ := aheadService(t)
	s.cache.Page = &Page{Parts: []Part{{Item: "task:1", Offer: &Offer{Kind: StepAsk, Label: "Draft it", Goal: "Write it."}}}}
	if _, err := s.store.AddUserTask(context.Background(), "Send Mira the numbers", 0); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	runs := 0
	s.AskerAhead = func(ctx context.Context, _ string) (string, error) {
		runs++
		stop()
		return "", ctx.Err()
	}
	s.prepare(ctx)
	if runs != 1 || len(s.cache.Tried) != 0 {
		t.Errorf("%d runs, remembered as failed: %v", runs, s.cache.Tried)
	}
}
