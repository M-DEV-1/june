package proactive

import (
	"context"
	"slices"
	"testing"
	"time"
)

// Every button is recorded as "took", also a snooze, and a dismissal in a window as "later", each once, by kind and place, but not one of a desktop banner; a kind Less names is shown nowhere while others are; and a reminder comes whatever Less answers.
func TestNoticesAreRecordedAndLessLeavesAKindOut(t *testing.T) {
	ctx := context.Background()
	s, _, f := testScheduler(t)
	var got []string
	s.Press = func(kind, key, press string) { got = append(got, kind+"|"+key+"|"+press) }
	s.Less = func(kind, key string) bool { return kind == "task" && key == "tasks" }
	s.say(Notice{Title: "Left out", Kind: "task", ID: "1"})
	s.say(Notice{Title: "Shown", Kind: "brief"})
	if f.count() != 1 {
		t.Errorf("%d notices, want 1", f.count())
	}
	var want []string
	for _, action := range []string{actionDone, actionHour, actionEvening, actionTomorrow, actionOpened, actionDismissed} {
		if err := s.Act(ctx, "task", "1", "Still open", "", action); err != nil {
			t.Fatal(err)
		}
		want = append(want, map[bool]string{true: "task|tasks|later", false: "task|tasks|took"}[action == actionDismissed])
	}
	s.chose(ctx, Notice{Kind: "task", ID: "1"}, "")
	if err := s.Act(ctx, "task", "1", "Still open", "", "nonsense"); err == nil {
		t.Fatal("an unknown button was taken")
	}
	if !slices.Equal(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
	s.now = func() time.Time { return time.Now().AddDate(0, 0, 7) }
	before := f.count()
	s.maybeSnoozes(ctx)
	if f.count() == before {
		t.Error("a reminder was left out")
	}
}
