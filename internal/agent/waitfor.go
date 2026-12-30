package agent

import (
	"context"
	"fmt"
	"june/internal/tracker"
	"strings"
	"time"

	"june/internal/act"
)

// How wait_for watches for a change. Polling four hundred milliseconds apart is fast enough that a page settling in half a second costs half a round rather than a whole one, and slow enough that a five-second wait is a dozen accessibility walks rather than hundreds.
const (
	waitPollEvery      = 400 * time.Millisecond
	waitDefaultTimeout = 5 * time.Second
	// waitMaxTimeout bounds what a caller may ask for, so a model that writes 600000 cannot hold a job's whole wall budget in one call.
	waitMaxTimeout = 30 * time.Second
)

// waitTimeout reads the timeout a wait_for call asked for. Input: the tool's arguments, where timeout_ms arrives as a JSON number. Output: the timeout, defaulted when it is missing and capped at waitMaxTimeout.
func waitTimeout(args map[string]any) time.Duration {
	ms, ok := args["timeout_ms"].(float64)
	if !ok || ms <= 0 {
		return waitDefaultTimeout
	}
	if d := time.Duration(ms) * time.Millisecond; d < waitMaxTimeout {
		return d
	}
	return waitMaxTimeout
}

// keyboardContents is keyboardHolder with the holder's contents read as well, which only a field_holds check needs. The tracker's read in production, a stand-in in the tests, for the reason keyboardHolder is one.
var keyboardContents = tracker.FocusedContents

// focusedText is the text of the field the keyboard is in, read fresh so it carries what has just been typed rather than what the field held before. Input: the items of a fresh walk of the window. Output: the contents of the element that holds the keyboard, "" included, whenever it is a place to type, the control clicked, or publishes contents at all; otherwise, and when nothing readable holds the keyboard, the label of the field the last click put the keyboard in, off the fresh walk, which for an unnamed entry is its own contents; "" when neither can be read.
// The holder comes first because it is where the keys went: a job is told to type into a field that already has the focus, so with no click remembered this used to answer "" and every field_holds check failed on "0 other characters" with the text sitting in the box. A read holder answers with its contents even when they are empty, because a box with a name (Notepad's page, "Text editor") has its name for a label, never what was typed into it, and falling back to that label let field_holds "editor" pass on an empty page.
func (a *Agent) focusedText(ctx context.Context, items []act.Item) string {
	if tab := a.webTab(ctx); tab != nil {
		page, _ := a.readPage(ctx, tab)
		return page.Focused.Value
	}
	clicked, _ := a.focus(ctx)
	if holder, held := keyboardContents(ctx); held {
		if holder.Value != "" || typingPlaces[holder.Role] || (clicked.Ref != "" && holder.Ref == clicked.Ref) {
			return holder.Value
		}
	}
	if clicked.Ref == "" {
		return ""
	}
	for _, it := range items {
		if it.Ref == clicked.Ref {
			return it.Label
		}
	}
	return clicked.Label
}

// matchCheck is act.Match with the focused field's text read only for the one check that looks at it, since that read is a round trip to the accessibility tree on every poll of a wait. Input: the call's context, the check, and a fresh reading's title and items. Output: what act.Match says.
func (a *Agent) matchCheck(ctx context.Context, check act.Check, title string, items []act.Item) (bool, string) {
	// Only a job's own page is matched this way; the owner's screen is compared by picture.
	if check.Kind == act.ScreenChanged {
		if last := a.lastScreen(ctx); title != last.title || act.Format(items) != strings.Join(last.lines, "\n") {
			return true, "the page looks different"
		}
		return false, "the page looks the same"
	}
	focused := ""
	if check.Kind == act.FieldHolds {
		focused = a.focusedText(ctx, items)
	}
	return act.Match(check, title, items, focused)
}

// listCheck reports whether a check is matched against the numbered listing rather than against the window itself. Input: the check's kind. Output: true for item_present and item_absent, false for the other two.
func listCheck(kind string) bool {
	return kind == act.ItemPresent || kind == act.ItemAbsent
}

// CheckHolds reads the screen once and says whether a check is already satisfied. Input: a context and the check a job wrote down for the action it is about to take. Output: true when that one reading matches it, false when it does not, when the check names nothing to look for, or when the screen cannot be read at all.
// It is the reading a job takes before it acts, to tell a check that was true either way from one the action made true, so it does none of what wait_for does around the same match: no polling, since nothing has acted yet and there is nothing to wait for, and no second walk to ask whether another window came to the front, since nothing has happened that could have brought one.
func (a *Agent) CheckHolds(ctx context.Context, check act.Check) bool {
	if check.Value == "" {
		return false
	}
	// A screen_changed check can never already hold; what the pre-check does is keep the picture the change is judged against.
	if check.Kind == act.ScreenChanged {
		if a.webTab(ctx) != nil {
			return false
		}
		a.keepBeforeShot(ctx)
		return false
	}
	_, title, nodes, err := a.readWindow(ctx)
	if err != nil {
		return false
	}
	held, _ := a.matchCheck(ctx, check, title, act.Filter(nodes))
	return held
}

// waitFor polls the window in front until the expected change shows up or the timeout runs out. Input: the check the caller wrote down before it acted and how long to wait. Output: act.WaitPassPrefix and what was found when the change came, act.WaitFailPrefix with how long it waited and what was there when it did not, or an "error:" line when the check itself says nothing that can be looked for.
// It reads the screen without storing what it read: the numbered list a click resolves against is the one the last observe_screen produced, and renumbering it behind the model's back is how a click lands on the wrong row.
func (a *Agent) waitFor(ctx context.Context, check act.Check, timeout time.Duration) string {
	if check.Value == "" {
		return toolError("wait_for needs the text to look for, in value")
	}
	switch check.Kind {
	case act.TitleContains, act.ItemPresent, act.ItemAbsent, act.FieldHolds:
	case act.ScreenChanged:
		if a.webTab(ctx) == nil {
			return a.waitForScreenChange(ctx, timeout)
		}
	default:
		return toolError(fmt.Sprintf("wait_for has no check called %q; it has %s, %s, %s, %s and %s", check.Kind, act.TitleContains, act.ItemPresent, act.ItemAbsent, act.FieldHolds, act.ScreenChanged))
	}

	deadline := time.Now().Add(timeout)
	why := "the screen could not be read at all"
	for {
		_, title, nodes, err := a.readWindow(ctx)
		if err == nil {
			items := act.Filter(nodes)
			var ok bool
			ok, why = a.matchCheck(ctx, check, title, items)
			// A list check is only about the window the step acted in. Another window that took focus since carries its own items, and it satisfies item_present by coincidence and item_absent by never having held the thing at all, so while the front window is not the one the list came from neither may pass. A title check is about whatever is in front by definition and is left alone.
			if ok && listCheck(check.Kind) && a.webTab(ctx) == nil {
				if changed := a.frontAppChanged(ctx); changed != "" {
					ok, why = false, strings.TrimPrefix(changed, "error: ")
				}
			}
			if ok {
				return act.WaitPassPrefix + why
			}
		}
		if !time.Now().Before(deadline) {
			return fmt.Sprintf("%s%s: %s", act.WaitFailPrefix, timeout.Round(time.Millisecond), why)
		}
		select {
		case <-time.After(waitPollEvery):
		case <-ctx.Done():
			return fmt.Sprintf("%s%s: %s", act.WaitFailPrefix, time.Since(deadline.Add(-timeout)).Round(time.Millisecond), why)
		}
	}
}

// keepBeforeShot takes a picture of the screen and keeps it on the ask for the next screen_changed wait. Input: the call's context. Output: none; a camera that is not wired or fails leaves nothing kept.
func (a *Agent) keepBeforeShot(ctx context.Context) {
	if a.capture == nil {
		return
	}
	c, err := a.capture(ctx)
	if err != nil {
		return
	}
	s := a.askState(ctx)
	s.mu.Lock()
	s.beforeShot = c
	s.mu.Unlock()
}

// waitForScreenChange polls pictures of the screen until one differs from the picture kept before the action, or the timeout runs out. A wait with no kept picture takes one now, so the check then says whether the screen goes on changing; if no baseline picture can be taken at all, the timeout ends with a message saying so, rather than the "looks the same" message that would wrongly claim a comparison was made. Input: the call's context and how long to wait. Output: the same pass and fail lines the list checks give.
func (a *Agent) waitForScreenChange(ctx context.Context, timeout time.Duration) string {
	if a.capture == nil {
		return toolError("wait_for screen_changed needs the camera, and none is wired")
	}
	s := a.askState(ctx)
	s.mu.Lock()
	before := s.beforeShot
	s.mu.Unlock()
	if len(before.Data) == 0 {
		a.keepBeforeShot(ctx)
		s.mu.Lock()
		before = s.beforeShot
		s.mu.Unlock()
	}
	// hadBaseline records whether a picture to compare against was ever obtained. Without one, every comparison in the loop below is unknowable, and running out the clock must not be reported as "the screen looks the same" — that claims a comparison happened when none could.
	hadBaseline := len(before.Data) > 0
	deadline := time.Now().Add(timeout)
	for {
		if !hadBaseline {
			a.keepBeforeShot(ctx)
			s.mu.Lock()
			before = s.beforeShot
			s.mu.Unlock()
			hadBaseline = len(before.Data) > 0
		}
		after, err := a.capture(ctx)
		if err == nil {
			if changed, known := screenChanged(before, after); known && changed {
				s.mu.Lock()
				s.beforeShot = tracker.Capture{}
				s.mu.Unlock()
				return act.WaitPassPrefix + "the screen looks different from before the action"
			}
		}
		if !time.Now().Before(deadline) {
			if !hadBaseline {
				return fmt.Sprintf("%s%s: no baseline screenshot was available, so nothing could be compared", act.WaitFailPrefix, timeout.Round(time.Millisecond))
			}
			return fmt.Sprintf("%s%s: the screen looks the same as before the action", act.WaitFailPrefix, timeout.Round(time.Millisecond))
		}
		select {
		case <-time.After(pressPoll):
		case <-ctx.Done():
			if !hadBaseline {
				return fmt.Sprintf("%s%s: no baseline screenshot was available, so nothing could be compared", act.WaitFailPrefix, timeout.Round(time.Millisecond))
			}
			return fmt.Sprintf("%s%s: the screen looks the same as before the action", act.WaitFailPrefix, timeout.Round(time.Millisecond))
		}
	}
}

// frontAppChanged is frontWindowChanged for a list check: only a different application in front counts, since the same application renaming its window (Spotify's title becomes the song the moment Play is pressed) is often the very change a check waits for. Input: the call's context. Output: "" when the same application is in front, else frontWindowChanged's own line.
func (a *Agent) frontAppChanged(ctx context.Context) string {
	last := a.lastScreen(ctx)
	app, _, _, err := a.observe(ctx)
	if err != nil {
		return toolError("I cannot read which window is in front, so I could not check what you were waiting for; call observe_screen")
	}
	if app == last.app {
		return ""
	}
	return a.frontWindowChanged(ctx)
}
