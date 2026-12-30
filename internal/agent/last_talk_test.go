package agent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"june/internal/db"
)

// The next talk's prompt holds the end of the last one and the recent openings, within its size, and nothing of a talk older than a day.
func TestLastTalkCarriesItsEndAndTheOpenings(t *testing.T) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	say := func(conv int64, role, text string) {
		if _, err := store.AddTurn(t.Context(), conv, role, text, "voice", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for talk := range 5 {
		conv, err := store.CreateConversation(t.Context(), "Voice conversation", "")
		if err != nil {
			t.Fatal(err)
		}
		say(conv, "june", fmt.Sprintf("opening %d %s", talk, strings.Repeat("long ", 60)))
		for turn := range 6 {
			say(conv, "you", fmt.Sprintf("talk %d turn %d %s", talk, turn, strings.Repeat("long ", 60)))
		}
	}
	a := NewAgent(nil, nil, store, nil, "key")
	got := strings.Join(a.lastTalk(t.Context(), time.Now().Add(5*time.Minute)), "\n")
	for _, want := range []string{"5 minutes ago", "talk 4 turn 5", "talk 4 turn 2", "opening 2", "opening 4"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{"talk 4 turn 1", "talk 3 turn", "opening 1"} {
		if strings.Contains(got, not) {
			t.Errorf("%q should be left out of:\n%s", not, got)
		}
	}
	if len(got) > 1100 {
		t.Errorf("%d bytes, want about 1000 (250 tokens)", len(got))
	}
	if old := a.lastTalk(t.Context(), time.Now().Add(25*time.Hour)); old != nil {
		t.Errorf("a day-old talk gave %q", old)
	}
}
