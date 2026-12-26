package tracker

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
)

const (
	// browserWait bounds one look at a browser's windows on the accessibility bus, and nameWait each program's part of it when its name has to be asked.
	browserWait = 300 * time.Millisecond
	nameWait    = 100 * time.Millisecond
	// A browser that is not on the bus is looked for again after absentFor, and one that did not answer after silentFor, which is less than the time between two polls.
	absentFor = 10 * time.Second
	silentFor = time.Second
)

// windowID is one window of one process. The process is part of it because a program that starts again is given the same window numbers.
type windowID struct {
	pid    uint32
	window any
}

// a11yReader is what a look needs of the accessibility bus. pid is answered by the bus itself and not by the program.
type a11yReader struct {
	children func(context.Context, aref) ([]aref, error)
	name     func(context.Context, aref) (string, error)
	pid      func(context.Context, string) (uint32, bool)
}

// titleLooks asks a Chromium browser which of its windows are private, and keeps each sure answer until the window's title changes.
type titleLooks struct {
	mu       sync.Mutex
	bus      func(context.Context) (reader a11yReader, connection any, ok bool)
	conn     any
	browsers map[uint32]aref
	answers  map[windowID]titleAnswer
	quiet    map[uint32]quietBrowser
}

type titleAnswer struct{ title, answer string }

// quietBrowser is why a browser gave no titles, and until when it is not asked again.
type quietBrowser struct {
	mark  string
	until time.Time
}

var privateLooks = titleLooks{bus: func(ctx context.Context) (a11yReader, any, bool) {
	w := withBudget(ctx, focus)
	if w == nil {
		return a11yReader{}, nil, false
	}
	return a11yReader{
		func(ctx context.Context, r aref) ([]aref, error) { return getChildren(ctx, w.conn, r) },
		func(ctx context.Context, r aref) (string, error) { return readName(ctx, w.conn, r) },
		func(ctx context.Context, name string) (uint32, bool) { return busPid(ctx, w.conn, name) },
	}, w.conn, true
}}

// title finds out whether a Chromium window is private when its title came from X or the compositor, which are given it without the mark. Input: the application, the window, that title and a way to read it again. Output: the browser's own title of a private window on the same page, the title as it was for an ordinary one, and the title with cannotTell or notYet after it when the bus does not say.
// An ordinary window with the same title as a private one is taken for private for as long as both are open, because nothing here tells them apart.
func (l *titleLooks) title(app string, id windowID, title string, reread func() string) string {
	if !chromiumApp.MatchString(app) {
		return title
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// A window never stops being private, so one known to be is not asked about again.
	if known, ok := l.answers[id]; ok && (known.title == title || chromiumMark.MatchString(known.answer)) {
		return known.answer
	}
	answer, final := l.ask(app, id.pid, title)
	// The page may have changed between the two reads, and the answer would then be another page's. The next poll asks again.
	if now := reread(); now != title {
		return now + notYet
	}
	if final {
		if l.answers == nil || len(l.answers) >= 100 {
			l.answers = map[windowID]titleAnswer{}
		}
		l.answers[id] = titleAnswer{title, answer}
	}
	return answer
}

// ask looks for the page of title among the browser's windows. Output: what title returns, and whether that is sure, which it is not while private and ordinary windows both fit.
func (l *titleLooks) ask(app string, pid uint32, title string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), browserWait)
	defer cancel()
	bus, conn, ok := l.bus(ctx)
	if !ok {
		return title + notYet, false
	}
	if l.conn != conn {
		l.conn, l.browsers, l.quiet = conn, map[uint32]aref{}, map[uint32]quietBrowser{}
	}
	if q := l.quiet[pid]; time.Now().Before(q.until) {
		return title + q.mark, false
	}
	names, mark := l.windowNames(ctx, bus, app, pid)
	if mark != "" {
		wait := silentFor
		if mark == cannotTell {
			wait = absentFor
		}
		l.quiet[pid] = quietBrowser{mark, time.Now().Add(wait)}
		return title + mark, false
	}
	best, answer := noMatch, title+notYet
	private, ordinary := false, false
	for _, name := range names {
		match, marked := matchTitle(title, name), chromiumMark.MatchString(name)
		if match == noMatch {
			continue
		}
		private, ordinary = private || marked, ordinary || !marked
		if marked && match >= best {
			answer = name
		} else if match > best {
			answer = title
		}
		best = max(best, match)
	}
	return answer, best == sameTitle && private != ordinary
}

// windowNames reads the titles of a browser's windows. Output: the titles, or why there are none: cannotTell when the bus says the browser is not on it, notYet when something did not answer.
func (l *titleLooks) windowNames(ctx context.Context, bus a11yReader, app string, pid uint32) ([]string, string) {
	browser, ok := l.browsers[pid]
	if !ok {
		var err error
		if browser, err = findBrowser(ctx, bus, app, pid); err != nil {
			return nil, notYet
		}
		if browser.Name == "" {
			return nil, cannotTell
		}
		l.browsers[pid] = browser
	}
	windows, err := bus.children(ctx, browser)
	if err != nil {
		delete(l.browsers, pid)
		return nil, notYet
	}
	var names []string
	for _, win := range windows {
		name, err := bus.name(ctx, win)
		if err != nil {
			return nil, notYet
		}
		names = append(names, name)
	}
	return names, ""
}

// processNames reports whether a process was started as the given browser. A browser in a sandbox gives its windows a process number that means another process out here.
var processNames = func(pid uint32, product string) bool {
	line, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return strings.Contains(strings.ToLower(string(line)), product)
}

// findBrowser finds the browser of a window on the accessibility bus by its process, and by its name only when the process number is of no use. Output: the zero aref when the bus answered and the browser is not there, or an error when something did not answer.
func findBrowser(ctx context.Context, bus a11yReader, app string, pid uint32) (aref, error) {
	apps, err := bus.children(ctx, registryRoot)
	if err != nil {
		return aref{}, err
	}
	for _, a := range apps {
		if owner, ok := bus.pid(ctx, a.Name); ok && owner == pid {
			return a, nil
		}
	}
	if ctx.Err() != nil || processNames(pid, browserProduct(app)) {
		return aref{}, ctx.Err()
	}
	for _, a := range apps {
		nameCtx, cancel := context.WithTimeout(ctx, nameWait)
		name, nameErr := bus.name(nameCtx, a)
		cancel()
		if nameErr != nil {
			err = nameErr
		} else if browserProduct(name) == browserProduct(app) {
			return a, nil
		}
	}
	return aref{}, err
}

// How well a window's title on the bus fits one from X.
const (
	noMatch = iota
	// samePage is the same page and browser with words between them: the browser's on the tab, such as that it plays sound, or more of another page's title.
	samePage
	// sameTitle is the whole title, with nothing after it but the browser's mark or a profile's name.
	sameTitle
)

// matchTitle compares a Chromium window's title from X with one on the bus.
func matchTitle(title, accessible string) int {
	const dashes, wrapping = "-–—:", " \u00a0\u200e\u200f\u202a\u202b„“”\""
	after := func(start string) (string, bool) {
		rest, ok := strings.CutPrefix(strings.TrimLeft(accessible, wrapping), strings.Trim(start, wrapping))
		return strings.TrimLeft(rest, wrapping), ok
	}
	rest, ok := after(title)
	if ok && rest == "" {
		return sameTitle
	}
	cut := max(0, strings.LastIndexAny(title, dashes))
	// A title that does not end in the browser's name, such as an installed web app's, is given nothing more.
	if browserProduct(title[cut:]) == "" {
		return noMatch
	}
	if ok && strings.IndexAny(rest, dashes+"(（") == 0 {
		return sameTitle
	}
	if rest, ok = after(title[:cut]); ok && strings.IndexAny(rest, dashes) == 0 {
		return samePage
	}
	return noMatch
}

// unframed names the application and title of an X11 window on Wayland, which the accessibility bus gives as x11Frames, by asking X. Input: the application and title from the bus. Output: the same for any other window, and a title June may not read when X does not say whose window it is.
func unframed(app, title string) (string, string) {
	if app != x11Frames || IsJuneWindow(app, title) {
		return app, title
	}
	w, err := withX(xTimeout, func(conn *xgb.Conn) (deskWindow, error) { return xFront(conn, false) })
	if err != nil || w.app == "" {
		return app, title + notYet
	}
	return w.app, w.name
}
