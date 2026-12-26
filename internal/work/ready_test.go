package work

import (
	"context"
	"errors"
	"strings"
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
	go func() { r, err := s.RunStep(context.Background(), "owed:7"); first <- out{r, err} }()
	if q := <-asked; !strings.Contains(q, "Write Mira a short message.") || !strings.Contains(q, `{"text": "", "note": ""}`) {
		t.Fatalf("asked %q", q)
	}
	if _, err := s.RunStep(context.Background(), "owed:7"); err != ErrStepTaken {
		t.Fatalf("a second press at once: %v", err)
	}
	if err := s.Step(context.Background(), "owed:7"); err != ErrStepTaken {
		t.Fatalf("the route's press at once: %v", err)
	}
	if state, _ := stateOf(s); state != StepRunning {
		t.Fatalf("state %q", state)
	}
	// June stops while the step runs: a service started on the same folder does not show it as running.
	again := stepService(t, dir)
	if state, _ := stateOf(again); state != "" {
		t.Fatalf("after a restart: %q", state)
	}
	hold <- ""
	if o := <-first; o.err == nil {
		t.Fatal("a failed ask gave a result")
	}
	if state, note := stateOf(s); state != StepFailed || !strings.Contains(note, "no model") {
		t.Fatalf("state %q, note %q", state, note)
	}
	go func() { r, err := s.RunStep(context.Background(), "owed:7"); first <- out{r, err} }()
	<-asked
	hold <- "Here you go: Hi Mira!"
	if o := <-first; o.err == nil {
		t.Fatal("an answer out of shape was kept as a text")
	}
	go func() { r, err := s.RunStep(context.Background(), "owed:7"); first <- out{r, err} }()
	<-asked
	hold <- `{"text": "", "note": "I could not find the Q1 numbers. Tell me where they are. And a third sentence."}`
	o := <-first
	if o.err != nil || o.r.Text != "" || o.r.Note != "I could not find the Q1 numbers. Tell me where they are." {
		t.Fatalf("%+v, %v", o.r, o.err)
	}
	if _, err := s.RunStep(context.Background(), "owed:7"); err != ErrStepTaken {
		t.Fatalf("a press after it was done: %v", err)
	}
	if err := s.Step(context.Background(), "owed:9"); err != ErrNoStep {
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
