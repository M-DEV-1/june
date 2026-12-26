package tracker

import (
	"context"
	"errors"
	"testing"
)

type fixedEye struct{ a *Activity }

func (e fixedEye) GetActiveWindow() (*Activity, error) {
	if e.a == nil {
		return nil, errors.New("cannot see")
	}
	return e.a, nil
}

// TestWindowInFront covers which window is "now" for each window in front, with and without a live read of the one behind June.
func TestWindowInFront(t *testing.T) {
	june, editor, vault := &Activity{App: "june", Title: "June"}, &Activity{App: "Editor", Title: "main"}, &Activity{App: "Vault", Title: "keys"}
	shell, none := &Activity{App: windowsShell, Title: "Unknown"}, Normalize("", "")
	cases := []struct {
		name         string
		polled, live *Activity
		behind       *Activity
		paused       bool
		want         string
	}{
		{name: "the live window wins", polled: editor, live: &Activity{App: "Browser"}, want: "Browser"},
		{name: "behind June, live", polled: editor, live: june, behind: &Activity{App: "Browser"}, want: "Browser"},
		{name: "a blocked window behind June, newer than the last poll", polled: editor, live: june, behind: vault},
		{name: "behind June, from the last poll", polled: editor, live: june, want: "Editor"},
		{name: "behind the shell, from the last poll", polled: editor, live: shell, want: "Editor"},
		{name: "the last poll saw a blocked window", polled: vault, live: june},
		{name: "the last poll failed", polled: &Activity{}, live: june},
		{name: "a blocked window in front", polled: editor, live: vault},
		{name: "no window in front", polled: editor, live: none},
		{name: "paused", polled: editor, live: editor, paused: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &Daemon{eye: fixedEye{c.live}, blocklist: []string{"vault"}}
			if c.behind != nil {
				d.behindJune = fixedEye{c.behind}.GetActiveWindow
			}
			d.noteWindow(*editor)
			d.noteWindow(*c.polled)
			d.paused.Store(c.paused)
			d.lastPictured.Store(&ocrWindow{app: c.want})
			if got, ok := d.WindowInFront(context.Background()); got.FromPicture != (ok && got.Title == "") {
				t.Errorf("WindowInFront says OCR read %+v = %v", got, got.FromPicture)
			}
			if got, _ := d.WindowInFront(context.Background()); got.App != c.want {
				t.Errorf("WindowInFront = %q, want %q", got.App, c.want)
			}
		})
	}
}

// TestPaused_NoLookAndNoListing checks that a paused June neither pictures nor lists the screen, and says she is paused.
func TestPaused_NoLookAndNoListing(t *testing.T) {
	d := NewDaemon(nil, 0, 0, nil, nil)
	t.Cleanup(func() { watching.Store(nil) })
	d.Pause()
	if _, err := CaptureFront(context.Background()); !errors.Is(err, ErrPaused) {
		t.Errorf("CaptureFront while paused = %v, want %v", err, ErrPaused)
	}
	if _, _, _, err := Observe(context.Background()); !errors.Is(err, ErrPaused) {
		t.Errorf("Observe while paused = %v, want %v", err, ErrPaused)
	}
}
