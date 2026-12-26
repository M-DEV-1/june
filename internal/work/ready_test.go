package work

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"june/internal/db"
)

// stepService is a service over an empty store whose page names one text step.
func stepService(t *testing.T, dir string) *Service {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := New(store, t.TempDir(), dir)
	s.Changed = func(Headline, bool) {}
	s.cache.Page = &Page{Parts: []Part{{Item: "owed:7", Tier: Next, Offer: &Offer{Kind: StepAsk, Label: "Draft the message", Goal: "Write Mira a short message."}}}}
	return s
}

func stateOf(s *Service) (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := []Item{{ID: "owed:7", State: NotStarted}}
	p := s.dress(arrange(s.cache.Page, factsOf(items), items, time.Now()), items).Parts[0]
	return p.StepState, p.StepNote
}

// Two presses at once run the step once; a failure is told on the part and can be tried again; an answer that is not the shape asked for is a failure; a result is kept with text and note apart; and a step that ran when June stopped is not running after she starts again.
func TestRunStepOncePerPress(t *testing.T) {
	dir := t.TempDir()
	s := stepService(t, dir)
	hold, asked := make(chan string), make(chan string, 4)
	s.Asker = func(_ context.Context, q string) (string, error) {
		asked <- q
		if a := <-hold; a != "" {
			return a, nil
		}
		return "", errors.New("no model")
	}
	type out struct {
		r   Ready
		err error
	}
	first := make(chan out, 1)
	// Each change of a step is news to the windows, though the headline stays the same.
	var news atomic.Int32
	s.publish(context.Background())
	s.Changed = func(Headline, bool) { news.Add(1) }
	take := func() {
		if err := s.Take(context.Background(), "owed:7", "Draft the message", func(r Ready, err error) { first <- out{r, err} }); err != nil {
			t.Errorf("take: %v", err)
		}
	}
	take()
	if q := <-asked; !strings.Contains(q, "Write Mira a short message.") || !strings.Contains(q, `{"text": "", "note": ""}`) {
		t.Fatalf("asked %q", q)
	}
	if err := s.Take(context.Background(), "owed:7", "", nil); err != ErrStepTaken {
		t.Fatalf("a second press at once: %v", err)
	}
	if state, _ := stateOf(s); state != StepRunning || news.Load() != 1 {
		t.Fatalf("state %q after %d events", state, news.Load())
	}
	// June stops while the step runs: a service started on the same folder does not show it as running.
	again := stepService(t, dir)
	if state, _ := stateOf(again); state != "" {
		t.Fatalf("after a restart: %q", state)
	}
	if err := s.Take(context.Background(), "owed:7", "Another label", nil); err != ErrStepTaken {
		t.Fatalf("a press on a step that has changed: %v", err)
	}
	hold <- ""
	if o := <-first; o.err == nil || news.Load() != 2 {
		t.Fatal("a failed ask gave a result")
	}
	if state, note := stateOf(s); state != StepFailed || note != stepFailedNote {
		t.Fatalf("state %q, note %q", state, note)
	}
	take()
	<-asked
	hold <- "Here you go: Hi Mira!"
	if o := <-first; o.err == nil {
		t.Fatal("an answer out of shape was kept as a text")
	}
	take()
	<-asked
	hold <- `{"text": "", "note": "I could not find the Q1 numbers. Tell me where they are. And a third sentence."}`
	o := <-first
	if o.err != nil || o.r.Text != "" || o.r.Note != "I could not find the Q1 numbers. Tell me where they are." {
		t.Fatalf("%+v, %v", o.r, o.err)
	}
	if err := s.Take(context.Background(), "owed:7", "", nil); err != ErrStepTaken {
		t.Fatalf("a press after it was done: %v", err)
	}
	if err := s.Take(context.Background(), "owed:9", "", nil); err != ErrNoStep {
		t.Fatalf("an item with no step: %v", err)
	}
	// The result is in the file, so it is there after a restart, and goes when the item is done.
	kept := stepService(t, dir)
	if r, ok := kept.cache.Ready["owed:7"]; !ok || r.Note == "" {
		t.Fatalf("kept %+v", kept.cache.Ready)
	}
	kept.mu.Lock()
	kept.dress(&Page{}, []Item{{ID: "owed:7", State: Done}})
	kept.mu.Unlock()
	if len(kept.cache.Ready) != 0 {
		t.Fatal("the result stayed after the item was done")
	}
}

// A coding job's step pressed twice at once starts one job, and a start that fails leaves the step to press again.
func TestTakeStartsAJobOnce(t *testing.T) {
	s := stepService(t, t.TempDir())
	s.cache.Page.Parts[0].Offer = &Offer{Kind: StepJob, Label: "Fix the export", Goal: "Fix it.", Dir: "/w/ledger"}
	var started atomic.Int32
	hold := make(chan error)
	s.StartJob = func(context.Context, string, string) error { started.Add(1); return <-hold }
	first := make(chan error, 1)
	go func() { first <- s.Take(context.Background(), "owed:7", "", nil) }()
	for {
		s.mu.Lock()
		running := s.stepping["owed:7"]
		s.mu.Unlock()
		if running {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.Take(context.Background(), "owed:7", "", nil); err != ErrStepTaken || started.Load() > 1 {
		t.Fatalf("a second press: %v, %d starts", err, started.Load())
	}
	hold <- errors.New("no room")
	if err := <-first; err == nil {
		t.Fatal("a failed start was told as started")
	}
	go func() { first <- s.Take(context.Background(), "owed:7", "", nil) }()
	hold <- nil
	if err := <-first; err != nil || started.Load() != 2 {
		t.Fatalf("the second try: %v, %d starts", err, started.Load())
	}
	if err := s.Take(context.Background(), "owed:7", "", nil); err != ErrStepTaken {
		t.Fatalf("a press after the job was started: %v", err)
	}
}
