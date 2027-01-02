package tracker

import (
	"context"
	"errors"
	"hash/maphash"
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

// thinTextThreshold is how many runes of accessibility text a window has to publish to be known by them. One with less is read off its picture by OCR on this machine.
const thinTextThreshold = 200

// meetingCaptureInterval is how often a call in progress is read on its own, regardless of what has focus. A meeting window's participant list and presenter label change on the scale of a minute, and reading it costs one AT-SPI walk, so once a minute keeps the whole call in the timeline without crowding out the user's actual activity.
const meetingCaptureInterval = time.Minute

// Bounds for the three calls the capture path makes outside this process. Every one of them used to carry the daemon's own context, which has no deadline, so a peer that accepted the request and then stopped answering held the tick goroutine for as long as it liked: no window polling, no dwell emission, no recapture, and the ticker's one-slot buffer drops every tick missed meanwhile. Each is sized for its own call.
const (
	// mediaProbeTimeout bounds the MPRIS read: ListNames on the session bus, then one PlaybackStatus property Get per media player registered on it. Measured on this desktop at 0.6-3.2 ms with a player running. Two seconds is not a performance budget, it is a floor under "this player is never answering" — godbus's own reply timeout is 25 seconds, ten times the tick interval, so without this a browser restarting mid-poll costs a dozen ticks.
	mediaProbeTimeout = 2 * time.Second
	// screenshotTimeout bounds the screen grab: a Screenshot call to gnome-shell, which writes the PNG to a temp file, plus reading that file back. Measured on this desktop at 510-527 ms for a 424 KB full-screen PNG. Five seconds is ten times that, which covers a compositor busy redrawing a second monitor, and stops short of the portal fallback's consent dialog: a dialog nobody is looking at should expire rather than hold the loop open.
	screenshotTimeout = 5 * time.Second
	// textReadTimeout bounds the accessibility read. On Linux that read states and enforces its own 2.5-second budget over the whole operation, dialling the bus included, and measured 7-13 ms on the focused window here; this sits half a second above that budget so it never pre-empts a read doing its job. It exists for the platforms whose reader has no budget of its own — the Windows path spawns a PowerShell process per read and waits on it with nothing bounding the wait.
	textReadTimeout = 3 * time.Second
	// lockProbeTimeout bounds the lock-screen probe, which runs first thing on every tick, ahead of the window read. The probe itself now gives its D-Bus call a second (see lock_linux.go), and this is the same second enforced from the tick loop, so a probe that wedges somewhere the call's own context does not reach still costs one tick rather than the whole loop.
	lockProbeTimeout = time.Second
	// ocrTimeout bounds the tesseract run on one screenshot. Measured on this desktop at 1 to 5.3 s of one core for a 1920x1000 terminal, with a peak of 89 MB; thirty seconds is about six times that, for a laptop busy with a build, and a run that overruns is killed rather than left holding memory.
	ocrTimeout = 30 * time.Second
)

// captureBounds holds those deadlines, and the lock probe's, on the Daemon so a test can shrink them rather than wait out the real ones.
type captureBounds struct {
	text       time.Duration
	media      time.Duration
	screenshot time.Duration
	ocr        time.Duration
	lock       time.Duration
}

type Daemon struct {
	eye       Tracker
	interval  time.Duration
	dwellTime time.Duration
	blocklist []string
	eventChan chan Activity
	capturer  func() string                                // injectable for tests; nil = real capture
	ocr       func(ctx context.Context, png []byte) string // nil when this machine has no OCR program
	// inCall reports whether a call is being recorded, which OCR leaves the CPU to; nil means never.
	inCall func() bool
	paused atomic.Bool
	// pauseChanges counts every pause and resume.
	pauseChanges atomic.Uint64

	// The three calls the capture path makes outside this process, held as fields so a test can stand in one that never answers and prove the caller still comes back. NewDaemon points them at the real ones.
	text       func() (screenRead, error)
	media      func(ctx context.Context, act Activity) bool
	screenshot func(ctx context.Context, app string) (windowShot, error)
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
	// untold is the browser whose private windows June cannot tell from the others, nil for none.
	untold atomic.Pointer[string]
	// unsureApp is the browser that last was notYet and unsurePolls how many polls in a row found it so; only the tick loop uses them.
	unsureApp   string
	unsurePolls int

	// seenAgain is told of a window that was read again and had not changed.
	seenAgain func(app, title string)
	// behindJune is the package's windowBehindJune.
	behindJune func() (*Activity, error)
	// ocrBudget is when OCR may run, and readAgain when a window OCR could not read yet is worth another try, as Unix nanoseconds, 0 for none; the tick loop reads that one.
	ocrBudget ocrBudget
	readAgain atomic.Int64
	// lastPictured is the window OCR last read, which WindowInFront reads from a request goroutine.
	lastPictured atomic.Pointer[ocrWindow]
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

// shot is one screenshot attempt's picture and error together, so the two-value call can pass through withBudget.
type shot struct {
	windowShot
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

// fullScreen reads whether the window in front fills the screen; the platform file sets it. Nil means no way to know.
var fullScreen func() bool

// FullScreen reports whether the window in front fills the whole screen, as a film or a presentation does. False where the platform does not say.
func FullScreen() bool { return fullScreen != nil && fullScreen() }

func (d *Daemon) Pause() {
	d.paused.Store(true)
	d.pauseChanges.Add(1)
}

// Resume re-enables activity emission after a Pause.
func (d *Daemon) Resume() {
	d.pauseChanges.Add(1)
	d.paused.Store(false)
}

// pausedSince reports whether June is paused, or was paused since pauseChanges read n, so that what was read meanwhile must be thrown away.
func (d *Daemon) pausedSince(n uint64) bool { return d.paused.Load() || d.pauseChanges.Load() != n }

// IsPaused reports whether tracking is currently paused.
func (d *Daemon) IsPaused() bool { return d.paused.Load() }

// SetInCall wires the check for a call being recorded, during which no window is read by OCR.
func (d *Daemon) SetInCall(fn func() bool) { d.inCall = fn }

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

// skipReason names why the window just polled is not the user's activity, or "" when it is one to record. The cases: a window nothing could identify, which carries zero information and would pollute every later summary with "Unknown | Unknown" lines; a surface of the Windows shell (see windowsShell), which the user passes through on the way to a window; June's own window, because recording the hover files the assistant as an episode and pushes the window the user came from out of the live buffer, so /context answers with June itself; an application on the blocklist; and a browser window that is private or may be.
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
	case IsPrivateWindow(act.App, act.Title):
		return "private"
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
		text: extractText, media: mediaPlaying, screenshot: shootWindow, ocr: NewOCR(),
		behindJune: windowBehindJune, meeting: extractMeetingWindow, meetingEvery: meetingCaptureInterval,
		bounds: captureBounds{text: textReadTimeout, media: mediaProbeTimeout, screenshot: screenshotTimeout, ocr: ocrTimeout, lock: lockProbeTimeout},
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

	// use injected capturer (tests) or default to tiered capture with diff tracking. The default path needs the current activity so OCR can skip the bare desktop; the test capturer ignores it.
	// lastA11yText/lastOCRText are tracked separately (not one shared "last text") so a tier switch on an
	// unchanged screen doesn't compare one tier's text against the other's and falsely look like a change.
	// These are read and written only by the capture, which runs one at a time, so they need no lock of their own.
	var lastA11yText, lastOCRText string
	capture := func(act Activity) captureOut {
		if d.capturer != nil {
			return captureOut{text: d.capturer()}
		}
		return d.tieredCapture(ctx, act, &lastA11yText, &lastOCRText)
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
				d.readAgain.Store(0)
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
			} else if emittedCurrent && d.capturer == nil && (time.Since(d.lastCaptureAt()) >= recaptureInterval || d.readDue()) {
				// periodic re-capture: same window, 5 min elapsed, or OCR may now read what it could not before. Also off this goroutine, and dropped when the screen has not changed.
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

// readDue reports whether a window OCR could not read yet may be tried again.
func (d *Daemon) readDue() bool {
	at := d.readAgain.Load()
	return at != 0 && time.Now().UnixNano() >= at
}

// captureAndEmit reads the screen for one activity and puts the result on the activity channel, on a goroutine of its own so the tick loop keeps polling while a slow screenshot or model call is in flight. Input: the context that ends at shutdown, the activity to capture for, the capture function, and whether a capture that found nothing new should be dropped rather than emitted. Output: false when a capture was already in flight and this one was skipped, true when one was started.
// Only one capture runs at a time, and the flag is held across the send as well as the capture, so the events two captures produce reach the channel in the order the loop asked for them.
func (d *Daemon) captureAndEmit(ctx context.Context, ev Activity, capture func(Activity) captureOut, dropIfUnchanged bool) bool {
	if !d.capturing.CompareAndSwap(false, true) {
		return false
	}
	pauses := d.pauseChanges.Load()
	go func() {
		defer d.capturing.Store(false)
		out := capture(ev)
		if d.pausedSince(pauses) {
			return
		}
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

// movedOn reports whether the user left the window a capture was started for while that capture was running. Input: the activity the capture was started for. Output: true only when the tick loop has since polled a different, named application, or a private window of the same one; no poll yet, or one that could not name what it found, reports false, because "cannot tell" must not throw away a capture that is probably fine.
// It reads the tick loop's own latest poll rather than asking the window reader again: the loop polls every couple of seconds regardless, so its answer is at most one interval stale, and a second reader would put two goroutines on a Tracker that is only ever called from one.
// Otherwise only the application is compared. A title that changed under the same application is the same application's text, which is a page named a little wrongly rather than another program's contents filed under this one.
func (d *Daemon) movedOn(ev Activity) bool {
	now := d.lastSeen.Load()
	if now == nil || now.App == "" || now.App == "Unknown" {
		return false
	}
	return now.App != ev.App || d.skipReason(*now) != ""
}

// noteWindow records the window the tick loop just polled, whether or not it is one worth recording. Input: the polled activity, empty when the poll failed. Output: none. A window that is about to be skipped is exactly the one a capture in flight needs to know about, so this runs before skipReason.
func (d *Daemon) noteWindow(a Activity) {
	d.lastSeen.Store(&a)
	d.noteUntold(a)
	if passedOver(a) {
		return
	}
	if a.App == "" || d.skipReason(a) != "" {
		d.lastReal.Store(nil)
		return
	}
	d.lastReal.Store(&Activity{App: a.App, Title: a.Title})
}

// noteUntold keeps which browser June cannot tell the private windows of: one that says so, or one that stays notYet, with no poll in between that could tell, for as long as sightTrouble has to last before the owner is told.
func (d *Daemon) noteUntold(a Activity) {
	switch app := d.untold.Load(); {
	case strings.HasSuffix(a.Title, cannotTell):
		d.untold.Store(&a.App)
	case strings.HasSuffix(a.Title, notYet) && browserProduct(a.App) != "":
		if d.unsureApp != a.App {
			d.unsureApp, d.unsurePolls = a.App, 0
		}
		if d.unsurePolls++; time.Duration(d.unsurePolls)*d.interval >= sightChecksBeforeTelling*sightCheckEvery {
			d.untold.Store(&a.App)
		}
	default:
		if app != nil && *app == a.App {
			d.untold.Store(nil)
		}
		if d.unsureApp == a.App {
			d.unsurePolls = 0
		}
	}
}

// windowInFrontWait bounds each of the two reads WindowInFront makes, which a question waits for.
const windowInFrontWait = 300 * time.Millisecond

// WindowInFront names the window the user is in right now, passing over June's own and the Windows shell. Input: a context. Output: its app and title, with no text but whether OCR read what was last seen in it, and false when observation is paused, the screen is locked, a blocked application is in front, or nothing can tell. Where the window behind June cannot be read live, it is the one the tick loop last polled, which the loop forgets as soon as it cannot see.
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
	pictured := d.lastPictured.Load()
	return Activity{App: a.App, Title: a.Title, FromPicture: pictured != nil && *pictured == ocrWindow{a.App, a.Title}}, true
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
			pauses := d.pauseChanges.Load()
			app, title, text, ok := d.meeting()
			if d.pausedSince(pauses) {
				continue
			}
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

// CanOCR reports whether this machine has the local OCR program the capture falls back on, which takes screenshots of its own.
func (d *Daemon) CanOCR() bool { return d.ocr != nil }

var pixelSeed = maphash.MakeSeed()

// screenRead is what one accessibility read of the focused window returned: its text, and the address of the web page it shows when it shows one.
type screenRead struct {
	text string
	url  string
}

type captureOut struct {
	text string
	// url is the address of the page in the focused window, or "" when it shows none.
	url string
	// fromPicture is whether OCR read the text.
	fromPicture bool
}

func applyCapture(ev *Activity, out captureOut) {
	ev.ScreenText = out.text
	ev.FromPicture = out.fromPicture
	ev.URL = out.url
}

// tieredCapture reads what the window in front shows: its accessibility text, or, when that is too thin to describe it, the text OCR on this machine finds in its picture. The picture is dropped once it is read.
// Returns empty text when content is unchanged since the last capture, so callers never re-emit the same screen. OCR runs as ocrBudget allows. A window neither could read is stored without text: its title is never passed off as its content.
// lastA11yText and lastOCRText are what each of the two last found, kept apart so that one is never taken for a change of the other.
func (d *Daemon) tieredCapture(ctx context.Context, act Activity, lastA11yText, lastOCRText *string) captureOut {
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
	// A toolkit that publishes no more than its title bar has told nothing about the window, and the title is stored anyway.
	if onlyTitle(text, act.Title) {
		text = ""
	}
	now := time.Now()
	// A try for OCR alone, between two ordinary reads, does not put off the next ordinary read.
	if !d.readDue() || now.Sub(d.lastCaptureAt()) >= recaptureInterval {
		d.lastCapture.Store(now.UnixNano())
	}
	d.readAgain.Store(0)
	// The text length before any diffing is what says whether the window publishes anything: an unchanged screen emits no text either, so the emitted episode cannot tell blind from unchanged.
	slog.Debug("read the focused window's text", "app", act.App, "runes", len([]rune(text)))

	// The address is attached to whatever the capture emits, including a capture whose text did not change, because the page can change without its text doing so.
	out := captureOut{text: diff(lastA11yText, text), url: page.url}
	window := ocrWindow{app: act.App, title: act.Title}
	// A window that now publishes its own text is no longer known by its picture.
	if last := d.lastPictured.Load(); last != nil && *last == window && len([]rune(text)) >= thinTextThreshold {
		d.lastPictured.Store(nil)
	}
	if d.ocr == nil || len([]rune(text)) >= thinTextThreshold || !isRealWindow(act) || d.inCall != nil && d.inCall() {
		return out
	}
	mediaCtx, cancelMedia := context.WithTimeout(ctx, d.bounds.media)
	defer cancelMedia()
	if withBudget(mediaCtx, func() bool { return d.media(mediaCtx, act) }) {
		return out
	}
	if wait := d.ocrBudget.wait(window, now); wait > 0 {
		if !d.ocrBudget.known(window, now) {
			d.readAgain.Store(now.Add(wait).UnixNano())
		}
		return out
	}

	shotCtx, cancelShot := context.WithTimeout(ctx, d.bounds.screenshot)
	defer cancelShot()
	grab := withBudget(shotCtx, func() shot {
		pic, err := d.screenshot(shotCtx, act.App)
		return shot{windowShot: pic, err: err}
	})
	if grab.err != nil || len(grab.png) == 0 {
		slog.Debug("took no picture of the window", "app", act.App, "error", grab.err)
		return out
	}
	if d.ocrBudget.known(window, now) && grab.sum == d.ocrBudget.reads[window].sum {
		d.ocrBudget.read(window, now, grab.sum)
		return captureOut{url: page.url}
	}
	ocrCtx, cancelOCR := context.WithTimeout(ctx, d.bounds.ocr)
	defer cancelOCR()
	started := time.Now()
	seen := withBudget(ocrCtx, func() string { return d.ocr(ocrCtx, grab.png) })
	d.ocrBudget.ran(window, now, grab.sum)
	slog.Debug("read the screenshot by OCR", "app", act.App, "runes", len([]rune(seen)), "elapsed", time.Since(started))
	// The little a window publishes is better evidence than a picture that gave less.
	if len([]rune(seen)) > len([]rune(text)) {
		out.text, out.fromPicture = diff(lastOCRText, seen), true
		d.lastPictured.Store(&window)
	}
	return out
}

// windowsShell is the application the Windows tracker files every surface of the shell under: the desktop, a taskbar, Start, search, the notification and quick-settings panes, the task switcher (see winShell). None of them is something the user is doing, so skipReason passes over it the way it does an unidentified window, leaving the pending activity alone. It is a name of its own rather than Unknown because it is still a definite answer: a capture in flight while Start or search is in front read that surface and not the application it was started for, and movedOn drops it only for a poll that named a different application.
const windowsShell = "windows-shell"

// IsShell reports whether app is windowsShell, the name every surface of the Windows shell is read as. Input: an activity's app. Output: true for the shell, which /context must pass over exactly as skipReason does.
func IsShell(app string) bool { return app == windowsShell }

// nonWindowApps are the desktop/compositor/shell identifiers that mean no real app is focused. Without this gate OCR would read the wallpaper while the user is idle.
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

// isRealWindow reports whether the focused window is a real application (vs. the bare desktop / compositor shell).
func isRealWindow(act Activity) bool {
	app := strings.ToLower(strings.TrimSpace(act.App))
	_, isShell := nonWindowApps[app]
	return !isShell
}

// diff returns text only when it differs from *last, updating *last in place.
func diff(last *string, text string) string {
	if text == "" || text == *last {
		return ""
	}
	*last = text
	return text
}

// frontOCRWait bounds the reading of one picture in FrontShows.
const frontOCRWait = 10 * time.Second

// FrontShows reports whether has holds for what the window in front shows now: for its own text, or else for what OCR reads in its picture. Nothing of it is kept. It is false when WindowInFront names no window, in a call, and when the owner paused or left the window meanwhile. blind is true when the picture or its reading took too long, so nobody can tell. A picture that is refused does not count, since a blocked window can stay open for hours.
func (d *Daemon) FrontShows(ctx context.Context, has func(text string) bool) (shown, blind bool) {
	pauses := d.pauseChanges.Load()
	act, ok := d.WindowInFront(ctx)
	if !ok || d.inCall != nil && d.inCall() {
		return false, false
	}
	textCtx, cancel := context.WithTimeout(ctx, d.bounds.text)
	defer cancel()
	found := has(withBudget(textCtx, func() string {
		r, err := d.text()
		if err != nil {
			return ""
		}
		return r.text
	}))
	// A window can publish its menus and draw the rest, so any that did not hold it is pictured.
	if !found && d.ocr != nil && isRealWindow(act) {
		shotCtx, cancel := context.WithTimeout(ctx, d.bounds.screenshot)
		defer cancel()
		pic := withBudget(shotCtx, func() windowShot { p, _ := d.screenshot(shotCtx, act.App); return p })
		blind = shotCtx.Err() != nil
		if len(pic.png) > 0 {
			ocrCtx, cancel := context.WithTimeout(ctx, frontOCRWait)
			defer cancel()
			found = has(withBudget(ocrCtx, func() string { return d.ocr(ocrCtx, pic.png) }))
			blind = !found && ocrCtx.Err() != nil
		}
	}
	now, ok := d.WindowInFront(ctx)
	same := ok && now.App == act.App && !d.pausedSince(pauses)
	return found && same, blind && same
}
