package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/memory"
	"june/internal/tabs"
)

// harness is a service whose brain calls every line with "review" in it a request and keeps the prompts it saw.
type harness struct {
	*Service
	t      *testing.T
	judged []string
	hold   bool
}

// slowReview is how long the stand-in review of pull request 9 takes, longer than a draft has for anything else.
const slowReview = 30 * time.Minute

func start(t *testing.T, ctx context.Context, store *db.Store, hold bool) *harness {
	h := &harness{t: t, hold: hold}
	// One connection, since SQLite waits out a second writer with a sleep that stops the fake clock while the others wait on a mutex, and the test hangs.
	store.DB().SetMaxOpenConns(1)
	h.Service = &Service{Store: store, Changed: func() {}}
	h.Brain = func(_ context.Context, prompt string) (string, error) {
		if strings.Contains(prompt, "account of") || strings.Contains(prompt, "no review.") {
			return `{"prepared":"from the review","reply":"Safe"}`, nil
		}
		h.judged = append(h.judged, prompt)
		lines, _, _ := strings.Cut(prompt[strings.Index(prompt, "new_lines"):], "]")
		return fmt.Sprintf(`{"request":%t,"settled":%t,"can":true,"want":"a review"}`, strings.Contains(lines, "review"), strings.Contains(lines, "never mind")), nil
	}
	h.Review = func(ctx context.Context, link string) (string, bool, error) {
		if strings.HasSuffix(link, "/9") {
			select {
			case <-ctx.Done():
			case <-time.After(slowReview):
			}
		}
		return "account of " + link, true, ctx.Err()
	}
	h.Prepare = func(ctx context.Context, _ string, links []string) (string, error) {
		if h.hold {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return fmt.Sprintf(`{"prepared":"links %v","reply":"Looks\n\u2063good"}`, links), nil
	}
	h.Run(ctx)
	return h
}

// says shows new lines in a chat and waits until they are dealt with.
func (h *harness) says(name string, lines ...string) {
	h.Add(h.t.Context(), tabs.News{Site: "chat.example", Path: strings.Split(name, "/"), New: lines})
	time.Sleep(settle)
	synctest.Wait()
}

func (h *harness) allow(names ...string) {
	for _, name := range names {
		if err := h.Store.AddDraft(h.t.Context(), db.Draft{Place: "chat.example", Chat: db.ChatPath(strings.Split(name, "/")), State: db.ChatYes}); err != nil {
			h.t.Fatal(err)
		}
	}
}

// count is how many judgements there were.
func (h *harness) count() int {
	h.judging.Lock()
	defer h.judging.Unlock()
	return len(h.judged)
}

func (h *harness) drafts(state string) []db.Draft {
	h.t.Helper()
	found, err := h.Store.Drafts(h.t.Context(), "state = ?", state)
	if err != nil {
		h.t.Fatal(err)
	}
	return found
}

func TestOnlyAChatWithAYesIsRead(t *testing.T) {
	store := dbtest.Open(t)
	for range 2 {
		_, _ = store.UpsertThread(t.Context(), memory.ThreadUpdate{Subject: "Launch with Nora Vance", Kind: "work", State: "open"})
	}
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		h.allow("Arjun/Chats", "Arjun/Conversation")
		h.says("Maa", "Arjun", "review the doctor's report", "26/12/26")
		h.says("", "Arjun", "5:10 AM", "review the doctor's report")
		h.says("Nora Vance", "review the doctor's report")
		// A heading inside Maa's message, and a chat that calls itself like the path of another.
		h.says("Arjun/Maa", "review the doctor's report")
		h.says("Arjun › Chats", "review the doctor's report")
		if h.count() != 0 {
			t.Fatalf("the brain saw %q", h.judged)
		}
		chats := h.drafts(db.ChatAsked)
		if len(chats) != 4 {
			t.Errorf("asked about %+v", chats)
		}
		h.says("Arjun/Chats", "can you review this? https://a.example/1.")
		h.says("Arjun/Conversation", "can you review this? https://a.example/1.")
		if d := h.drafts(db.DraftReady); len(d) != 1 || d[0].Reply != "Looks good" || d[0].Prepared != "links [https://a.example/1]" {
			t.Errorf("drafts %+v", d)
		}
	})
}

func TestLinesWaitWithTheQuestionAboutTheirChat(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		h.says("Arjun", "review it please")
		h.says("Arjun", "hello?")
		h.says("Maa", "review the doctor's report")
		asked := h.drafts(db.ChatAsked)
		if h.count() != 0 || len(asked) != 2 || asked[1].Message != "review it please\nhello?" {
			t.Fatalf("%d judgements, asked %+v", h.count(), asked)
		}
		if err := errors.Join(h.Act(t.Context(), asked[1].ID, "yes", ""), h.Act(t.Context(), asked[0].ID, "no", "")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if d := h.drafts(db.DraftReady); len(d) != 1 || d[0].Chat != "Arjun" || h.count() != 1 {
			t.Errorf("after a yes: %+v", d)
		}
		if said := append(h.drafts(db.ChatYes), h.drafts(db.ChatNo)...); len(said) != 2 || said[0].Message+said[1].Message != "" {
			t.Errorf("lines were kept after the answer: %+v", said)
		}
		for i := range 2 * askedMost {
			h.says(fmt.Sprint("Faked ", i), "review it")
		}
		if asked := h.drafts(db.ChatAsked); len(asked) != askedMost || asked[0].Chat != fmt.Sprint("Faked ", 2*askedMost-1) {
			t.Errorf("%d questions wait, the newest is %q", len(asked), asked[0].Chat)
		}
		time.Sleep(askedFor - time.Hour)
		h.says(fmt.Sprint("Faked ", 2*askedMost-1), "still there?")
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if n := len(h.drafts(db.ChatAsked)); n != 0 {
			t.Errorf("%d questions are left after their time", n)
		}
	})
}

func TestNewsIsAskedAboutByItsWholePath(t *testing.T) {
	h := start(t, t.Context(), dbtest.Open(t), false)
	for _, path := range [][]string{{"Arjun", "Chats"}, {"Arjun", "Conversation"}, {"Arjun", "Chats"}, {"Arjun"}, {"Maa", "Arjun"}, {}, nil} {
		h.Add(t.Context(), tabs.News{Site: "chat.example", Path: path, New: []string{"review it"}})
	}
	var names []string
	for _, c := range h.drafts(db.ChatAsked) {
		names = append(names, c.Chat)
	}
	if want := []string{"Maa › Arjun", "Arjun", "Arjun › Conversation", "Arjun › Chats"}; !slices.Equal(names, want) {
		t.Errorf("asked about %q, want %q", names, want)
	}
}

func TestRequestsRepeatGrowAndSettle(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		h.allow("Arjun")
		h.says("Arjun", "review it please")
		h.says("Arjun", "review it please")
		if h.count() != 1 {
			t.Errorf("a line of an open request was judged again")
		}
		h.says("Arjun", "never mind")
		h.says("Arjun", "review it please")
		if len(h.drafts(db.DraftReady)) != 1 {
			t.Error("the same request, asked again after the first was closed, was ignored")
		}
		for i := range 3 {
			var lines []string
			for j := range linesMost {
				lines = append(lines, fmt.Sprint("review number ", i, " ", j))
			}
			h.says("Arjun", lines...)
		}
		open := h.drafts(db.DraftReady)
		if len(open) != 1 || strings.Count(open[0].Message, "\n") != linesMost-1 {
			t.Errorf("follow-ups grew to %+v", open)
		}
		h.says("Arjun", "never mind")
		if open := h.drafts(db.DraftReady); len(open) != 0 {
			t.Errorf("a settled request is still open: %+v", open)
		}
	})
}

// While June is paused she judges and prepares nothing, and does both once the pause is over.
func TestAPauseHoldsHerOwnWork(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		h.allow("Arjun")
		var paused atomic.Bool
		h.Paused = paused.Load
		h.Add(t.Context(), tabs.News{Site: "chat.example", Path: []string{"Arjun"}, New: []string{"review it please"}})
		paused.Store(true)
		time.Sleep(time.Hour)
		synctest.Wait()
		if h.count() != 0 {
			t.Fatalf("judged %q while paused", h.judged)
		}
		if err := store.AddDraft(t.Context(), db.Draft{Place: "chat.example", Chat: "Nora", Message: "review", State: db.DraftQueued}); err != nil {
			t.Fatal(err)
		}
		h.prepareQueued(t.Context())
		time.Sleep(time.Hour)
		synctest.Wait()
		if d := h.drafts(db.DraftReady); len(d) != 0 {
			t.Fatalf("prepared %+v while paused", d)
		}
		paused.Store(false)
		// Past the next look at the pause, which would otherwise fall on the same instant as the end of this sleep.
		time.Sleep(settle + time.Second)
		synctest.Wait()
		if d := h.drafts(db.DraftReady); len(d) != 2 || h.count() != 1 {
			t.Errorf("after the pause: %d judgements, ready %+v", h.count(), d)
		}
	})
}

func TestNothingWaitingIsLost(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		var names []string
		for i := range judgedMost {
			names = append(names, fmt.Sprint("Person ", i))
		}
		ctx, stop := context.WithCancel(t.Context())
		h := start(t, ctx, store, true)
		h.allow(names...)
		for _, name := range names {
			h.Add(ctx, tabs.News{Site: "chat.example", Path: []string{name}, New: []string{"review it"}})
		}
		time.Sleep(settle)
		synctest.Wait()
		stop()
		synctest.Wait()
		start(t, t.Context(), store, false)
		synctest.Wait()
		if n := len(h.drafts(db.DraftReady)); n != len(names) {
			t.Errorf("%d of %d requests are ready after a restart", n, len(names))
		}
	})
}

func TestAFloodCostsNoMoreThanABusyHour(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		var names []string
		for i := range judgedMost + 10 {
			names = append(names, fmt.Sprint("Person ", i))
		}
		h.allow(names...)
		for range 3 {
			for _, name := range names {
				h.Add(t.Context(), tabs.News{Site: "chat.example", Path: []string{name}, New: []string{fmt.Sprint("review ", time.Now())}})
			}
			time.Sleep(settle)
			synctest.Wait()
		}
		if n := h.count(); n != judgedMost {
			t.Errorf("%d judgements in the first hour", n)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := h.count(); n != 2*judgedMost {
			t.Errorf("%d judgements in two hours", n)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		// The chats that fitted in the first hour are judged once more for their two later lines, the others once for all three.
		if n, ready := h.count(), h.drafts(db.DraftReady); n != judgedMost+len(names) || len(ready) != len(names) || strings.Count(ready[0].Message, "\n") != 2 {
			t.Errorf("%d judgements in all, %d drafts, one holds %q", n, len(ready), ready[0].Message)
		}
	})
}

func TestAReviewHoldsUpNothingElse(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		h.allow("Arjun", "Neha", "Ravi")
		h.says("Arjun", "review https://github.com/acme/api/pull/9")
		h.says("Neha", "review https://github.com/acme/api/pull/7")
		h.says("Ravi", "review the plan")
		if d := h.drafts(db.DraftReady); len(d) != 1 || d[0].Chat != "Ravi" {
			t.Errorf("beside a slow review only %+v is ready", d)
		}
		time.Sleep(slowReview)
		synctest.Wait()
		ready := h.drafts(db.DraftReady)
		if len(ready) != 3 {
			t.Errorf("%d drafts are ready", len(ready))
		}
		for _, d := range ready {
			if d.Chat != "Ravi" && (d.Reply != "Safe" || !strings.Contains(d.Note, "private repository")) {
				t.Errorf("draft %+v", d)
			}
		}
	})
}

func TestOnePressSendsWhatWasRead(t *testing.T) {
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h, ctx := start(t, t.Context(), store, false), t.Context()
		h.allow("Arjun")
		h.says("Arjun", "review it please")
		id, starts, used := h.drafts(db.DraftReady)[0].ID, 0, false
		h.Start = func(context.Context, db.Draft) (string, error) { starts++; return fmt.Sprint("act-", starts), nil }
		h.Stop = func(db.Draft) bool { return used }
		if err := h.Act(ctx, id, "send", "Another text"); !errors.Is(err, db.ErrMoved) {
			t.Errorf("a text the owner did not read was sent: %v", err)
		}
		if err := errors.Join(h.Act(ctx, id, "reply", "Fine\nby me"), h.Act(ctx, id, "send", "Fine by me")); err != nil {
			t.Fatal(err)
		}
		if err := h.Act(ctx, id, "send", "Fine by me"); !errors.Is(err, db.ErrMoved) || starts != 1 {
			t.Errorf("pressed twice: %v, %d jobs", err, starts)
		}
		h.JobMoved(ctx, "act-1", true, "All done")
		if d := h.drafts(db.DraftReady); len(d) != 1 || d[0].Note == "" {
			t.Errorf("a job that sent nothing left %+v", d)
		}
		if err := h.Act(ctx, id, "send", "Fine by me"); err != nil {
			t.Fatal(err)
		}
		h.JobMoved(ctx, "act-2", false, "The job was paused.")
		if d := h.drafts(db.DraftReady); len(d) != 1 || !strings.Contains(d[0].Note, "did not send") || !strings.Contains(d[0].Note, "paused") {
			t.Errorf("a send that was paused left %+v, want it waiting for a new press", d)
		}
		used = true
		if err := h.Act(ctx, id, "send", "Fine by me"); err != nil {
			t.Fatal(err)
		}
		h.JobMoved(ctx, "act-3", true, "All done")
		if len(h.drafts(db.DraftSent)) != 1 {
			t.Error("the sent draft is not marked as sent")
		}
		before := h.count()
		if h.says("Arjun", "Fine by me"); h.count() != before {
			t.Error("the reply that was just sent was judged as a message")
		}
	})
}

// The screen shows a link's words only, so an added address is left out of what is looked for there and of what a line is compared by.
func TestAnAddedAddressIsNotLookedForOnTheScreen(t *testing.T) {
	const linked = "review this \u2063<https://code.example/acme/api>"
	d := db.Draft{Message: "hello\n" + linked}
	if got := Shown(d); got != "review this" || strings.Contains(SendGoal(d), "code.example") {
		t.Errorf("shown %q in %s", got, SendGoal(d))
	}
	typed := db.Draft{Message: "see <https://code.example/acme/api>"}
	if got := Shown(typed); got != typed.Message {
		t.Errorf("typed words were taken off: %q", got)
	}
	store := dbtest.Open(t)
	synctest.Test(t, func(t *testing.T) {
		h := start(t, t.Context(), store, false)
		h.allow("Arjun")
		h.says("Arjun", linked)
		h.says("Arjun", "review this")
		if h.count() != 1 {
			t.Error("a line of an open request came back as new")
		}
	})
}
