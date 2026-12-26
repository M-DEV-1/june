package tracker

import (
	"context"
	"testing"
	"time"
)

// TestWatchSight_TellsOncePerFault checks that a lasting fault is told once, a short one never, and a fault that returns is told again.
func TestWatchSight_TellsOncePerFault(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checks := []string{"", "short", "short", "", "blind", "blind", "blind", "blind", "blind", "", "blind", "blind", "blind", "blind"}
	n := 0
	var told []string
	(&Daemon{}).watchSight(ctx, time.Millisecond, func() string {
		now := checks[n]
		if n++; n == len(checks) {
			cancel()
		}
		return now
	}, func(s string) { told = append(told, s) })
	if len(told) != 2 || told[0] != "blind" || told[1] != "blind" {
		t.Errorf("told %q, want the lasting fault once each time it happened", told)
	}
}
