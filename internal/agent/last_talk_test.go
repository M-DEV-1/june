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
	got := joined(a.lastTalk(t.Context(), time.Now().Add(5*time.Minute)))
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
	if old, _ := a.lastTalk(t.Context(), time.Now().Add(25*time.Hour)); old != nil {
		t.Errorf("a day-old talk gave %q", old)
	}
}

func joined(lines []string, _ time.Time) string { return strings.Join(lines, "\n") }

// Only a call right after the last one goes on with it, and one after no known talk is a new one.
func TestKickoffKnowsACallBack(t *testing.T) {
	for since, back := range map[time.Duration]bool{8 * time.Second: true, -time.Hour: false, calledBack: false, time.Since(time.Time{}): false} {
		if got := strings.Contains(kickoff(since), "straight back"); got != back {
			t.Errorf("a call %s after the last one goes on with it = %v", since, got)
		}
	}
}
