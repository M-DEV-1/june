package work

import (
	"context"
	"errors"
	"testing"
	"time"
)

func noBrain(context.Context, string) (string, error) { return "", errors.New("no model") }

func TestOnlySentWordsAreHeld(t *testing.T) {
	for name, box := range map[string]string{"sent": emptyBox, "refused": boxOf("half")} {
		p := paned(t, inHerdr...)
		p.herdr(t, "idle", paneSession, `{"visible_idle":true}`)
		p.screens(t, box, boxOf("which one"), emptyBox)
		p.Brain = noBrain
		before := held{Words: "why", Question: "Merge it?", Given: true}
		p.cache.Held = map[string]held{paneSession: before}
		err := p.Say(t.Context(), "session:"+paneSession, "which one", "Merge it?")
		now := p.cache.Held[paneSession]
		if refused := errors.Is(err, ErrSay); refused != (name == "refused") || refused && now != before || !refused && now.Words != "which one" {
			t.Errorf("%s: error %v, held %+v", name, err, now)
		}
	}
}

func TestTypedWordsBringTheDecisionBackUntilTheOwnerSaysOtherwise(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		f              session
		given          bool
		answered, kept bool
	}{
		"reply":                 {f: session{Asked: "which?", Reply: "The lexer."}, answered: true, kept: true},
		"new question":          {f: session{Asked: "which?", Reply: "Now?", Question: "Now?"}, kept: true},
		"still at work":         {f: session{Asked: "which?", Reply: "The", Open: true}, kept: true},
		"not yet in the file":   {f: session{Asked: "before", Reply: "Cut it?"}, kept: true},
		"file never names them": {f: session{Asked: "before", Reply: "The lexer."}, given: true, answered: true, kept: true},
		"said something else":   {f: session{Asked: "never mind", Reply: "Fine."}},
	} {
		s := &Service{Brain: noBrain}
		s.hold("session:a", "a", held{Words: "which?", Question: "Cut it?", Was: "before", Given: c.given})
		c.f.Last = now
		it := s.answered(Item{State: InProgress}, c.f, "a", now)
		if _, kept := s.cache.Held["a"]; it.Answered != c.answered || kept != c.kept {
			t.Errorf("%s: answered %v, kept %v", name, it.Answered, kept)
		}
	}
}

func TestShortMessagesLeaveRoomForALongOne(t *testing.T) {
	if got := roomFor([]int{6000, 100, 100}, 9000); got < 6000 {
		t.Errorf("room %d", got)
	}
	if got := roomFor([]int{6000, 6000, 6000}, 9000); got != 3000 {
		t.Errorf("room %d", got)
	}
}

// Only a clear yes keeps an earlier question on the card, so a writer that says nothing about it cannot leave it there for hours.
func TestAnEarlierQuestionStaysOnlyWhenTheWriterSaysSo(t *testing.T) {
	list := List{Items: []Item{{ID: "session:a", Source: "session", State: NeedsYou, Title: "Parser", Question: "Cut it?", Answered: true}}}
	for answer, open := range map[string]bool{
		`{"lead":"One waits.","parts":[{"item":1,"tier":"now","text":"The lexer is unused.","replies":["Yes"],"still_open":true}]}`:  true,
		`{"lead":"One waits.","parts":[{"item":1,"tier":"now","text":"The lexer is unused.","replies":["Yes"],"still_open":false}]}`: false,
		`{"lead":"One waits.","parts":[{"item":1,"tier":"now","text":"The lexer is unused.","replies":["Yes"]}]}`:                    false,
		`{"lead":"One waits.","parts":[]}`: false,
	} {
		page, err := check(answer, list, time.Now(), nil, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if open != (len(page.settled) == 0) {
			t.Errorf("%s: settled %d", answer, len(page.settled))
		}
	}
}
