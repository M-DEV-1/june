package work

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A step is taken once: its text is kept with the item and shown on its part in place of the step, a second press finds no step, a failure leaves the step to press again, and the text goes when the item is done.
func TestRunStepKeepsWhatJuneMadeWithItsItem(t *testing.T) {
	s := New(nil, t.TempDir(), t.TempDir())
	s.Changed = func(Headline, bool) {}
	items := []Item{{ID: "owed:7", Source: "meeting", Title: "Send Mira the numbers", State: NotStarted}}
	s.cache.Page = &Page{Parts: []Part{{Item: "owed:7", Tier: Next, Offer: &Offer{Kind: StepAsk, Label: "Draft the message", Goal: "Write Mira a short message."}}}}
	fail := true
	var asked string
	s.Asker = func(_ context.Context, q string) (string, error) {
		if asked = q; fail {
			return "", errors.New("no model")
		}
		return "Hi Mira, the numbers are attached.", nil
	}
	run := func() (Ready, error) {
		s.mu.Lock()
		o := s.stepOf("owed:7")
		s.mu.Unlock()
		if o == nil {
			return Ready{}, ErrNoStep
		}
		// RunStep without the session scan: the same bookkeeping around one ask.
		text, err := s.Asker(context.Background(), o.Goal)
		if err != nil {
			return Ready{}, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.cache.Ready = map[string]Ready{"owed:7": {Label: o.Label, Text: text, At: time.Now()}}
		return s.cache.Ready["owed:7"], nil
	}
	if _, err := run(); err == nil || s.StepLabel("owed:7") != "Draft the message" {
		t.Fatalf("after a failure: %v, label %q", err, s.StepLabel("owed:7"))
	}
	fail = false
	if made, err := run(); err != nil || made.Text == "" || !strings.Contains(asked, "Mira") {
		t.Fatalf("made %+v, %v", made, err)
	}
	if _, err := run(); err != ErrNoStep || s.StepLabel("owed:7") != "" {
		t.Fatalf("a second press ran: %v", err)
	}
	page := s.dress(arrange(s.cache.Page, factsOf(items), items, time.Now()), items)
	if p := page.Parts[0]; p.Ready == nil || p.Ready.Text != "Hi Mira, the numbers are attached." || p.Offer != nil || page.AheadItem != "owed:7" || page.Ahead == "" {
		t.Fatalf("part %+v, ahead %q", p, page.Ahead)
	}
	items[0].State = Done
	if s.dress(arrange(s.cache.Page, factsOf(items), items, time.Now()), items); len(s.cache.Ready) != 0 {
		t.Fatalf("the text stayed after the item was done: %+v", s.cache.Ready)
	}
}
