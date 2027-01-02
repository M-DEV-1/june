package work

import (
	"context"
	"encoding/json"
	"errors"
	"june/internal/hide"
	"log/slog"
	"slices"
	"strings"
	"time"

	"june/internal/util"
)

// Ready is what June made when the owner pressed an item's step: the step's label, the text, which is exactly the thing to read or send and "" when she could not make it, a note to the owner of at most two sentences on what is missing or was assumed, and when it was finished.
type Ready struct {
	Label string    `json:"label"`
	Text  string    `json:"text"`
	Note  string    `json:"note"`
	At    time.Time `json:"at"`
	// Ahead means June made it by herself before the owner pressed, and it still stands.
	Ahead bool `json:"ahead,omitempty"`
	// Goal is the goal the step was taken with, kept so the step can be run again with what the owner tells June, also after the page has been written anew.
	Goal string `json:"goal,omitempty"`
	// Counted means a press on the item, or its being ignored, has been recorded since the text was made.
	Counted bool `json:"counted,omitempty"`
	// Until is when the session a second model looked at had last moved. The result goes once the session moves again.
	Until time.Time `json:"until,omitzero"`
}

var (
	// ErrNoStep means the page names no step for the item.
	ErrNoStep = errors.New("there is no step to take on that item")
	// ErrStepTaken means the item's step is running or has been taken.
	ErrStepTaken = errors.New("that step is running or already done")
)

const (
	// readyRunes caps a kept text, about 1,500 tokens, and noteRunes its note.
	readyRunes, noteRunes = 6000, 300
	// The states of a step as a part tells them.
	StepRunning, StepFailed = "running", "failed"
	// stepShape is how June answers a step, so the text and her remarks about it never mix.
	stepShape = `
Answer with this JSON and nothing else: {"text": "", "note": ""}
- text: exactly the thing to read or send, with no word to the owner in it. When a fact it needs is missing, text is "" and note says which: a message with a blank or a placeholder to fill in is not finished, and one that only asks its receiver for what the owner was to send is no use.
- note: at most two short sentences to the owner on what you could not find or had to assume, "" when there is nothing to say. Send nothing.
`
)

// made reads June's answer to a step. Input: her answer and the step's label. Output: the result, or an error when the answer is not the JSON asked for or holds neither a text nor a note.
func made(answer, label string) (Ready, error) {
	var a struct{ Text, Note string }
	if err := json.Unmarshal([]byte(object.FindString(answer)), &a); err != nil {
		return Ready{}, errors.New("her answer was not in the shape asked for")
	}
	r := Ready{Label: label, Text: util.Runes(strings.TrimSpace(a.Text), readyRunes), Note: fitSentences(plain(a.Note, noteRunes), 2), At: time.Now()}
	if r.Text == "" && r.Note == "" {
		return Ready{}, errors.New("she came back with nothing")
	}
	return r, nil
}

// fitSentences keeps the first most sentences of text.
func fitSentences(text string, most int) string {
	end := 0
	for range most {
		i := strings.IndexAny(text[end:], ".!?")
		if i < 0 {
			return text
		}
		end += i + 1
	}
	return strings.TrimSpace(text[:end])
}

// retry is the step that tries a failed job again in the same project. It is shown by the job's title; Take gives the new job the whole goal and tells it where the earlier commits are.
func retry(it Item) *Offer {
	return &Offer{Kind: StepJob, Label: "Try again", Goal: it.Title, Dir: it.Dir}
}

// earlier tells a new job where a failed one left its commits, "" when it left none.
func earlier(it Item) string {
	if it.Branch == "" || !it.left {
		return ""
	}
	return "\nAn earlier attempt at this stopped and left its commits on the branch " + it.Branch + ". Go on from there if your copy has it, and start afresh if not."
}

// stepOf returns the step the page names for an item, or an error: ErrNoStep when it names none, ErrStepTaken when it is running or has a result. The caller holds the lock.
func (s *Service) stepOf(item string) (*Offer, error) {
	if s.cache.Page != nil {
		for _, p := range s.cache.Page.Parts {
			if p.Item != item || p.Offer == nil {
				continue
			}
			if _, done := s.cache.Ready[item]; done || s.stepping[item] {
				return nil, ErrStepTaken
			}
			return p.Offer, nil
		}
	}
	return nil, ErrNoStep
}

// TextStep returns the label and goal of the step June can take by herself on an item and give back as a text, or "" twice when the page has none for it or it is running or done.
func (s *Service) TextStep(item string) (label, goal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, err := s.stepOf(item); err == nil && o.Kind == StepAsk {
		return o.Label, o.Goal
	}
	return "", ""
}

// Known reports whether the page has been written with an item, so that what it says about the item's step and time can be gone by.
func (s *Service) Known(item string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range []string{item, "task:" + strings.TrimPrefix(item, "owed:")} {
		if _, ok := s.cache.Written[id]; ok {
			return true
		}
	}
	return false
}

// Take takes the step the page names for an item, whatever its kind and whoever pressed it, on the page, in the box or on a notice: a text June writes is made in the background, a coding job is started in the item's project, and a session is opened. Input: the item's id, the label the owner saw, "" when the caller does not know it, and done, which is called once with how a text ended, or nil. Output: nil once it is started; ErrNoStep; ErrStepTaken when it runs, is done, or is no longer the step the owner read; or why it could not start. The step is marked as running under the first lock for every kind, so two presses start one.
func (s *Service) Take(ctx context.Context, item, label string, done func(Ready, error)) error {
	var failed *Item
	if strings.HasPrefix(item, "job:") {
		if list, err := s.build(ctx, DefaultDays); err == nil {
			if n := slices.IndexFunc(list.Items, func(it Item) bool { return it.ID == item && it.failed && it.State == NeedsYou }); n >= 0 {
				failed = &list.Items[n]
			}
		}
	}
	it := s.item(ctx, item)
	s.mu.Lock()
	// A press on a step June is preparing by herself is taken as that press: it runs already, and how it ends is told to this caller too.
	if running := s.ahead[item]; running != "" {
		// The press is for the step the owner read, so one that names another label is refused.
		if label != "" && label != running {
			s.mu.Unlock()
			return ErrStepTaken
		}
		delete(s.ahead, item)
		s.pressed[item] = append(s.pressed[item], func(r Ready, err error) {
			if err == nil {
				s.record(it, "took")
			}
			if done != nil {
				done(r, err)
			}
		})
		s.mu.Unlock()
		return nil
	}
	o, err := s.stepOf(item)
	// A failed job the page names no step for is tried again.
	if err == ErrNoStep && failed != nil && !s.stepping[item] {
		if _, done := s.cache.Ready[item]; !done {
			o, err = retry(*failed), nil
			o.Goal = failed.goal
		}
	}
	if err == nil && label != "" && label != o.Label {
		err = ErrStepTaken
	}
	if err == nil && (o.Kind == StepAsk && s.Asker == nil || o.Kind == StepSecond && s.Second == nil || o.Kind == StepJob && s.StartJob == nil) {
		err = ErrNoStep
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.mark(item, true, "")
	s.mu.Unlock()
	fail := func(err error) error {
		said := s.why(err)
		s.mu.Lock()
		slog.Warn("a step failed", "item", item, "error", err)
		s.mark(item, false, said.Say)
		s.mu.Unlock()
		s.Refresh(context.WithoutCancel(ctx))
		return said
	}
	switch o.Kind {
	case StepOpen:
		if err := s.Open(ctx, item); err != nil {
			return fail(err)
		}
		s.mu.Lock()
		s.mark(item, false, "")
		s.mu.Unlock()
		s.record(it, "took")
		return nil
	case StepJob:
		goal := o.Goal
		if failed != nil && !strings.Contains(goal, failed.Branch) {
			goal += earlier(*failed)
		}
		if err := s.StartJob(ctx, goal, o.Dir); err != nil {
			return fail(err)
		}
		// A new attempt stands for the failed job, which is dealt with from the moment the new one has started.
		if failed != nil {
			if err := s.store.SetWorkMark(ctx, item, MarkDone); err != nil {
				slog.Warn("a retried job could not be marked as dealt with", "item", item, "error", err)
			}
		} else {
			s.keep(item, Ready{Label: o.Label, Note: "Started as a job of mine.", At: time.Now()})
		}
		s.mu.Lock()
		s.mark(item, false, "")
		s.mu.Unlock()
		s.record(it, "took")
		s.Refresh(context.WithoutCancel(ctx))
		return nil
	}
	s.Refresh(context.WithoutCancel(ctx))
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stepTimeout)
		defer cancel()
		r, err := s.finish(ctx, item, o, "")
		if err == nil {
			s.record(it, "took")
		}
		if done != nil {
			done(r, err)
		}
	}()
	return nil
}

// toldRunes caps what the owner tells June about a step, about 150 tokens.
const toldRunes = 600

// ErrSecret means the owner's words hold something that looks like a secret, so June did not take them.
var ErrSecret = errors.New("That looks like a secret, so June did not take it.")

// Tell runs an item's step again with what the owner said about it, when its result is a note that asked them for something and no text. Input: the item's id, the owner's words and done, which is called once with how it ended, or nil. Output: nil once it runs; ErrNoStep when the item has no result or no goal was kept with it; ErrSecret when the words hold a secret value; ErrStepTaken when the result has a text, the step runs, or there are no words. The old result stays kept while she works and is off the page meanwhile; a new one takes its place, and a failed run leaves it as it was.
func (s *Service) Tell(ctx context.Context, item, told string, done func(Ready, error)) error {
	told = util.Runes(strings.TrimSpace(told), toldRunes)
	if hide.Secrets(told) != told {
		return ErrSecret
	}
	s.mu.Lock()
	old, ok := s.cache.Ready[item]
	var err error
	switch {
	case !ok || old.Goal == "" || s.Asker == nil:
		err = ErrNoStep
	case told == "" || old.Text != "" || old.Note == "" || s.stepping[item]:
		err = ErrStepTaken
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.mark(item, true, "")
	s.mu.Unlock()
	s.Refresh(context.WithoutCancel(ctx))
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stepTimeout)
		defer cancel()
		said := "\nYou asked them: " + old.Note + "\nThey said about it: " + told
		r, err := s.finish(ctx, item, &Offer{Kind: StepAsk, Label: old.Label, Goal: old.Goal}, said)
		if done != nil {
			done(r, err)
		}
	}()
	return nil
}

// StepError is why a step failed, as one plain sentence for the owner, with the cause kept for the log.
type StepError struct {
	Say string
	Err error
}

func (e *StepError) Error() string { return e.Say }
func (e *StepError) Unwrap() error { return e.Err }

// Reason is the sentence for the owner; a notice reads it without knowing this package.
func (e *StepError) Reason() string { return e.Say }

// why wraps a step's failure with the sentence the owner reads: the one Why names for it, and stepFailedNote when Why is not wired or knows no reason. The error's own text is never shown.
func (s *Service) why(err error) *StepError {
	var said *StepError
	if errors.As(err, &said) {
		return said
	}
	say := ""
	if s.Why != nil {
		say = s.Why(err)
	}
	if say == "" {
		say = stepFailedNote
	}
	return &StepError{Say: say, Err: err}
}

// stepFailedNote is what the owner reads when a step failed for a reason nothing names. The cause is in the log.
const stepFailedNote = "June could not do that just now."

// stepTimeout bounds one step, the same twelve minutes an ask gets.
const stepTimeout = 12 * time.Minute

// mark sets whether an item's step is running and why it last failed. The caller holds the lock. Both are kept in memory only, so a step that was running when June stopped can be pressed again after she starts.
func (s *Service) mark(item string, running bool, failed string) {
	if s.stepping == nil {
		s.stepping, s.stepFailed = map[string]bool{}, map[string]string{}
	}
	delete(s.stepping, item)
	delete(s.stepFailed, item)
	if running {
		s.stepping[item] = true
	}
	if failed != "" {
		s.stepFailed[item] = failed
	}
}

// keep stores a result with its item.
func (s *Service) keep(item string, r Ready) {
	s.mu.Lock()
	if s.cache.Ready == nil {
		s.cache.Ready = map[string]Ready{}
	}
	s.cache.Ready[item] = r
	s.mu.Unlock()
	s.save()
}

// finish asks June the goal of a step marked as running, with the item's own words under it as quoted material and then told, what the owner said about it or "", or asks the second model about the session, and keeps the answer or the reason it failed.
func (s *Service) finish(ctx context.Context, item string, o *Offer, told string) (Ready, error) {
	about, it := "", Item{}
	if list, err := s.build(ctx, DefaultDays); err == nil {
		if i := slices.IndexFunc(list.Items, func(it Item) bool { return it.ID == item }); i >= 0 {
			it = list.Items[i]
			about = util.Quote(it.Title + "\n" + it.Question)
		}
	}
	ask := s.Asker
	s.mu.Lock()
	if s.ahead[item] != "" && s.AskerAhead != nil {
		ask = s.AskerAhead
	}
	s.mu.Unlock()
	var r Ready
	var err error
	if o.Kind == StepSecond {
		r, err = s.second(ctx, it, o.Label)
	} else {
		var answer string
		if answer, err = ask(ctx, hide.Secrets(o.Goal+"\n"+about+told)+stepShape); err == nil {
			r, err = made(answer, o.Label)
			r.Goal = o.Goal
		}
	}
	s.mu.Lock()
	if err != nil {
		slog.Warn("a step failed", "item", item, "error", err)
		said := s.why(err)
		// A step June took by herself was not asked for, so its failure is not told: the part offers the step as before. One the owner pressed meanwhile is theirs and says why.
		if s.ahead[item] != "" {
			s.mark(item, false, "")
		} else {
			s.mark(item, false, said.Say)
		}
		err = said
	} else {
		s.mark(item, false, "")
	}
	s.mu.Unlock()
	if err == nil {
		s.keep(item, r)
	}
	s.Refresh(context.WithoutCancel(ctx))
	return r, err
}

// clear drops what June made for an item that is done or gone, and what a second model said of a session that has moved on. Input: the items of the usual list, since a shorter one leaves out some that still stand. The caller holds the lock.
func (s *Service) clear(items []Item) {
	for id, r := range s.cache.Ready {
		if !slices.ContainsFunc(items, func(it Item) bool {
			return it.ID == id && it.State != Done && (r.Until.IsZero() || !it.LastAt.After(r.Until))
		}) {
			delete(s.cache.Ready, id)
		}
	}
	for id := range s.cache.Tried {
		if !slices.ContainsFunc(items, func(it Item) bool { return it.ID == id && it.State != Done }) {
			delete(s.cache.Tried, id)
		}
	}
}

// dress puts what June made and how her steps stand on the page: each result with its item, no step on an item whose step is running or done, the state of a step that runs or failed, and a sentence of her own about a finished text when she wrote none. The caller holds the lock.
func (s *Service) dress(page *Page, items []Item) *Page {
	for i, p := range page.Parts {
		part := &page.Parts[i]
		n := slices.IndexFunc(items, func(it Item) bool { return it.ID == p.Item })
		// A finished job shows its own account and the branch it left; nothing is asked of a model for it.
		if n >= 0 && items[n].reports(time.Now()) {
			note := ""
			if items[n].Branch != "" {
				note = "It left its work on the branch " + items[n].Branch + "."
			}
			part.Ready, part.Offer = &Ready{Label: "Finished", Text: util.Runes(items[n].say, readyRunes), Note: note, At: items[n].ended}, nil
			continue
		}
		// A failed job can be tried again before the page has been written about it.
		if n >= 0 && items[n].failed && part.Offer == nil {
			part.Offer = retry(items[n])
		}
		// What was put off keeps what June made for when it comes back, and offers nothing meanwhile.
		if slices.ContainsFunc(items, func(it Item) bool { return it.ID == p.Item && it.State == SetAside }) {
			part.Offer = nil
			continue
		}
		// A step that runs is off the page with its last result, which stays kept until a new one takes its place.
		if s.stepping[p.Item] {
			part.Offer, part.StepState = nil, StepRunning
		} else if r, ok := s.cache.Ready[p.Item]; ok {
			// A second run that failed says why ahead of the note it was to answer; the kept note itself does not grow.
			if why := s.stepFailed[p.Item]; why != "" {
				r.Note = strings.TrimSpace(why + " " + r.Note)
			}
			part.Ready, part.Offer = &r, nil
			if page.Ahead == "" && r.Text != "" {
				page.Ahead, page.AheadItem = "I have a text ready for you: "+r.Label+".", p.Item
			}
		} else if why := s.stepFailed[p.Item]; why != "" && p.Offer != nil {
			part.StepState, part.StepNote = StepFailed, why
		}
	}
	return page
}

// Worth reports whether an item is worth a notice of its own: the page names a step for it, taken already or not, or it has a time the owner set. Input: the item's id; a task of the owner's own answers under "task:" as well as "owed:".
func (s *Service) Worth(item string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range []string{item, "task:" + strings.TrimPrefix(item, "owed:")} {
		if _, err := s.stepOf(id); err != ErrNoStep {
			return true
		}
		if _, ok := s.cache.Dues[id]; ok {
			return true
		}
	}
	return false
}
