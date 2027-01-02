package tracker

import (
	"context"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
)

// fakeWindows stands these windows, the top one first, on two made-up screens side by side.
func fakeWindows(t *testing.T, all ...deskWindow) {
	t.Helper()
	fakeDesk(t, deskWindow{}, nil, false)
	oldList, oldScreens, oldLocked := deskWindows, screens, sessionLocked
	t.Cleanup(func() { deskWindows, screens, sessionLocked = oldList, oldScreens, oldLocked; SetBlocklist(nil) })
	SetBlocklist([]string{"vault"})
	sessionLocked = func() bool { return false }
	deskWindows = func(context.Context) ([]deskWindow, error) { return all, nil }
	screens = func() []image.Rectangle {
		return []image.Rectangle{image.Rect(0, 0, 300, 500), image.Rect(300, 0, 600, 500)}
	}
}

// A window June may not look at is never listed, read or pictured, and neither is a window it lies over.
func TestOpenWindows_LeavesOutWhatIsOffLimits(t *testing.T) {
	page := deskWindow{id: 1, app: "Brave-browser", name: "Page - Brave", rect: image.Rect(300, 0, 600, 500)}
	for name, off := range map[string]deskWindow{
		"private":       {id: 2, app: "Brave-browser", name: "Secret - Brave (Incognito)"},
		"may be one":    {id: 2, app: "Brave-browser", name: "Secret - Brave" + notYet},
		"blocked":       {id: 2, app: "Vault", name: "Secret"},
		"private, also": {id: 2, app: "firefox", name: "Secret — Mozilla Firefox Private Browsing"},
	} {
		for _, c := range []struct {
			where  string
			rect   image.Rectangle
			below  bool
			hidden bool
			seen   bool
		}{
			{"over a corner", image.Rect(550, 450, 700, 600), false, false, false},
			{"over all of it", page.rect, false, false, false},
			{"on the other screen", image.Rect(0, 0, 300, 500), false, false, true},
			{"below it", page.rect, true, false, true},
			{"minimised", page.rect, false, true, true},
		} {
			off.rect, off.hidden = c.rect, c.hidden
			all := []deskWindow{off, page}
			if c.below {
				all = []deskWindow{page, off}
			}
			fakeWindows(t, all...)
			got, err := OpenWindows(context.Background())
			if err != nil || len(got) != 1 || got[0].ID != 1 || got[0].Screen != 2 {
				t.Errorf("%s window %s: listed %+v, %v; want only the page, on screen 2", name, c.where, got, err)
			}
			if _, err := CaptureWindow(context.Background(), OpenWindow{ID: 1}); (err == nil) != c.seen {
				t.Errorf("%s window %s: picture of the page: %v", name, c.where, err)
			} else if err != nil && strings.Contains(err.Error(), off.app) {
				t.Errorf("the refusal names it: %v", err)
			}
			if _, err := CaptureWindow(context.Background(), OpenWindow{ID: 2}); err == nil {
				t.Errorf("a %s window was pictured", name)
			}
			if _, _, _, err := ObserveWindow(context.Background(), OpenWindow{ID: 2, App: off.app, Title: off.name}); err != errWindowGone {
				t.Errorf("a %s window was read: %v", name, err)
			}
		}
	}
}

// June's own windows and ordinary ones are listed with how much of them shows, and only one with nothing showing cannot be pictured.
func TestOpenWindows_SaysWhatShows(t *testing.T) {
	r := image.Rect(300, 0, 500, 400)
	page := deskWindow{id: 1, app: "Browser", name: "Page", rect: r}
	over := func(app string, x0, y0, x1, y1 int) deskWindow {
		return deskWindow{id: 2, app: app, name: "Over", rect: image.Rect(x0, y0, x1, y1)}
	}
	for name, c := range map[string]struct {
		all  []deskWindow
		seen float64
	}{
		"alone":             {[]deskWindow{page}, 1},
		"half covered":      {[]deskWindow{over("Terminal", 0, 0, 400, 500), page}, 0.5},
		"a hole in it":      {[]deskWindow{over("Terminal", 350, 100, 450, 300), page}, 0.75},
		"covered by two":    {[]deskWindow{over("Terminal", 300, 0, 400, 400), over("Editor", 400, 0, 500, 400), page}, 0},
		"under the drawing": {[]deskWindow{{id: 2, app: "June", name: "June", rect: image.Rect(0, 0, 600, 500), overlay: true}, page}, 1},
		"not told":          {[]deskWindow{{id: 1, app: "Browser", name: "Page", rect: r, unsure: true}}, 0},
		"under June's page": {[]deskWindow{over("june", 300, 0, 500, 300), page}, 0.25},
		"off every screen":  {[]deskWindow{{id: 1, app: "Browser", name: "Page", rect: r.Add(image.Pt(200, 0))}}, 0.5},
		"over both screens": {[]deskWindow{{id: 1, app: "Browser", name: "Page", rect: r.Sub(image.Pt(100, 0))}}, 1},
		"above the others":  {[]deskWindow{page, over("Terminal", 0, 0, 600, 500)}, 1},
		"minimised":         {[]deskWindow{{id: 1, app: "Browser", name: "Page", rect: r, hidden: true}}, 0},
		"under a minimised": {[]deskWindow{{id: 2, app: "Editor", name: "x", rect: r, hidden: true}, page}, 1},
	} {
		fakeWindows(t, c.all...)
		got, err := OpenWindows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(got, func(w OpenWindow) bool { return w.ID == 1 })
		if i < 0 || math.Abs(got[i].Seen-c.seen) > 1e-9 {
			t.Errorf("%s: %+v, want %v of the page showing", name, got, c.seen)
		}
		if slices.ContainsFunc(got, func(w OpenWindow) bool { return w.App == "june" }) {
			t.Errorf("%s: June's own window is listed", name)
		}
		at := c.all[slices.IndexFunc(c.all, func(w deskWindow) bool { return w.id == 1 })].rect.Min
		shot, err := CaptureWindow(context.Background(), OpenWindow{ID: 1})
		if (err == nil) != (c.seen > 0) {
			t.Errorf("%s: picture: %v", name, err)
		}
		if x, y := shot.ToScreen(0, 0); err == nil && (x != at.X || y != at.Y) {
			t.Errorf("%s: the picture starts at %d,%d, want %v", name, x, y, at)
		}
	}
}

// A private window that comes over the page while the picture is taken is only on the second list, and the picture is dropped. The first list is the one the page came with, so one picture reads one more.
func TestCaptureWindow_ReadsTheDeskAgainAfterThePicture(t *testing.T) {
	page := deskWindow{id: 1, app: "Browser", name: "Page", rect: image.Rect(0, 0, 300, 300)}
	private := deskWindow{id: 2, app: "firefox", name: "Secret — Mozilla Firefox Private Browsing", rect: image.Rect(200, 200, 400, 400)}
	for _, comes := range []bool{false, true} {
		fakeWindows(t, page)
		open, err := OpenWindows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		reads := 0
		deskWindows = func(context.Context) ([]deskWindow, error) {
			reads++
			if comes {
				return []deskWindow{private, page}, nil
			}
			return []deskWindow{page}, nil
		}
		if _, err := CaptureWindow(context.Background(), open[0]); (err != nil) != comes || reads != 1 {
			t.Errorf("private window comes %v: %v after %d reads, want one", comes, err, reads)
		}
	}
}

// Nothing is read while the screen is locked, even from a window listed before it was.
func TestObserveWindow_NotWhileLocked(t *testing.T) {
	fakeWindows(t, deskWindow{id: 1, app: "Browser", name: "Page", rect: image.Rect(0, 0, 300, 300)})
	open, err := OpenWindows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sessionLocked = func() bool { return true }
	if _, _, _, err := ObserveWindow(context.Background(), open[0]); err != errLocked {
		t.Errorf("ObserveWindow while locked: %v, want %v", err, errLocked)
	}
}
