package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"june/internal/act"
)

var (
	// guideTimeout is how long one step of a walk waits for the owner.
	guideTimeout = 2 * time.Minute
	// guidePoll is how often the ringed element is read while waiting.
	guidePoll = waitPollEvery
)

const (
	// guideWalkEvery is how many polls pass between reads of the whole window, which cost far more than reading one element.
	guideWalkEvery = 5
	// guideRedraw puts the ring up again before the overlay's longest ttl of 15 seconds takes it down.
	guideRedraw = 14 * time.Second
)

// waitingCall reports whether a tool call is a point_at that waits for the owner, which gets no "still running" nudges since each one costs a model turn.
func waitingCall(name string, args map[string]any) bool {
	wait, _ := args["wait"].(bool)
	return name == "point_at" && wait
}

// stopWalk ends the wait in progress, if any, and returns once its ring is down.
func (a *Agent) stopWalk() {
	if stop := a.walk.Swap(nil); stop != nil {
		(*stop)()
	}
}

// awaitPress keeps the ring on an element until the owner has acted on it, something else changes, the time runs out or the wait is stopped. It only reads the screen. Input: the ringed element and the ring's label. Output: a result saying which of those happened.
func (a *Agent) awaitPress(ctx context.Context, it act.Item, label string) string {
	ctx, cancel := context.WithTimeout(ctx, guideTimeout)
	done := make(chan struct{})
	stop := func() { cancel(); <-done }
	a.walk.Store(&stop)
	var at [4]int
	var drawn time.Time
	defer func() {
		a.walk.CompareAndSwap(&stop, nil)
		_ = a.Hold(0, 0, 0, 0, "")
		cancel()
		close(done)
	}()

	name := fmt.Sprintf("[%d] %s %q", it.N, it.Role, it.Label)
	app, title, nodes, err := a.observe(ctx)
	if err != nil {
		return toolError("could not watch the screen, so I can't tell whether they press it: " + err.Error())
	}
	count := len(act.Filter(nodes))
	focused := func() bool {
		if a.focused == nil {
			return false
		}
		held, err := a.focused(ctx, it.Ref)
		return err == nil && held
	}
	hadFocus := focused()
	ticker := time.NewTicker(guidePoll)
	defer ticker.Stop()

	for tick := 1; ; tick++ {
		now, gone := a.stillThere(ctx, it)
		x, y, w, h, unplaced := a.freshRect(ctx, it)
		gone += unplaced
		// A read cut short by a stop or the deadline says nothing about the element.
		if ctx.Err() == nil {
			if gone == "" && now.Label != it.Label {
				return fmt.Sprintf("acted: %s is now labelled %q, so that step is done; do not press it again", name, now.Label)
			}
			if !hadFocus && focused() {
				return fmt.Sprintf("acted: %s now has the keyboard, so they are on it", name)
			}
			if gone != "" || tick%guideWalkEvery == 0 {
				if nowApp, nowTitle, nodes, err := a.observe(ctx); err == nil {
					switch {
					case nowApp != app:
						return fmt.Sprintf("changed: %s is in front now, not %s, so I can't say they pressed %s; observe_screen to see", nowApp, app, name)
					case gone != "":
						return fmt.Sprintf("acted: %s is no longer on screen, as after a press; observe_screen to check where that led", name)
					case nowTitle != title || len(act.Filter(nodes)) != count:
						return fmt.Sprintf("changed: the window is different but %s looks the same, which may or may not be their press; observe_screen to see", name)
					}
				}
			}
			if gone == "" && ([4]int{x, y, w, h} != at || time.Since(drawn) >= guideRedraw) {
				// The old ring is cleared first, or the overlay keeps both.
				_ = a.Hold(0, 0, 0, 0, "")
				if err := a.Hold(x, y, w, h, label); err != nil {
					return toolError("could not keep the ring up: " + err.Error())
				}
				at, drawn = [4]int{x, y, w, h}, time.Now()
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Sprintf("nothing: I saw no change to %s in the time I waited, so I can't tell whether they pressed it; ask them", name)
			}
			return "stopped waiting for " + name + " and took the ring down; I don't know that they pressed it"
		}
	}
}
