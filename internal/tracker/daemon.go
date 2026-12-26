package tracker

import (
	"bytes"
	"context"
	"errors"
	"hash/maphash"
	"image"
	"image/png"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"june/internal/obs"

	"go.opentelemetry.io/otel/attribute"
)

// recaptureInterval is how often a window that stays in front is read again.
const recaptureInterval = 5 * time.Minute

// RecentCapture is how old a capture may be and still count as what the screen shows now: one missed recapture. Past it the window may show something else.
const RecentCapture = 2 * recaptureInterval

// Tiered-capture tuning. AT-SPI/UIA text is tried first (free); vision (screenshot -> LLM) only fires when that text comes up nearly empty, and no more often than minVisionInterval.
const (
	thinTextThreshold = 200              // runes; below this, accessibility is treated as blind
	minVisionInterval = 90 * time.Second // floor between vision calls
)

// meetingCaptureInterval is how often a call in progress is read on its own, regardless of what has focus. A meeting window's participant list and presenter label change on the scale of a minute, and reading it costs one AT-SPI walk, so once a minute keeps the whole call in the timeline without crowding out the user's actual activity.
const meetingCaptureInterval = time.Minute

// Bounds for the three calls the capture path makes outside this process. Every one of them used to carry the daemon's own context, which has no deadline, so a peer that accepted the request and then stopped answering held the tick goroutine for as long as it liked: no window polling, no dwell emission, no recapture, and the ticker's one-slot buffer drops every tick missed meanwhile. They are three different numbers because they are three different calls — two messages to programs on this machine and one request over the internet — and one number would be either too short for the model or useless for the local ones.
const (
	// mediaProbeTimeout bounds the MPRIS read: ListNames on the session bus, then one PlaybackStatus property Get per media player registered on it. Measured on this desktop at 0.6-3.2 ms with a player running. Two seconds is not a performance budget, it is a floor under "this player is never answering" — godbus's own reply timeout is 25 seconds, ten times the tick interval, so without this a browser restarting mid-poll costs a dozen ticks.
	mediaProbeTimeout = 2 * time.Second
	// screenshotTimeout bounds the screen grab: a Screenshot call to gnome-shell, which writes the PNG to a temp file, plus reading that file back. Measured on this desktop at 510-527 ms for a 424 KB full-screen PNG. Five seconds is ten times that, which covers a compositor busy redrawing a second monitor, and stops short of the portal fallback's consent dialog: a dialog nobody is looking at should expire rather than hold the loop open.
	screenshotTimeout = 5 * time.Second
	// textReadTimeout bounds the accessibility read. On Linux that read states and enforces its own 2.5-second budget over the whole operation, dialling the bus included, and measured 7-13 ms on the focused window here; this sits half a second above that budget so it never pre-empts a read doing its job. It exists for the platforms whose reader has no budget of its own — the Windows path spawns a PowerShell process per read and waits on it with nothing bounding the wait.
	textReadTimeout = 3 * time.Second
	// lockProbeTimeout bounds the lock-screen probe, which runs first thing on every tick, ahead of the window read. The probe itself now gives its D-Bus call a second (see lock_linux.go), and this is the same second enforced from the tick loop, so a probe that wedges somewhere the call's own context does not reach still costs one tick rather than the whole loop.
	lockProbeTimeout = time.Second
	// visionTimeout bounds the vision model call: a few hundred kilobytes of PNG uploaded to the model and a structured reply generated from it, which is a network round trip and normally several seconds. It gets tens of seconds where the local calls get single digits because that is what the call costs when it is working, and it can afford them: minVisionInterval already limits it to one call per ninety seconds, so a slow one delays no other vision capture. Forty-five seconds covers a poor uplink and one internal retry and still returns before the next attempt is due.
	visionTimeout = 45 * time.Second
	// ocrTimeout bounds the tesseract run on one screenshot. Measured on this desktop at 3.4-4.1 s of one core for a 1920x1080 capture, with a peak of 68 MB; thirty seconds is about eight times that, for a laptop busy with a build, and a run that overruns is killed rather than left holding memory.
	ocrTimeout = 30 * time.Second
)

// captureBounds holds those deadlines, and the lock probe's, on the Daemon so a test can shrink them rather than wait out the real ones.
type captureBounds struct {
	text       time.Duration
	media      time.Duration
	screenshot time.Duration
	vision     time.Duration
	ocr        time.Duration
	lock       time.Duration
}

type Daemon struct {
	eye       Tracker
	interval  time.Duration
	dwellTime time.Duration
	blocklist []string
	eventChan chan Activity
	capturer  func() string // injectable for tests; nil = real capture
	visionFn  func(ctx context.Context, png []byte) Sight
	ocr       func(ctx context.Context, png []byte) string // nil when this machine has no OCR program
	paused    atomic.Bool

	// The three calls the capture path makes outside this process, held as fields so a test can stand in one that never answers and prove the caller still comes back. NewDaemon points them at the real ones.
	text       func() (screenRead, error)
	media      func(ctx context.Context) bool
	screenshot func(ctx context.Context) ([]byte, error)
	bounds     captureBounds

	// meeting reads the window of a call in progress, wherever it is on the desktop, and meetingEvery is how often the watcher does it. Both are fields so a test can drive the watcher without an accessibility bus and without waiting a minute for a tick.
	meeting      func() (app, title, text string, ok bool)
	meetingEvery time.Duration

	// capturing is held for the whole of one capture, so only one runs at a time. The per-tier "last text" trackers are plain variables owned by the capture, and a second concurrent capture would race them as well as paying twice for the expensive tier.
	capturing atomic.Bool
	// lastCapture is when a capture last read the screen, as Unix nanoseconds, because the tick loop reads it while a capture goroutine writes it.
	lastCapture atomic.Int64
	// lastSeen is the window the tick loop most recently polled, including one it went on to skip. It is atomic because a capture goroutine reads it while the loop writes it, and it is what a finished capture checks the text it just read against.
	lastSeen atomic.Pointer[Activity]
	// lastReal is the window the user is in, or was in just before June or the shell took the focus, and nil when the tick loop cannot say or may not. It is atomic because /context reads it from a request goroutine (see WindowInFront).
	lastReal atomic.Pointer[Activity]
	// windowUnread is true while the reader of the window in front fails.
	windowUnread atomic.Bool

	// seenAgain is told of a window that was read again and had not changed.
	seenAgain func(app, title string)
	// behindJune is the package's windowBehindJune.
	behindJune func() (*Activity, error)
	// frontPixels is the package's reader of the same name, and lastRead the application and picture OCR last read, which only the capture touches.
	frontPixels func(shotWidth int) (app string, rect image.Rectangle, ok bool)
	lastRead    ocrRead
}

// withBudget runs work and returns what it produced, or the zero value once ctx's deadline passes, whichever happens first. Input: a context carrying the deadline and a function doing the work. Output: the work's value, or the zero value when the deadline won.
// Work that overran keeps running on its own goroutine — nothing can stop a call that is not watching its context — but the caller gets its goroutine back, which is the thing the tick loop needs. Every use of this is either a call that does honour its context, in which case the goroutine ends by itself moments later, or a D-Bus dial, which ends when its socket does.
func withBudget[T any](ctx context.Context, work func() T) T {
	done := make(chan T, 1)
	go func() { done <- work() }()
	select {
	case v := <-done:
		return v
	case <-ctx.Done():
		var zero T
		return zero
	}
}

// shot is one screenshot attempt's bytes and error together, so the two-value call can pass through withBudget.
type shot struct {
	png []byte
	err error
}

// lastCaptureAt reports when the capture path last read the screen. Output: the zero time when no capture has run yet.
func (d *Daemon) lastCaptureAt() time.Time {
	n := d.lastCapture.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// Pause suspends activity emission. The polling loop still runs so Resume takes effect promptly.
// sessionLocked reports whether the desktop session's lock screen is up; the platform file sets it (Linux: GNOME's screensaver over D-Bus). Nil means no way to know, which reads as unlocked.
var sessionLocked func() bool

// accessibilityUp reports whether the desktop's accessibility bus can be reached; the Linux file sets it. Nil means window text does not depend on such a bus.
var accessibilityUp func() bool

// windowBehindJune names the window in front, passing over June's own; the X11 file sets it. Nil where only the tick loop's last poll can say.
var windowBehindJune func() (*Activity, error)

// frontPixels says which application is in front, passing over June, and where its window is in a screenshot of the given width; the X11 file sets it. ok is false when that could not be read or a blocked window would be in the picture. Nil on a desktop that never says.
var frontPixels func(shotWidth int) (app string, rect image.Rectangle, ok bool)

// SessionLocked is the exported read of the lock probe for other packages (the overnight dreaming loop uses it as its idle signal). False when the platform gives no way to know.
func SessionLocked() bool { return sessionLocked != nil && sessionLocked() }

// inputIdle reports real time since the last keyboard/mouse input; the platform file sets it (Linux: GNOME Mutter's IdleMonitor over D-Bus). Nil means no way to know.
var inputIdle func() (time.Duration, error)

// errNoIdleProbe is returned when this platform has no input-idle probe wired.
var errNoIdleProbe = errors.New("tracker: no input-idle probe on this platform")

// InputIdle is the exported read of the input-idle probe for other packages (the overnight dreaming loop uses it to tell a screen-content change from the user actually touching the keyboard or mouse). An error means there is no way to know, and callers should fall back to their own heuristic.
func InputIdle() (time.Duration, error) {
	if inputIdle == nil {
		return 0, errNoIdleProbe
	}
	return inputIdle()
}

func (d *Daemon) Pause() { d.paused.Store(true) }

// Resume re-enables activity emission after a Pause.
func (d *Daemon) Resume() { d.paused.Store(false) }

// IsPaused reports whether tracking is currently paused.
func (d *Daemon) IsPaused() bool { return d.paused.Load() }

// SetVisionFn injects the vision describer (image -> structured sight). When set, the tiered capturer falls back to a screenshot + this function whenever accessibility text is too thin to be useful. nil disables the vision tier (text-only).
func (d *Daemon) SetVisionFn(fn func(ctx context.Context, png []byte) Sight) {
	d.visionFn = fn
}

// SetSeenAgain wires what is told when a window was read again and had not changed, since such a read stores nothing. Input: a function taking the window's app and title.
func (d *Daemon) SetSeenAgain(fn func(app, title string)) { d.seenAgain = fn }

// MatchesBlocklist reports whether app should be blocked from tracking. Normalizes both sides (lowercase, trim, strip trailing ".exe") and matches by substring, so one blocklist entry works across platforms — Windows names carry ".exe", Linux names (AT-SPI/X11/Wayland) never do and often show up reverse-DNS or lowercase ("org.keepassxc.KeePassXC", "1password").
func MatchesBlocklist(app string, blocklist []string) bool {
	normalizedApp := normalizeAppIdentifier(app)
	if normalizedApp == "" {
		return false
	}
	for _, entry := range blocklist {
		normalizedEntry := normalizeAppIdentifier(entry)
		if normalizedEntry != "" && strings.Contains(normalizedApp, normalizedEntry) {
			return true
		}
	}
	return false
}

// normalizeAppIdentifier lowercases, trims whitespace, and strips a trailing ".exe" so Windows and Linux app-name forms can be compared uniformly.
func normalizeAppIdentifier(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".exe")
	return s
}

// skipReason names why the window just polled is not the user's activity, or "" when it is one to record. The cases: a window nothing could identify, which carries zero information and would pollute every later summary with "Unknown | Unknown" lines; a surface of the Windows shell (see windowsShell), which the user passes through on the way to a window; June's own window, because recording the hover files the assistant as an episode and pushes the window the user came from out of the live buffer, so /context answers with June itself; and an application on the blocklist.
// screenLocked reports whether the session's lock screen is up, giving the probe d.bounds.lock to answer. Input: none. Output: true only when the probe answered and said locked; a probe that has not answered in time reads as unlocked, because wrongly refusing to capture is the harmful direction to fail in.
func (d *Daemon) screenLocked() bool {
	if sessionLocked == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), d.bounds.lock)
	defer cancel()
	return withBudget(ctx, sessionLocked)
}

func (d *Daemon) skipReason(act Activity) string {
	switch {
	case act.App == "Unknown" && act.Title == "Unknown":
		return "unidentified"
	case act.App == windowsShell:
		return "shell"
	case IsJuneWindow(act.App, act.Title):
		return "june"
	case MatchesBlocklist(act.App, d.blocklist):
		return "blocked"
	}
	return ""
}

func NewDaemon(eye Tracker, interval time.Duration, dwellTime time.Duration, blocklist []string, eventChan chan Activity) *Daemon {
	SetBlocklist(blocklist)
	if interval <= 0 {
		interval = 2 * time.Second // default polling
	}
	if dwellTime <= 0 {
		dwellTime = 3 * time.Second // default dwell time
	}

	d := &Daemon{
		eye: eye, interval: interval, dwellTime: dwellTime, blocklist: blocklist, eventChan: eventChan,
		text: extractText, media: mediaPlaying, screenshot: grabScreen, ocr: NewOCR(),
		behindJune: windowBehindJune, frontPixels: frontPixels, meeting: extractMeetingWindow, meetingEvery: meetingCaptureInterval,
		bounds: captureBounds{text: textReadTimeout, media: mediaProbeTimeout, screenshot: screenshotTimeout, vision: visionTimeout, ocr: ocrTimeout, lock: lockProbeTimeout},
	}
	watching.Store(d)
	return d
}

func (d *Daemon) Start(ctx context.Context) {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()

	var lastActivity *Activity
	var pendingActivity *Activity
	var pendingSince time.Time
	var emittedCurrent bool

	// use injected capturer (tests) or default to tiered capture with diff tracking. The default path needs the current activity so vision can skip the bare desktop; the test capturer ignores it.
	// lastA11yText/lastVisionText are tracked separately (not one shared "last text") so a tier switch on an
	// unchanged screen doesn't compare one tier's text against the other's and falsely look like a change.
	// These are read and written only by the capture, which runs one at a time, so they need no lock of their own.
	var lastA11yText, lastVisionText string
	var lastVisionTime time.Time
	capture := func(act Activity) captureOut {
		if d.capturer != nil {
			return captureOut{text: d.capturer()}
		}
		return d.tieredCapture(ctx, act, &lastA11yText, &lastVisionText, &lastVisionTime)
	}

	tracer := obs.GetTracer(ctx, "june.tracker")

	// The call is read on its own goroutine, not on this loop. One AT-SPI walk is allowed 2.5 seconds and this loop ticks every two, so doing it inline would stall window polling for longer than its own interval — and a big meeting window, the case this exists for, is exactly the slow walk.
	if d.capturer == nil {
		go d.watchMeetingWindow(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if d.paused.Load() {
				d.lastReal.Store(nil)
				continue
			}

			_, span := tracer.Start(ctx, "Tracker.PollActiveWindow")

			// A locked screen is not the user's activity: capturing through the shield files the lock clock and "press a key to unlock" as episodes, which then surface in summaries as the day's doings. The pending activity is left alone for the same reason as a skipped window below — the user comes back to the window they locked the screen in.
			if d.screenLocked() {
				d.lastReal.Store(nil)
				span.SetAttributes(attribute.Bool("tracker.locked", true))
				span.End()
				continue
			}

			activity, err := d.eye.GetActiveWindow()
			if err != nil {
				span.RecordError(err)
				if !d.windowUnread.Swap(true) {
					slog.Error("tracker: failed to get active window", "error", err)
				}
				d.noteWindow(Activity{})
				span.End()
				continue
			}
			d.windowUnread.Store(false)
			d.noteWindow(*activity)

			// A window that is not the user's activity is a transient skip, and the pending activity is deliberately left as it was. The user is glancing at June's hover or a password manager and comes straight back to the window they were in; the loop then sees that window as unchanged, and only a pending activity can be emitted, so clearing it here meant a window with a steady title was never recorded for as long as the user stayed in it.
			if reason := d.skipReason(*activity); reason != "" {
				span.SetAttributes(attribute.String("tracker.skipped", reason))
				span.End()
				continue
			}

			changed := lastActivity == nil || activity.App != lastActivity.App || activity.Title != lastActivity.Title

			if changed {
				lastActivity = activity
				pendingActivity = activity
				pendingSince = time.Now()
				emittedCurrent = false
				span.SetAttributes(
					attribute.Bool("tracker.changed", true),
					attribute.String("tracker.app", activity.App),
					attribute.String("tracker.state", "pending"),
				)
			} else if pendingActivity != nil && !emittedCurrent {
				if time.Since(pendingSince) >= d.dwellTime {
					span.SetAttributes(
						attribute.Bool("tracker.changed", false),
						attribute.String("tracker.state", "emitted"),
					)

					// Handed to a goroutine of its own, so a capture that takes seconds costs this loop nothing. emittedCurrent is set now rather than after the send, because the capture will do the send itself; a capture already in flight leaves it unset, so the next tick tries again.
					if d.captureAndEmit(ctx, *pendingActivity, capture, false) {
						emittedCurrent = true
					}
				} else {
					span.SetAttributes(
						attribute.Bool("tracker.changed", false),
						attribute.String("tracker.state", "dwelling"),
					)
				}
			} else if emittedCurrent && d.capturer == nil && time.Since(d.lastCaptureAt()) >= recaptureInterval {
				// periodic re-capture: same window, 5 min elapsed. Also off this goroutine, and dropped when the screen has not changed.
				d.captureAndEmit(ctx, *lastActivity, capture, true)
				span.SetAttributes(
					attribute.Bool("tracker.changed", false),
					attribute.String("tracker.state", "idle"),
				)
			} else {
				span.SetAttributes(
					attribute.Bool("tracker.changed", false),
					attribute.String("tracker.state", "idle"),
				)
			}

			span.End()
		}
	}
}

// captureAndEmit reads the screen for one activity and puts the result on the activity channel, on a goroutine of its own so the tick loop keeps polling while a slow screenshot or model call is in flight. Input: the context that ends at shutdown, the activity to capture for, the capture function, and whether a capture that found nothing new should be dropped rather than emitted. Output: false when a capture was already in flight and this one was skipped, true when one was started.
// Only one capture runs at a time, and the flag is held across the send as well as the capture, so the events two captures produce reach the channel in the order the loop asked for them.
func (d *Daemon) captureAndEmit(ctx context.Context, ev Activity, capture func(Activity) captureOut, dropIfUnchanged bool) bool {
	if !d.capturing.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer d.capturing.Store(false)
		out := capture(ev)
		// The capture reads whatever has focus while it runs, which is up to three seconds after the tick loop decided which window this episode is for and ran skipReason against it. So the window is read again here, and text that came out of a different application is dropped rather than filed under this one: dwell in Brave, Alt-Tab to KeePassXC, and the vault's contents were written as app=Brave with the blocklist never consulted.
		moved := d.movedOn(ev)
		if moved {
			out = captureOut{}
		}
		if dropIfUnchanged && out.text == "" {
			if !moved && d.seenAgain != nil {
				d.seenAgain(ev.App, ev.Title)
			}
			return
		}
		applyCapture(&ev, out)
		slog.Debug("activity tracked", "app", ev.App)
		if dropIfUnchanged {
			// Periodic re-capture: nothing is waiting on this send, so a full channel (the consumer busy, or stalled) must drop the event rather than hold this goroutine — the next re-capture is five minutes away regardless, but a blocked send here would also wedge d.capturing and stop every dwell-triggered capture behind it.
			select {
			case d.eventChan <- ev:
			default:
				slog.Debug("dropped a periodic recapture, the activity channel was full")
			}
			return
		}
		select {
		case d.eventChan <- ev:
		case <-ctx.Done():
		}
	}()
	return true
}

// movedOn reports whether the user left the window a capture was started for while that capture was running. Input: the activity the capture was started for. Output: true only when the tick loop has since polled a different, named application; no poll yet, or one that could not name what it found, reports false, because "cannot tell" must not throw away a capture that is probably fine.
// It reads the tick loop's own latest poll rather than asking the window reader again: the loop polls every couple of seconds regardless, so its answer is at most one interval stale, and a second reader would put two goroutines on a Tracker that is only ever called from one.
// Only the application is compared. A title that changed under the same application is the same application's text, which is a page named a little wrongly rather than another program's contents filed under this one.
func (d *Daemon) movedOn(ev Activity) bool {
	now := d.lastSeen.Load()
	if now == nil || now.App == "" || now.App == "Unknown" {
		return false
	}
	return now.App != ev.App
}

// noteWindow records the window the tick loop just polled, whether or not it is one worth recording. Input: the polled activity, empty when the poll failed. Output: none. A window that is about to be skipped is exactly the one a capture in flight needs to know about, so this runs before skipReason.
func (d *Daemon) noteWindow(a Activity) {
	d.lastSeen.Store(&a)
	if passedOver(a) {
		return
	}
	if a.App == "" || d.skipReason(a) != "" {
		d.lastReal.Store(nil)
		return
	}
	d.lastReal.Store(&Activity{App: a.App, Title: a.Title})
}

// windowInFrontWait bounds each of the two reads WindowInFront makes, which a question waits for.
const windowInFrontWait = 300 * time.Millisecond

// WindowInFront names the window the user is in right now, passing over June's own and the Windows shell. Input: a context. Output: its app and title, with no text, and false when observation is paused, the screen is locked, a blocked application is in front, or nothing can tell. Where the window behind June cannot be read live, it is the one the tick loop last polled, which the loop forgets as soon as it cannot see.
func (d *Daemon) WindowInFront(ctx context.Context) (Activity, bool) {
	if d.paused.Load() || d.screenLocked() {
		return Activity{}, false
	}
	read := func(reader func() (*Activity, error)) *Activity {
		ctx, cancel := context.WithTimeout(ctx, windowInFrontWait)
		defer cancel()
		return withBudget(ctx, func() *Activity {
			a, err := reader()
			if err != nil {
				return nil
			}
			return a
		})
	}
	a := read(d.eye.GetActiveWindow)
	if a == nil || passedOver(*a) {
		if d.behindJune != nil {
			a = read(d.behindJune)
		} else {
			a = d.lastReal.Load()
		}
	}
	if a == nil || d.skipReason(*a) != "" {
		return Activity{}, false
	}
	return Activity{App: a.App, Title: a.Title}, true
}

// passedOver reports whether a window is June's own or the Windows shell's, which the user goes through on the way to the window they mean.
func passedOver(a Activity) bool { return IsShell(a.App) || IsJuneWindow(a.App, a.Title) }

// watchMeetingWindow reads the window of a call in progress once a minute, whether or not it has focus, and emits it as an activity of its own.
// The focused window is the wrong window during a meeting: on 2026-08-31 a thirty-nine minute standup produced twenty-seven episodes and not one was the call, because the user spent it in ClickUp and a terminal. Participant tiles and presenter labels are the only things on the machine that name who is talking, and none of them were ever captured.
func (d *Daemon) watchMeetingWindow(ctx context.Context) {
	tick := time.NewTicker(d.meetingEvery)
	defer tick.Stop()
	// lastText is the title and body together, so a call whose body is empty still deduplicates on its title changing — which is how a browser-hosted meeting reports who joined.
	var lastText string
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if d.paused.Load() || d.screenLocked() {
				continue
			}
			app, title, text, ok := d.meeting()
			// Logged either way, because a silent watcher makes "no call is open" and "this never ran" look identical — which is exactly what happened on 2026-09-01, when two recorded meetings produced no meeting-window episode and nothing on disk could say which of the two it was.
			if !ok {
				slog.Debug("no call window on screen", "checked", "meeting watcher")
				continue
			}
			slog.Debug("read the call's window", "app", app, "runes", len([]rune(text)))
			// The title is captured even when the body is empty, which is the normal case rather than an edge one: a Chromium window exposes no accessibility text unless the browser was launched with --force-renderer-accessibility, and a meeting in a browser tab is how most calls happen here. The title alone is what names the other person — a Teams tab reads "Chat | Vexil Quorin | Microsoft Teams" — so requiring body text threw away the only thing on the machine that answers "who was in the room".
			// The watcher emits onto the same channel the tick loop does, so it goes through the same two calls the tick loop makes before a window becomes an episode: Normalize, so a window with no application name is still filed under one rather than reaching the store with App and Title both empty, and skipReason, which is where the blocklist, June's own window and an unidentifiable window are refused.
			act := *Normalize(app, title)
			act.ScreenText = text
			if reason := d.skipReason(act); reason != "" {
				slog.Debug("skipped the call's window", "reason", reason)
				continue
			}
			key := act.Title + "\x00" + text
			if key == lastText {
				continue
			}
			// lastText is only advanced once the activity is actually on the channel. Recording it before the send would mean one full channel silently retires this meeting's window for good: the text does not change from minute to minute, so every later read would match what was never sent and be skipped.
			// Non-blocking on purpose: a full channel means the consumer is busy, and the next tick is a minute away. No ctx case here — a select with a default never blocks, so one would be unreachable; shutdown is the outer select's job.
			select {
			case d.eventChan <- act:
				lastText = key
			default:
				slog.Debug("dropped a meeting window capture, the activity channel was full")
			}
		}
	}
}

// CanOCR reports whether this machine has the local OCR program the capture falls back on, which takes screenshots of its own even when no vision model is set up.
func (d *Daemon) CanOCR() bool { return d.ocr != nil }

// ocrRead identifies one picture OCR read: the application in it and a hash of its pixels, 0 when they were not hashed.
type ocrRead struct {
	app string
	sum uint64
}

var pixelSeed = maphash.MakeSeed()

// ocrPicture cuts a screenshot down to the window in front, so OCR reads no other window and an unchanged one is recognised. Input: the application the capture is for and the screenshot. Output: the picture to read and what identifies it; the whole screenshot on a desktop that never says where a window is; false when it did not say this time, a blocked window would be in the picture, or another application is in front by now.
func (d *Daemon) ocrPicture(app string, shot []byte) ([]byte, ocrRead, bool) {
	if d.frontPixels == nil {
		return shot, ocrRead{}, true
	}
	img, _, err := image.Decode(bytes.NewReader(shot))
	if err != nil {
		return shot, ocrRead{}, true
	}
	front, rect, ok := d.frontPixels(img.Bounds().Dx())
	if !ok {
		return nil, ocrRead{}, false
	}
	rect = rect.Intersect(img.Bounds())
	if front != app || rect.Empty() {
		return nil, ocrRead{}, false
	}
	window := shrink(img, rect, rect.Dx(), rect.Dy())
	read := ocrRead{app: app, sum: maphash.Bytes(pixelSeed, window.Pix)}
	if read == d.lastRead {
		return nil, read, true
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, window); err != nil {
		return nil, ocrRead{}, false
	}
	return out.Bytes(), read, true
}

// screenRead is what one accessibility read of the focused window returned: its text, and the address of the web page it shows when it shows one.
type screenRead struct {
	text string
	url  string
}

type captureOut struct {
	text string
	// url is the address of the page in the focused window, or "" when it shows none.
	url   string
	sight Sight
	// frames holds one JPEG per monitor, the monitor the user is on first.
	frames [][]byte
}

func applyCapture(ev *Activity, out captureOut) {
	ev.ScreenText = out.text
	ev.URL = out.url
	ev.UserActivity = out.sight.UserActivity
	ev.VisibleText = out.sight.VisibleText
	if len(out.frames) > 0 {
		ev.ImageJPEG = out.frames[0]
		ev.ExtraJPEG = out.frames[1:]
	}
}

// tieredCapture reads accessibility text first (free), and only escalates to vision (screenshot -> LLM) when that text is too thin to describe what's on screen. A window that published no text at all and got nothing from vision is read off the screenshot by the local OCR program instead.
// Returns empty text when content is unchanged since the last capture, so callers never re-emit the same screen. Vision and OCR share one limit, thinTextThreshold and minVisionInterval, to keep cost down.
func (d *Daemon) tieredCapture(ctx context.Context, act Activity, lastA11yText, lastVisionText *string, lastVisionTime *time.Time) captureOut {
	// The accessibility read takes no context — the platform readers each open their own connection — so it is bounded from out here instead.
	textCtx, cancelText := context.WithTimeout(ctx, d.bounds.text)
	page := withBudget(textCtx, func() screenRead {
		r, err := d.text()
		if err != nil {
			return screenRead{}
		}
		return r
	})
	cancelText()
	text := page.text
	// The address is attached to whatever the capture emits, including a capture whose text did not change, because the page can change without its text doing so.
	withURL := func(out captureOut) captureOut {
		out.url = page.url
		return out
	}
	d.lastCapture.Store(time.Now().UnixNano())
	// The text length before any diffing is what says whether the window publishes anything: an unchanged screen emits no text either, so the emitted episode cannot tell blind from unchanged.
	slog.Debug("read the focused window's text", "app", act.App, "runes", len([]rune(text)))

	// vision only escalates for a real foreground app, never the bare desktop — or we'd snap and describe the wallpaper on a loop while the user is idle.
	visionEnabled := d.visionFn != nil && isVisionWorthy(act)
	// OCR is only for a window that published nothing: when it published some text, that text is better evidence than a guess at the pixels.
	ocrEnabled := d.ocr != nil && text == "" && isVisionWorthy(act)

	mediaCtx, cancelMedia := context.WithTimeout(ctx, d.bounds.media)
	mediaActive := withBudget(mediaCtx, func() bool { return d.media(mediaCtx) })
	cancelMedia()

	if !shouldUseVision(len([]rune(text)), visionEnabled || ocrEnabled, mediaActive, time.Since(*lastVisionTime)) {
		return withURL(resolveCapture(lastA11yText, lastVisionText, text, false, "", Sight{}, nil))
	}

	shotCtx, cancelShot := context.WithTimeout(ctx, d.bounds.screenshot)
	grab := withBudget(shotCtx, func() shot {
		png, err := d.screenshot(shotCtx)
		return shot{png: png, err: err}
	})
	cancelShot()
	// The limiter is stamped on the attempt, not on the success: a portal that refuses, or a compositor too busy to answer, otherwise left the interval unstarted and the next capture two seconds later tried the screenshot again.
	*lastVisionTime = time.Now()
	if grab.err != nil || len(grab.png) == 0 {
		return withURL(resolveCapture(lastA11yText, lastVisionText, text, false, "", Sight{}, nil))
	}
	png := grab.png

	var sight Sight
	var frames [][]byte
	if visionEnabled {
		visionCtx, cancelVision := context.WithTimeout(ctx, d.bounds.vision)
		sight = withBudget(visionCtx, func() Sight { return d.visionFn(visionCtx, png) })
		cancelVision()
		// Frames are stored only for captures the model saw. An OCR-only capture keeps the text and no picture of the screen.
		frames = screenFrames(png)
	}
	// Vision capture: drop a11y entirely. Browser/TUI chrome is why screenshots of June itself polluted memory.
	// Searchable text is the model's structured description, else the OCR text, else the window title.
	desc := sight.Text()
	if desc == "" && ocrEnabled {
		pic, read, ok := d.ocrPicture(act.App, png)
		if !ok || (read.sum != 0 && read == d.lastRead) {
			return withURL(captureOut{})
		}
		ocrCtx, cancelOCR := context.WithTimeout(ctx, d.bounds.ocr)
		started := time.Now()
		desc = withBudget(ocrCtx, func() string { return d.ocr(ocrCtx, pic) })
		cancelOCR()
		if desc != "" {
			d.lastRead = read
		}
		slog.Debug("read the screenshot by OCR", "app", act.App, "runes", len([]rune(desc)), "elapsed", time.Since(started))
	}
	if desc == "" {
		desc = strings.TrimSpace(act.Title)
	}
	return withURL(resolveCapture(lastA11yText, lastVisionText, text, true, desc, sight, frames))
}

// resolveCapture decides what a capture emits and updates the right per-tier "last text" tracker.
// The accessibility text is diffed against lastA11yText and that tracker is updated every call, regardless of
// which tier ends up being used — accessibility text is read unconditionally by tieredCapture above, so this
// keeps lastA11yText current even on a call where vision fires instead.
// When useVision is set, the emitted text (and change decision) comes from diffing desc against
// lastVisionText instead — a separate tracker, so a vision capture's stored description never gets compared
// against the next accessibility-tier capture's raw a11y text of the same, unchanged screen (that mismatch
// used to look like a change and cause a re-emit, even with nothing on screen actually different).
func resolveCapture(lastA11yText, lastVisionText *string, a11yText string, useVision bool, desc string, sight Sight, frames [][]byte) captureOut {
	a11yChanged := diff(lastA11yText, a11yText)
	if !useVision {
		return captureOut{text: a11yChanged}
	}
	shown := diff(lastVisionText, desc)
	if shown == "" {
		return captureOut{}
	}
	return captureOut{text: shown, sight: sight, frames: frames}
}

// windowsShell is the application the Windows tracker files every surface of the shell under: the desktop, a taskbar, Start, search, the notification and quick-settings panes, the task switcher (see winShell). None of them is something the user is doing, so skipReason passes over it the way it does an unidentified window, leaving the pending activity alone. It is a name of its own rather than Unknown because it is still a definite answer: a capture in flight while Start or search is in front read that surface and not the application it was started for, and movedOn drops it only for a poll that named a different application.
const windowsShell = "windows-shell"

// IsShell reports whether app is windowsShell, the name every surface of the Windows shell is read as. Input: an activity's app. Output: true for the shell, which /context must pass over exactly as skipReason does.
func IsShell(app string) bool { return app == windowsShell }

// nonWindowApps are the desktop/compositor/shell identifiers that mean no real app is focused. Without this gate the vision tier would screenshot and describe the wallpaper on every idle tick.
var nonWindowApps = map[string]struct{}{
	"":                {},
	"unknown":         {},
	"gnome-shell":     {},
	"org.gnome.shell": {},
	"gjs":             {},
	"mutter":          {},
	"plasmashell":     {},
	"kwin":            {},
	"desktop":         {},
	// Windows, by executable without ".exe": Start, search (SearchHost on Windows 11, SearchApp and SearchUI before it), the notification and quick-settings panes, the touch keyboard and emoji panel, and the lock screen. The desktop, the taskbar and the task switcher are explorer.exe, which is File Explorer too, so the Windows tracker tells those apart by window class instead (see winShell) and reports all of them as windowsShell.
	windowsShell:              {},
	"startmenuexperiencehost": {},
	"searchhost":              {},
	"searchapp":               {},
	"searchui":                {},
	"shellexperiencehost":     {},
	"shellhost":               {},
	"textinputhost":           {},
	"lockapp":                 {},
}

// isVisionWorthy reports whether the focused window is a real application worth describing with the vision tier (vs. the bare desktop / compositor shell).
func isVisionWorthy(act Activity) bool {
	app := strings.ToLower(strings.TrimSpace(act.App))
	_, isShell := nonWindowApps[app]
	return !isShell
}

// shouldUseVision decides whether to escalate to the (expensive) vision tier: needs vision enabled and the rate limit cleared.
// Text length normally gates it too (thin text = accessibility can't describe the screen), but mediaActive (an MPRIS player "Playing") bypasses that — a browser tab playing video returns plenty of chrome text while describing nothing about the video itself.
func shouldUseVision(textLen int, visionEnabled bool, mediaActive bool, sinceLastVision time.Duration) bool {
	if !visionEnabled {
		return false
	}
	if !mediaActive && textLen >= thinTextThreshold {
		return false
	}
	return sinceLastVision >= minVisionInterval
}

// diff returns text only when it differs from *last, updating *last in place.
func diff(last *string, text string) string {
	if text == "" || text == *last {
		return ""
	}
	*last = text
	return text
}
