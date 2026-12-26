package tracker

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestWatchSight_TellsOncePerOutage checks that a lasting fault is told once, a short one never, one that returns again, and one that outlives a restart not twice.
func TestWatchSight_TellsOncePerOutage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "told")
	run := func(checks ...string) (told int) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		n := 0
		(&Daemon{}).watchSight(ctx, time.Millisecond, file, func() string {
			now := checks[n]
			if n++; n == len(checks) {
				cancel()
			}
			return now
		}, func(string) { told++ })
		return told
	}
	if got := run("", "short", "short", "", "blind", "blind", "other", "other", "other"); got != 1 {
		t.Errorf("told %d times in one outage, want 1", got)
	}
	if got := run("blind", "blind", "blind", "blind"); got != 0 {
		t.Errorf("told %d times after a restart in the same outage, want 0", got)
	}
	if got := run("", "blind", "blind", "blind", "blind"); got != 1 {
		t.Errorf("told %d times in the next outage, want 1", got)
	}
}
