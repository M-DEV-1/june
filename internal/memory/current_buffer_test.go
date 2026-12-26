package memory

import (
	"testing"
	"time"

	"june/internal/tracker"
)

// TestGetCurrentBuffer_OldActivityIsNotCurrent checks that activity from before the tracker stopped seeing is not handed out as what the user is doing now.
func TestGetCurrentBuffer_OldActivityIsNotCurrent(t *testing.T) {
	c := NewCompiler(nil, nil)
	c.buffer = []tracker.Activity{{App: "Browser", Title: "docs"}}
	c.lastSeen = time.Now()
	if got := c.GetCurrentBuffer(); len(got) != 1 {
		t.Errorf("a fresh buffer has %d activities, want 1", len(got))
	}
	c.lastSeen = time.Now().Add(-tracker.RecentCapture - time.Second)
	if got := c.GetCurrentBuffer(); got != nil {
		t.Errorf("an old buffer was handed out as current: %+v", got)
	}
	c.SeenAgain("Browser", "docs")
	if got := c.GetCurrentBuffer(); len(got) != 1 {
		t.Error("a window seen again unchanged is still what the user is doing now")
	}
}
