package work

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"june/internal/actjob"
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
		{"It wants a yes", "[2]", fmt.Sprintf(offer, 9), true, 0, ""},
		{"7 are not begun", "[]", "null", true, 0, ""},
		{"41 GB can go", "[2]", "null", false, 0, ""},
		{"Five things wait", "[1,2]", "null", false, 0, ""},
		{"It wants a yes", "[3]", "null", false, 0, ""},
		{"It wants a yes", "[0]", "null", false, 0, ""},
	} {
		answer := fmt.Sprintf("Here it is:\n```json\n{\"lead\":\"Hello\",\"bar\":%q,\"parts\":[{\"text\":%q,\"items\":%s,\"replies\":[\"a\",\"b\",\"c\",\"d\"],\"offer\":%s}]}\n```", strings.Repeat("x", barRunes+1), c.text, c.items, c.offer)
		page, err := check(answer, list, now)
		if err != nil || page.Lead != "Hello" || page.Bar != "" || (len(page.Parts) == 1) != c.kept {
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

// A page is asked for once for the same facts and at most once in pageEvery for new ones, by a look or by a new need, and is announced when it is ready.
func TestPageIsWrittenOncePerChange(t *testing.T) {
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	s.ready.Store(true)
	synctest.Test(t, func(t *testing.T) {
		var asked []time.Time
		announced := 0
		s.Brain = func(context.Context, string) (string, error) {
			asked = append(asked, time.Now())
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
		if len(asked) != 3 || announced != 4 || asked[1].Sub(asked[0]) < pageEvery || asked[2].Sub(asked[1]) < pageEvery {
			t.Errorf("asked at %v, announced %d times", asked, announced)
		}
	})
}
