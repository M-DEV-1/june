package recorder

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"june/internal/db"
	"june/internal/tracker"
)

// Prep says nothing when the call has no name, when no past minutes carry its name as the meeting's own, or when it is switched off.
func TestPrepMeeting_Silent(t *testing.T) {
	cases := []struct {
		name, call, note string
		killSwitch       bool
	}{
		{name: "the call has no name", note: minutesFor("Route planning sync", "Vexil Quorin owes the shipping file.")},
		{name: "no past minutes carry the name", call: "Budget review", note: minutesFor("Route planning sync", "Ossa brought up the Budget review.", "Ossa Venn")},
		{name: "the name is only part of another word", call: "AI", note: minutesFor("Budget said yes", "Ossa said the budget was approved.")},
		{name: "prep is switched off", call: "Route planning sync", note: minutesFor("Route planning sync", "Vexil Quorin owes the shipping file."), killSwitch: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.killSwitch {
				t.Setenv(noMeetingPrepEnv, "1")
			}
			store := &fakeStore{}
			r, _, _ := newTestRecorder(t, store)
			if _, err := store.LogNote(context.Background(), c.note, noteKind); err != nil {
				t.Fatal(err)
			}
			r.minutes = func(ctx context.Context, prompt string) (string, error) {
				t.Fatal("the brain must not be called")
				return "", nil
			}
			var got notifications
			r.notifyAt = got.addAt

			r.prepMeeting(c.call)

			if len(got.sent) != 0 {
				t.Errorf("expected silence, got %v", got.sent)
			}
		})
	}
}

// Prep is written from the newest minutes that carry the call's name, and its card opens a conversation holding the whole brief.
func TestPrepMeeting_UsesTheNewestMinutesWithTheCallsName(t *testing.T) {
	store := &fakeStore{}
	r, _, _ := newTestRecorder(t, store)
	for _, n := range []string{
		minutesFor("Route planning sync", "Older meeting, decided the budget."),
		minutesFor("Route Planning Sync with Ossa Venn", "Newest meeting, decided the venue."),
		minutesFor("Hiring loop debrief", "Someone mentioned the Route planning sync."),
	} {
		if _, err := store.LogNote(context.Background(), n, noteKind); err != nil {
			t.Fatal(err)
		}
	}
	var got notifications
	r.notifyAt = got.addAt
	var prompt string
	r.minutes = func(ctx context.Context, p string) (string, error) {
		prompt = p
		return "The venue was decided last time.", nil
	}

	r.prepMeeting("Route planning sync")

	if !strings.Contains(prompt, "Newest meeting") || strings.Contains(prompt, "Older meeting") || strings.Contains(prompt, "Hiring loop") {
		t.Errorf("prep was written from the wrong minutes:\n%s", prompt)
	}
	if len(store.conversations) != 1 || store.conversations[0] != "Before you join: Route planning sync" {
		t.Errorf("conversations = %v, want one named for the call", store.conversations)
	}
	if len(store.turns) != 1 || !strings.Contains(store.turns[0], "The venue was decided") {
		t.Errorf("turns = %v, want the brief filed as June's turn", store.turns)
	}
	if len(got.sent) != 1 || !strings.HasPrefix(got.sent[0], "Before you join: Route planning sync: ") || !strings.HasSuffix(got.sent[0], " @chats/1") {
		t.Errorf("notice = %v, want it to open the conversation in chats", got.sent)
	}
}

// minutesFor writes a set of minutes in the shape the minutes prompt asks for: the meeting's name as the heading, the bold name-and-time line under it, the body, and an Attendees section whose "In the meeting" list holds the user as the person recording followed by the people given.
func minutesFor(name, body string, attended ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n**%s — Tuesday, 15 September 2026, 10:00–10:30**\n\n## %s\n%s\n\n## Attendees\n**In the meeting**\n- **Trelvo Kordis (recording)** — ran the call\n", name, name, CoveredHeading, body)
	for _, a := range attended {
		fmt.Fprintf(&b, "- **%s** — spoke\n", a)
	}
	return b.String()
}

// titlesOf writes the window titles a call gets under each layout, one for every mix of statuses the browser adds.
func titlesOf(name string, layouts ...string) []string {
	var out []string
	for _, layout := range layouts {
		for _, status := range []string{"", " - Mic in use", " - Playing sound", " - Heavy page - 1.2 GB", " - Mic in use - Heavy page - 734 MB"} {
			out = append(out, fmt.Sprintf(layout, name, status))
		}
	}
	return out
}

// A call's name is the part of its title that the same program's other calls do not share, whatever words the program and browser use, and a room code or the app's own words give no name.
func TestCallName(t *testing.T) {
	layouts := []string{"Gather - %s%s - Wexbrowser", "(3) Rooms | %s | Gather Suite%s - Wexbrowser"}
	var names []string
	for _, about := range []string{"route planning", "Budget", "Ossa Venn", "Hiring loop"} {
		names = append(names, about, about+" sync", about+" review - "+about+" budget")
	}
	var past []string
	for i := range 12 {
		past = append(past, fmt.Sprintf("Page about topic %c - Wexbrowser", 'a'+i))
	}
	for i, n := range names {
		past = append(past, titlesOf(n, layouts[i%2])...)
	}
	for _, n := range append(names, "a meeting never seen before") {
		for _, title := range titlesOf(n, layouts...) {
			if got := callName(title, past); got != n {
				t.Errorf("callName(%q) = %q, want %q", title, got, n)
			}
		}
	}
	for _, title := range append(titlesOf("kqz-wmrt-pdx", layouts...), "Gather - Wexbrowser", "Rooms | Gather Suite - Mic in use - Wexbrowser") {
		if got := callName(title, past); got != "" {
			t.Errorf("callName(%q) = %q, want no name", title, got)
		}
	}
}

// A program June is told to leave alone is never taken for a call, whatever windows she saw.
func TestCallsAmongLeavesOutTheBlocklist(t *testing.T) {
	tracker.SetBlocklist([]string{"wexbrowser"})
	defer tracker.SetBlocklist(nil)
	for _, eps := range [][]db.Episode{nil, {{App: "Wexbrowser", Title: "Budget Review"}}} {
		if got := callsAmong([]micHolder{{proc: "Wexbrowser"}}, eps, nil, func(string) string { return "Budget Review" }); len(got) != 0 {
			t.Errorf("after %d windows: %+v", len(eps), got)
		}
	}
}

// A program on the microphone is in a call when June saw its own window, wherever that window falls among other programs' windows, and every program counts when June saw no window at all.
func TestCallsAmong(t *testing.T) {
	holder := []micHolder{{proc: "Wexbrowser", name: "Wexbrowser"}}
	closed := func(string) string { return "" }
	at := time.Now()
	for n := range 6 {
		var others []db.Episode
		for i := range n {
			others = append(others, db.Episode{App: "Terminal", Title: fmt.Sprintf("shell %c", 'a'+i), CreatedAt: at})
		}
		if got := callsAmong(holder, others, nil, closed); (len(got) == 1) != (n == 0) {
			t.Errorf("%d windows, none of them the holder's: got %d calls", n, len(got))
		}
		for i := range n + 1 {
			eps := append(append(append([]db.Episode{}, others[:i]...), db.Episode{App: "Wexbrowser", Title: "Budget Review"}), others[i:]...)
			got := callsAmong(holder, eps, nil, closed)
			if len(got) != 1 || got[0].call != "Budget Review" {
				t.Errorf("holder's window at %d of %d: got %+v", i, n+1, got)
			}
		}
	}
}
