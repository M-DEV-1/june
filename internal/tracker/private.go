package tracker

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	chromiumApp = regexp.MustCompile(`(?i)(?:^|\PL)(chrome|chromium|brave|edge|msedge|vivaldi)(?:\PL|$)`)
	// chromiumMark matches a title that ends in the browser's name and then a mode in brackets, which is how Chromium names a private or guest window to accessibility. The word in the brackets is translated and is not looked at. A profile's name comes after a dash, so it never matches.
	chromiumMark = regexp.MustCompile(`(?i)(^|[-–—:])[^-–—:()（）]*\b(chrome|chromium|brave|edge|vivaldi)\b[^-–—:()（）]*[(（][^()（）]+[)）]\p{Cf}*$`)

	firefoxApp = regexp.MustCompile(`(?i)(?:^|\PL)(firefox|librewolf)(?:\PL|$)`)
	// firefoxPlain matches how every ordinary Firefox window's title ends, in any language. firefoxNamed matches a title whose last part names the browser at all: a private window's has translated words before or after the name.
	firefoxPlain = regexp.MustCompile(`(^| — )(Mozilla )?(Firefox|LibreWolf)( ESR| Beta| Developer Edition| Nightly)?$`)
	firefoxNamed = regexp.MustCompile(`(^| — )[^—]*(Firefox|LibreWolf)[^—]*( — [^—]*)?$`)
)

// x11Frames is the GNOME process that draws the frame of an X11 window on Wayland, and is named on the accessibility bus in place of the window's own application.
const x11Frames = "mutter-x11-frames"

// Both end the title of a window that may be private: cannotTell when its browser is not there to ask, which only starting it again changes, and notYet when something did not answer and the next poll asks again. The first character is invisible and no title ends this way.
const (
	cannotTell = "\u2063(?)"
	notYet     = "\u2063(…)"
)

// browserProduct is the word a Chromium browser is known by, such as "brave" for "Brave-browser", or "" for any other application.
func browserProduct(app string) string {
	if m := chromiumApp.FindStringSubmatch(app); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// untoldErr is the refusal of such a window, in the words the owner is told once (see sightTrouble).
func untoldErr(app string) error {
	name := app
	if p := browserProduct(app); p != "" {
		name = strings.ToUpper(p[:1]) + p[1:]
	}
	return fmt.Errorf("I can't tell which %[1]s windows are private, so I'm not looking at any of them. Close %[1]s completely and open it again, and I'll carry on by myself.", name) //nolint:staticcheck // shown to the owner as it is
}

// IsPrivateWindow reports whether a window is a private browser window, or may be one, which June never reads. Input: the application, and its title as accessibility gives it, since a Chromium window's own title does not tell (see titleLooks).
func IsPrivateWindow(app, title string) bool {
	return strings.HasSuffix(title, cannotTell) || strings.HasSuffix(title, notYet) || chromiumApp.MatchString(app) && chromiumMark.MatchString(title) ||
		firefoxApp.MatchString(app) && firefoxNamed.MatchString(title) && !firefoxPlain.MatchString(title)
}

// offLimits names what June may not look at in a window: the application when it is on the blocklist, or a private window. Output: "" when she may look.
func offLimits(app, title string) string {
	switch {
	case Blocklisted(app):
		return app
	case IsPrivateWindow(app, title):
		return "a private browser window"
	}
	return ""
}

// blockedErr is the refusal to read or picture a window that is off limits, nil for any other.
func blockedErr(app, title string) error {
	switch {
	case Blocklisted(app):
		return fmt.Errorf("%s is on this machine's blocklist, so its windows are not read or pictured", app)
	case strings.HasSuffix(title, cannotTell):
		return untoldErr(app)
	case strings.HasSuffix(title, notYet):
		return errors.New("I can't tell yet whether the window in front is private, so I didn't look at it")
	case IsPrivateWindow(app, title):
		return errors.New("a private browser window is in front, and I don't read or picture those")
	}
	return nil
}
