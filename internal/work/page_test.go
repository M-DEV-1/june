package work

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"june/internal/actjob"
	"june/internal/db"
	"june/internal/db/dbtest"
)

func TestPageKeepsOnlyWhatIsTrue(t *testing.T) {
	now := time.Now()
	list := List{Headline: Headline{NeedsYou: 2, NotStarted: 7}, Items: []Item{
		{ID: "job:a", State: NeedsYou, Title: "Clear 41 GB", Question: "May I?", Asks: true, Dir: "/code/a", LastAt: now},
		{ID: "session:b", State: NeedsYou, Title: "Rename things", Question: "Go on?", LastAt: now},
	}}
	offer := `{"label":"Do it","goal":"All of it","item":%d}`
	for _, c := range []struct {
		text, items, offer string
		kept               bool
		replies            int
		dir                string
	}{
		{"41 GB can go", "[1]", fmt.Sprintf(offer, 1), true, 3, "/code/a"},
		{"Two things wait", "[1,2]", fmt.Sprintf(offer, 2), true, 3, ""},
		{"It wants a yes", "[2]", fmt.Sprintf(offer, 1), true, 0, ""},
		{"It wants a yes", "[2]", fmt.Sprintf(offer, 9), true, 0, ""},
		{"7 are not begun", "[]", "null", true, 0, ""},
		{"41 GB can go", "[2]", "null", false, 0, ""},
		{"Five things wait", "[1,2]", "null", false, 0, ""},
		{"It wants a yes", "[3]", "null", false, 0, ""},
		{"It wants a yes", "[0]", "null", false, 0, ""},
	} {
		answer := fmt.Sprintf("Here it is:\n```json\n{\"lead\":\"Hello\",\"bar\":%q,\"parts\":[{\"text\":%q,\"items\":%s,\"replies\":[\"a\",\"b\",\"c\",\"d\"],\"offer\":%s}]}\n```", strings.Repeat("x", barRunes+1), c.text, c.items, c.offer)
		page, err := check(answer, list, now)
		if err != nil || page.Lead != "Hello" || len([]rune(page.Bar)) != barRunes+1 || (len(page.Parts) == 1) != c.kept {
			t.Fatalf("%q %s: %+v, error %v", c.text, c.items, page, err)
		}
		if !c.kept {
			continue
		}
		p := page.Parts[0]
		if len(p.Replies) != c.replies || (p.Offer != nil) != (c.dir != "") || p.Offer != nil && p.Offer.Dir != c.dir {
			t.Errorf("%q %s: %+v", c.text, c.items, p)
		}
	}
}

// What June says is one short line without hidden marks, and an item is in one part only.
func TestPageIsPlainAndShort(t *testing.T) {
	now, long := time.Now(), strings.Repeat("long ", 1000)
	list := List{Items: []Item{{ID: "job:a", State: NeedsYou, Question: "May I?", Asks: true, Dir: "/code/a", LastAt: now}}}
	part := `{"text":"Yes\u202e or\u0007\nno","items":[1,1],"replies":["\u202eyes"],"offer":{"label":"Do\u202e it","goal":"` + long + `","item":1}}`
	page, err := check(`{"lead":"\u202eHello","parts":[`+part+","+part+`]}`, list, now)
	if err != nil || len(page.Parts) != 1 {
		t.Fatalf("%+v, error %v; want one part", page, err)
	}
	p := page.Parts[0]
	if page.Lead != "Hello" || p.Text != "Yes or no" || len(p.Items) != 1 || len(p.Replies) != 1 || p.Replies[0] != "yes" || p.Offer.Label != "Do it" || len([]rune(p.Offer.Goal)) != goalRunes+1 {
		t.Errorf("%+v, offer %+v", page, p.Offer)
	}
}

// A page is asked for once for the same facts and at most once in pageEvery for new ones, by a look or by a new need, and is announced when it is ready.
func TestPageIsWrittenOncePerChange(t *testing.T) {
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	s.ready.Store(true)
	synctest.Test(t, func(t *testing.T) {
		s.running = t.Context()
		var asked []time.Time
		announced, broken := 0, false
		s.Brain = func(context.Context, string) (string, error) {
			asked = append(asked, time.Now())
			if broken {
				return "no page", nil
			}
			return fmt.Sprintf(`{"lead":"%s"}`, strings.Repeat("a", len(asked))), nil
		}
		s.Changed = func(Headline, bool) { announced++ }
		s.Listening = func() bool { return true }
		look := func(want string) {
			t.Helper()
			l, err := s.List(t.Context(), DefaultDays)
			if err != nil || (l.Page == nil) != (want == "") || l.Page != nil && l.Page.Lead != want {
				t.Fatalf("served %+v, error %v; want the lead %q", l.Page, err, want)
			}
			synctest.Wait()
		}
		look("")
		look("a")
		for i := range 5 {
			if _, err := s.store.AddUserTask(t.Context(), fmt.Sprint("Water plant ", i), 0); err != nil {
				t.Fatal(err)
			}
			look("a")
		}
		time.Sleep(pageEvery)
		synctest.Wait()
		look("aa")
		s.Waiting = func() []actjob.Job { return []actjob.Job{{ID: "act-4", Goal: "book the hall", Question: "Which day?"}} }
		s.publish(t.Context())
		s.publish(t.Context())
		time.Sleep(pageEvery)
		synctest.Wait()
		look("aaa")
		if len(asked) != 3 || announced != 7 || asked[1].Sub(asked[0]) < pageEvery || asked[2].Sub(asked[1]) < pageEvery {
			t.Errorf("asked at %v, announced %d times", asked, announced)
		}
		// Facts that gave no page are not tried again for retryAfter, and another span of days never asks.
		broken = true
		s.Waiting = nil
		for range 3 {
			look("aaa")
			if l, err := s.List(t.Context(), 4*DefaultDays); err != nil || l.Page == nil {
				t.Fatalf("a longer look back lost the page: %v", err)
			}
			time.Sleep(pageEvery)
			synctest.Wait()
		}
		if len(asked) != 4 {
			t.Errorf("asked %d times, want one more after a failure", len(asked))
		}
		time.Sleep(retryAfter)
		look("aaa")
		if len(asked) != 5 {
			t.Errorf("asked %d times, want another try after %v", len(asked), retryAfter)
		}
	})
}

func TestUndecidedChatIsNotShownToTheBrain(t *testing.T) {
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	if err := s.store.AddDraft(t.Context(), db.Draft{Place: "chat.example", Chat: "Maa", State: db.ChatAsked}); err != nil {
		t.Fatal(err)
	}
	list, err := s.build(t.Context(), DefaultDays)
	if err != nil || list.Headline.NeedsYou != 1 || strings.Contains(prompt(list, nil, "", time.Now()), "Maa") {
		t.Errorf("list %+v, error %v", list, err)
	}
}

func TestAReadyDraftGivesItsWholeReply(t *testing.T) {
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	if err := s.store.AddDraft(t.Context(), db.Draft{Chat: "Arjun", Want: "a review", State: db.DraftQueued}); err != nil {
		t.Fatal(err)
	}
	reply := strings.Repeat("It is safe to merge. ", 70)
	if err := s.store.MoveDraft(t.Context(), db.Draft{ID: 1, Reply: reply, Note: "Look first.", State: db.DraftReady}, db.DraftQueued); err != nil {
		t.Fatal(err)
	}
	list, err := s.build(t.Context(), DefaultDays)
	if err != nil || len(list.Items) != 1 || list.Items[0].Draft != reply || list.Items[0].Question != "a review Look first." {
		t.Errorf("list %+v, error %v", list, err)
	}
}
