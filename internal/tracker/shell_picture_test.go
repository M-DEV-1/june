//go:build linux

package tracker

import (
	"context"
	"image"
	"testing"

	"june/internal/window"
)

func TestShellPictureIsCheckedAgainstTheWindowItIsCutFrom(t *testing.T) {
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("SWAYSOCK", "")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	oldList, oldShell := deskWindows, shellWindows
	t.Cleanup(func() { deskWindows, shellWindows = oldList, oldShell; SetBlocklist(nil) })
	shellWindows = stubShell
	SetBlocklist([]string{"vault"})
	editor := deskWindow{id: 1, app: "editor", name: "notes", rect: image.Rect(0, 0, 800, 600), front: true}
	vault := deskWindow{id: 2, app: "vault", name: "keys", rect: image.Rect(100, 100, 500, 500)}
	june := deskWindow{id: 3, app: "june", name: "June", rect: image.Rect(0, 0, 300, 300), front: true}
	inFront := func(w deskWindow) deskWindow { w.front = true; return w }
	behind := func(w deskWindow) deskWindow { w.front = false; return w }
	for name, c := range map[string]struct {
		all     []deskWindow
		refused bool
	}{
		"allowed":           {[]deskWindow{editor, vault}, false},
		"blocked in front":  {[]deskWindow{inFront(vault), behind(editor)}, true},
		"blocked over it":   {[]deskWindow{vault, editor}, true},
		"June is passed by": {[]deskWindow{june, behind(editor)}, false},
	} {
		deskWindows = func(context.Context) ([]deskWindow, error) { return c.all, nil }
		app, rect, err := frontOnScreen(context.Background())
		if (err != nil) != c.refused || !c.refused && (app != "editor" || rect != editor.rect) {
			t.Errorf("%s: %q %v %v", name, app, rect, err)
		}
	}
}

func stubShell(context.Context) ([]window.Window, error) { return nil, nil }
