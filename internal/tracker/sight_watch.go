package tracker

import (
	"context"
	"time"
)

const (
	// sightCheckEvery is how often WatchSight checks that the screen can still be read.
	sightCheckEvery = time.Minute
	// sightChecksBeforeTelling is how many checks in a row must find the same fault, so a bus that restarts is not reported.
	sightChecksBeforeTelling = 3
)

// sightTrouble says in plain words what part of the screen can no longer be read. Output: "" when everything can.
func (d *Daemon) sightTrouble() string {
	switch {
	case d.windowUnread.Load():
		return "I can't tell which window you are in, so I'm not remembering your screen. Logging out and back in should fix it."
	case accessibilityUp == nil || accessibilityUp():
		return ""
	case d.CanOCR():
		return "I can't read the text in your windows or press their buttons. I'm reading pictures of the screen instead, so I'll miss some things. Logging out and back in should fix it."
	}
	return "I can't read the text in your windows or press their buttons, so I only remember their names. Logging out and back in should fix it."
}

// WatchSight tells the user once when June stops being able to read the screen, and again only after it has worked in between. Input: the context that ends it, and what shows the user one sentence. It checks nothing while observation is paused or the screen is locked.
func (d *Daemon) WatchSight(ctx context.Context, tell func(string)) {
	d.watchSight(ctx, sightCheckEvery, d.sightTrouble, tell)
}

// watchSight is WatchSight with the interval and the check passed in for a test.
func (d *Daemon) watchSight(ctx context.Context, interval time.Duration, trouble func() string, tell func(string)) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	last, times := "", 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if d.paused.Load() || d.screenLocked() {
			continue
		}
		now := trouble()
		if now != last {
			last, times = now, 0
		}
		times++
		if now != "" && times == sightChecksBeforeTelling {
			tell(now)
		}
	}
}
