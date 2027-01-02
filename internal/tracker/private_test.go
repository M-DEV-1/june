package tracker

import (
	"image"
	"testing"
)

// The titles are the ones Chrome, Brave and Firefox gave on a test page, and what their translations make of them.
func TestIsPrivateWindow(t *testing.T) {
	const chrome, brave, firefox = "Google Chrome", "Brave Browser", "Firefox"
	for _, c := range []struct {
		app, title string
		want       bool
	}{
		{chrome, "Test page - Google Chrome (Incognito)", true},
		{chrome, "Test page - Google Chrome (anonym)", true},
		{chrome, "Test page - Google Chrome（无痕）", true},
		{chrome, "„Test page– „Google Chrome““ (Inkognito)", true},
		{chrome, "Test page - Chrome (시크릿 모드)", true},
		{brave, "Test page - Brave (Private)", true},
		{brave, "Test page: Brave (Приватно)", true},
		{"LibreWolf", "Test page — LibreWolf Private Browsing", true},
		{"brave_brave", "Test page - Brave (Private)", true},
		{firefox, "Test page — Mozilla Firefox Private Browsing", true},
		{firefox, "Mozilla Firefox Privater Modus", true},
		{firefox, "Test page — Navigation privée de Mozilla Firefox", true},
		{firefox, "Test page — Mozilla Firefox — tryb prywatny", true},
		{firefox, "Test page — Mozilla Firefox-privénavigatie", true},

		{chrome, "Test page - Google Chrome", false},
		{chrome, "Test page (Incognito) - Google Chrome", false},
		{chrome, "Test page - Google Chrome - Work (new)", false},
		{chrome, "Inbox (3)", false},
		{brave, "Test page - Brave", false},
		{firefox, "Test page — Mozilla Firefox", false},
		{firefox, "Mozilla Firefox", false},
		{firefox, "About Firefox Private Browsing — Mozilla Firefox", false},
		{firefox, "Test page — Work — Firefox Developer Edition", false},
		{firefox, "Picture-in-Picture", false},
		{"LibreWolf", "Test page — LibreWolf", false},
		{x11Frames, "Firefox notes", false},
		{"hedgewars", "Hedgewars - Edge (demo)", false},
		{"Knowledge", "Notes: Edge (draft)", false},
		{"Alacritty", "notes - Google Chrome (Incognito)", false},
		{"Code", "notes — Mozilla Firefox Private Browsing", false},
	} {
		if got := IsPrivateWindow(c.app, c.title); got != c.want {
			t.Errorf("IsPrivateWindow(%q, %q) = %v", c.app, c.title, got)
		}
	}
}

func TestPrivateWindowIsLeftAloneByEveryReader(t *testing.T) {
	const app, plain, private = "Google-chrome", "Test page - Google Chrome", "Test page - Google Chrome (Incognito)"
	d := NewDaemon(nil, 0, 0, nil, nil)
	up := accessibilityUp
	accessibilityUp = nil
	defer func() { accessibilityUp = up }()
	d.noteWindow(Activity{App: app, Title: private})
	if d.skipReason(Activity{App: app, Title: private}) == "" || d.lastReal.Load() != nil {
		t.Error("the private window was taken for the user's activity")
	}
	if !d.movedOn(Activity{App: app, Title: plain}) {
		t.Error("text read while a private window of the same browser came to the front was kept")
	}
	d.noteWindow(Activity{App: app, Title: plain + cannotTell})
	if d.skipReason(*d.lastSeen.Load()) == "" || d.sightTrouble() == "" {
		t.Error("a window that may be private was taken for the user's activity, or the owner was not told")
	}
	d.noteWindow(Activity{App: "Code", Title: "notes"})
	if d.sightTrouble() == "" {
		t.Error("the trouble was forgotten when another application came to the front")
	}
	d.noteWindow(Activity{App: app, Title: plain})
	if got := d.sightTrouble(); got != "" {
		t.Errorf("the browser answers again, and the owner is still told %q", got)
	}
	for range int(sightChecksBeforeTelling*sightCheckEvery/d.interval) - 1 {
		d.noteWindow(Activity{App: app, Title: plain + notYet})
		d.noteWindow(Activity{App: "Code", Title: "notes"})
	}
	if got := d.sightTrouble(); got != "" {
		t.Errorf("told too early: %q", got)
	}
	d.noteWindow(Activity{App: app, Title: plain + notYet})
	if d.sightTrouble() == "" {
		t.Error("a browser that never could be told from a private one was left out without a word")
	}
	window := deskWindow{id: 1, app: app, name: private, rect: image.Rect(0, 0, 500, 500)}
	under := deskWindow{id: 2, app: "Code", name: "notes", rect: image.Rect(100, 100, 900, 900)}
	dialog := withParent(deskWindow{id: 3, app: app, name: "Save file", rect: image.Rect(0, 0, 300, 300), parent: 1}, window)
	for name, front := range map[string]deskWindow{"in front": window, "over the window in front": under, "under its own dialog": dialog} {
		if _, _, err := mayPicture(front, []deskWindow{window, under}); err == nil {
			t.Errorf("a private window %s was pictured", name)
		}
	}
}
