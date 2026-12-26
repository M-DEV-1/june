package tracker

import (
	"errors"
	"fmt"
	"regexp"
)

var (
	chromiumApp = regexp.MustCompile(`(?i)chrom|brave|edge|vivaldi`)
	// chromiumMark matches a title that ends in the browser's name and then a mode in brackets, which is how Chromium names a private or guest window to accessibility. The word in the brackets is translated and is not looked at. A profile's name comes after a dash, so it never matches.
	chromiumMark = regexp.MustCompile(`(?i)(^|[-–—:])[^-–—:()（）]*\b(chrome|chromium|brave|edge|vivaldi)\b[^-–—:()（）]*[(（][^()（）]+[)）]\p{Cf}*$`)

	firefoxApp = regexp.MustCompile(`(?i)firefox`)
	// firefoxPlain matches how every ordinary Firefox window's title ends, in any language. firefoxNamed matches a title whose last part names Firefox at all: a private window's has translated words before or after the name.
	firefoxPlain = regexp.MustCompile(`(^| — )(Mozilla )?Firefox( ESR| Beta| Developer Edition| Nightly)?$`)
	firefoxNamed = regexp.MustCompile(`(^| — )[^—]*Firefox[^—]*( — [^—]*)?$`)
)

// x11Frames is the GNOME process that draws the frame of an X11 window on Wayland, and is named on the accessibility bus in place of the window's own application.
const x11Frames = "mutter-x11-frames"

// IsPrivateWindow reports whether a window is a private browser window, which June never reads. Input: the application, and its title as accessibility gives it, since a Chromium window's own title does not tell (see accessibleTitle).
func IsPrivateWindow(app, title string) bool {
	frame := app == x11Frames
	return (frame || chromiumApp.MatchString(app)) && chromiumMark.MatchString(title) ||
		(frame || firefoxApp.MatchString(app)) && firefoxNamed.MatchString(title) && !firefoxPlain.MatchString(title)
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
	case IsPrivateWindow(app, title):
		return errors.New("a private browser window is in front, and I don't read or picture those")
	}
	return nil
}
