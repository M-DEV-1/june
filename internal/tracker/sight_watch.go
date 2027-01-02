package tracker

import (
	"context"
	"log/slog"
	"os"
	"time"
)

const (
	// sightCheckEvery is how often WatchSight checks that the screen can still be read.
	sightCheckEvery = time.Minute
	// sightChecksBeforeTelling is how many checks in a row must find the same fault, so a bus that restarts is not reported.
	sightChecksBeforeTelling = 3
)

// sightTrouble says in plain words what part of the screen can no longer be read and what helps. Output: "" when everything can.
func (d *Daemon) sightTrouble() string {
	blind := d.windowUnread.Load()
	switch {
	case accessibilityUp == nil || accessibilityUp():
		if blind {
			return "I can't tell which window you are in, so I'm not remembering your screen. Logging out and back in connects me again."
		}
		if app := d.untold.Load(); app != nil {
			return untoldErr(*app).Error()
		}
		return ""
	case blind:
		return "I can't tell which window you are in, so I'm not remembering your screen." + accessibilityAdvice
	case d.CanOCR():
		return "I can't read the text in your windows or press their buttons, so I read pictures of the window you are in and will miss some things." + accessibilityAdvice
	}
	return "I can't read the text in your windows or press their buttons, so I only remember their names." + accessibilityAdvice
}

// accessibilityAdvice holds both where the service failed and where the user turned it off.
const accessibilityAdvice = " For that I need this computer's accessibility service. If you turned it off, nothing is broken. If you didn't, logging out and back in starts it again."

// WatchSight tells the user once when June stops being able to read the screen, and again when it has worked in between or the trouble became another one. Input: the context that ends it, the file that holds the trouble last told, so a restart does not tell it again, and what shows the user one sentence. It checks nothing while observation is paused or the screen is locked.
func (d *Daemon) WatchSight(ctx context.Context, toldFile string, tell func(string)) {
	d.watchSight(ctx, sightCheckEvery, toldFile, d.sightTrouble, tell)
}

// watchSight is WatchSight with the interval and the check passed in for a test.
func (d *Daemon) watchSight(ctx context.Context, interval time.Duration, toldFile string, trouble func() string, tell func(string)) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	was, _ := os.ReadFile(toldFile)
	told, last, times := string(was), "", 0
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
		if now == "" && told != "" && times >= sightChecksBeforeTelling {
			told = ""
			_ = os.Remove(toldFile)
		}
		if now == told || times < sightChecksBeforeTelling {
			continue
		}
		told = now
		if err := os.WriteFile(toldFile, []byte(now), 0o600); err != nil {
			slog.Warn("could not record that the user was told June cannot see", "error", err)
		}
		tell(now)
	}
}
