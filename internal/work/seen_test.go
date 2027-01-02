package work

import (
	"context"
	"strings"
	"testing"
	"time"
)

// showing stands in for a window that shows text.
func showing(text string) func(context.Context, func(string) bool) (bool, bool) {
	return func(_ context.Context, has func(string) bool) (bool, bool) { return has(text), false }
}

// What a session said counts as seen when its words are on the screen in front, however that is wrapped or misread a little, and not when the screen shows something else about the same thing. A look made as it came still counts after the owner has gone on.
func TestWhatIsOnTheScreenIsSeen(t *testing.T) {
	const reply = "I moved the importer to the new queue and all of its checks pass again. The old table still holds nine thousand rows that nothing reads. Should I drop the old table now, or keep it for one more week?"
	wrapped := "tabs | importer | 14:02\n" + strings.ReplaceAll(strings.Replace(reply, "nothing", "noth1ng", 1), " the ", " the\n   ") + "\n> "
	other := "importer\nold table, new queue\nShould I open the pull request for the other project, or wait for the review that is still running there today?"
	for name, c := range map[string]struct {
		then, now string
		seen      bool
	}{
		"in front":            {"", wrapped, true},
		"read as it came":     {wrapped, other, true},
		"another in front":    {other, other, false},
		"nothing can be read": {"", "", false},
	} {
		s := paned(t).Service
		last := time.Now()
		for path, f := range s.cache.Files {
			f.Reply, f.Question, f.Last = reply, "Should I drop the old table now?", last
			s.cache.Files[path] = f
		}
		id := "session:" + paneSession
		s.Shown = showing(c.then)
		s.glance(t.Context())
		s.Shown = showing(c.now)
		if got := s.Hush(t.Context(), id); got != c.seen {
			t.Errorf("%s: seen %t", name, got)
		}
		if name != "read as it came" {
			continue
		}
		for path, f := range s.cache.Files {
			f.Last = last.Add(time.Second)
			s.cache.Files[path] = f
		}
		if s.Hush(t.Context(), id) {
			t.Error("a session that spoke again still counts as seen")
		}
	}
	paused := paned(t).Service
	paused.Paused = func() bool { return true }
	if !paused.Hush(t.Context(), "session:"+paneSession) {
		t.Error("a paused June raised something")
	}
	if shows("Merge it?", "Merge it?") {
		t.Error("two words were taken for a match")
	}
}

// Where the screen could not be read June raises nothing, and a look that failed is made again.
func TestAFailedLookIsNotNobodyThere(t *testing.T) {
	s := paned(t).Service
	const reply = "All of the importer's checks pass again on the new queue. Should I drop the old table now?"
	for path, f := range s.cache.Files {
		f.Reply, f.Question, f.Last = reply, "Should I drop the old table now?", time.Now()
		s.cache.Files[path] = f
	}
	id, looks := "session:"+paneSession, 0
	s.Shown = func(context.Context, func(string) bool) (bool, bool) { looks++; return false, true }
	s.glance(t.Context())
	s.glance(t.Context())
	if !s.Hush(t.Context(), id) || looks != 3 {
		t.Errorf("raised it after %d looks that failed", looks)
	}
	// A look that runs already is waited for, and what it finds is enough.
	started, finish := make(chan bool), make(chan bool)
	s.Shown = func(_ context.Context, has func(string) bool) (bool, bool) {
		looks++
		close(started)
		<-finish
		return has(reply), false
	}
	go s.glance(t.Context())
	<-started
	hushed := make(chan bool)
	go func() { hushed <- s.Hush(t.Context(), id) }()
	time.Sleep(20 * time.Millisecond)
	close(finish)
	if !<-hushed || looks != 4 {
		t.Errorf("did not use the look that ran, %d looks", looks)
	}
}
