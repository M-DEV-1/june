package work

import (
	"context"
	"errors"
	"fmt"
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

// A step whose result asked the owner for something runs again with what they tell June, their words and her note in the question with secret values taken out; a failed second run puts the note back; a plain press on the finished step is still refused; and the goal is the result's own, so it holds after the page has been written anew without that step.
func TestTellRunsTheStepAgainWithTheOwnersWords(t *testing.T) {
	s := stepService(t, t.TempDir())
	answers, asked := make(chan string, 1), make(chan string, 4)
	s.Asker = func(_ context.Context, q string) (string, error) {
		asked <- q
		if a := <-answers; a != "" {
			return a, nil
		}
		return "", errors.New("no model")
	}
	done := make(chan error, 1)
	last := ""
	wait := func(start error) error {
		if start != nil {
			return start
		}
		last = <-asked
		return <-done
	}
	tell := func(told string) error {
		return s.Tell(context.Background(), "owed:7", told, func(_ Ready, err error) { done <- err })
	}
	if err := tell("they are in the March note"); err != ErrNoStep {
		t.Fatalf("with no result: %v", err)
	}
	answers <- `{"text": "", "note": "I could not find the Q1 numbers. Where are they?"}`
	if err := wait(s.Take(context.Background(), "owed:7", "", func(_ Ready, err error) { done <- err })); err != nil {
		t.Fatal(err)
	}
	// The page is written anew and no longer names the step.
	s.mu.Lock()
	s.cache.Page.Parts[0].Offer = nil
	s.mu.Unlock()
	if err := s.Take(context.Background(), "owed:7", "", nil); err == nil {
		t.Fatal("a plain press on a finished step ran")
	}
	if err := tell("  "); err != ErrStepTaken {
		t.Fatalf("with no words: %v", err)
	}
	if err := tell("revenue was 184,200, password=hunter2345"); err != ErrSecret {
		t.Fatalf("words with a secret: %v", err)
	}
	if err := tell("revenue was 184,200"); err != nil {
		t.Fatal(err)
	}
	last = <-asked
	// While she works the old note stays kept, so a quit cannot lose it, and is off the page.
	s.mu.Lock()
	kept, running := s.cache.Ready["owed:7"], s.stepping["owed:7"]
	shown := s.dress(&Page{Parts: []Part{{Item: "owed:7"}}}, []Item{{ID: "owed:7", State: NotStarted}}).Parts[0]
	s.mu.Unlock()
	if kept.Note == "" || !running || shown.Ready != nil || shown.StepState != StepRunning {
		t.Fatalf("while it runs: kept %+v, part %+v", kept, shown)
	}
	if err := tell("again"); err != ErrStepTaken {
		t.Fatalf("a second run at once: %v", err)
	}
	answers <- ""
	if err := <-done; err == nil {
		t.Fatal("a failed second run was told as done")
	}
	if !strings.Contains(last, "revenue was 184,200") {
		t.Fatalf("the owner's words as asked: %q", last)
	}
	// The failed run leaves the note as it was, and the page says why ahead of it without the kept note growing.
	s.mu.Lock()
	kept = s.cache.Ready["owed:7"]
	shown = s.dress(&Page{Parts: []Part{{Item: "owed:7"}}}, []Item{{ID: "owed:7", State: NotStarted}}).Parts[0]
	s.mu.Unlock()
	if kept.Note != "I could not find the Q1 numbers. Where are they?" || shown.Ready == nil || shown.Ready.Note != stepFailedNote+" "+kept.Note {
		t.Fatalf("after a failed run: kept %+v, shown %+v", kept, shown.Ready)
	}
	answers <- `{"text": "Hi Mira, revenue was 184,200.", "note": ""}`
	if err := tell(strings.Repeat("x", toldRunes) + "CUT"); err != nil {
		t.Fatal(err)
	}
	q := <-asked
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "Write Mira a short message.") || !strings.Contains(q, "Where are they?") || strings.Contains(q, "CUT") {
		t.Fatalf("asked %q", q)
	}
	if r := s.cache.Ready["owed:7"]; r.Text != "Hi Mira, revenue was 184,200." {
		t.Fatalf("result %+v", r)
	}
	if err := tell("more"); err != ErrStepTaken {
		t.Fatalf("on a result with a text: %v", err)
	}
	// A result kept before goals were kept cannot be run again.
	s.mu.Lock()
	s.cache.Ready["owed:7"] = Ready{Label: "Draft the message", Note: "Where are they?"}
	s.mu.Unlock()
	if err := tell("in the March note"); err != ErrNoStep {
		t.Fatalf("with no kept goal: %v", err)
	}
}

// A failed step says the sentence Why names for the failure, on the part and to the caller, and the plain sentence when Why is not wired or knows none; the error's own text is never shown.
func TestAFailedStepSaysWhy(t *testing.T) {
	cause := errors.New("raw-cause-9f3")
	for _, c := range []struct {
		why  func(error) string
		want string
	}{{nil, stepFailedNote}, {func(error) string { return "" }, stepFailedNote}, {func(err error) string {
		if errors.Is(err, cause) {
			return "The model's login has expired."
		}
		return ""
	}, "The model's login has expired."}} {
		s := stepService(t, t.TempDir())
		s.Why = c.why
		s.Asker = func(context.Context, string) (string, error) { return "", fmt.Errorf("ask: %w", cause) }
		done := make(chan error, 1)
		if err := s.Take(context.Background(), "owed:7", "", func(_ Ready, err error) { done <- err }); err != nil {
			t.Fatal(err)
		}
		err := <-done
		var said interface{ Reason() string }
		if !errors.As(err, &said) || said.Reason() != c.want || err.Error() != c.want || !errors.Is(err, cause) {
			t.Fatalf("the caller was told %v, want %q", err, c.want)
		}
		if state, note := stateOf(s); state != StepFailed || note != c.want {
			t.Fatalf("the part says %q %q, want %q", state, note, c.want)
		}
	}
}
