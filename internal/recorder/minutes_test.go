package recorder

import (
	"context"
	"strings"
	"testing"
	"time"

	"june/internal/memory"
)

// The diarizer over-splits when it estimates the number of speakers, so the model must not be told that each speaker number is exactly one person.
func TestMinutesInstruction_AllowsOnePersonUnderSeveralNumbers(t *testing.T) {
	if !strings.Contains(minutesInstruction, "One person may appear under more than one number") {
		t.Error("the minutes instruction no longer says one person may appear under more than one speaker number")
	}
	for _, claim := range []string{"Each number is one person", "are two different people"} {
		if strings.Contains(minutesInstruction, claim) {
			t.Errorf("the minutes instruction still says %q", claim)
		}
	}
}

// When the microphone heard a room, no action item may come out as the user's, whatever the model wrote.
func TestDisownActions(t *testing.T) {
	const identity = "Zemna Braxen — goes by Zemna"
	minutes := "# Planning\n\n## Action items\n- **Me** — send the deck to Vexil by Friday.\n- **You:** book the room for Monday.\n- **Vexil** — review the deck after it arrives.\n"
	owners := map[string]int{}
	for _, item := range memory.ParseMinutesActions(disownActions(minutes), "Planning", time.Now()) {
		owners[item.OwnerClass(identity)]++
	}
	if owners[memory.OwnerMe] != 0 || owners[memory.OwnerThem] != 1 || owners[memory.OwnerUnclear] != 2 {
		t.Errorf("owners after disowning: %v, want 2 unclear, 1 them and none of the user's", owners)
	}
}

// The model is told the microphone failed only when it holds no line at all, and that the user is unknown when it heard a room.
func TestBuildPrompt_SaysWhyNoLineIsTheUsers(t *testing.T) {
	r, _, _ := newTestRecorder(t, &fakeStore{})
	for transcript, want := range map[string][2]bool{
		"[00:00:01] [me] hello":         {false, false},
		"[00:00:01] [call:S1] hello":    {true, false},
		"[00:00:01] [room:S2] hello":    {false, true},
		"[00:00:01] [room] hello there": {false, true},
	} {
		prompt := r.buildPrompt(context.Background(), "", transcript, time.Now(), time.Now())
		if got := [2]bool{strings.Contains(prompt, micCapturedNothing), strings.Contains(prompt, ownerUnknown)}; got != want {
			t.Errorf("%q: microphone failed, owner unknown = %v, want %v", transcript, got, want)
		}
	}
}
