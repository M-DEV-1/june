package tracker

import (
	"context"
	"errors"
	"testing"
	"time"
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

// FrontShows looks in the window's own text and then in its picture, and says no when June is paused, in a call or may not read the window, or when that becomes so while she reads.
func TestFrontShows(t *testing.T) {
	for name, c := range map[string]struct {
		app, text      string
		paused, inCall bool
		during         func(*Daemon)
		refused, slow  bool
		read, want     bool
		blind          bool
	}{
		"its own text":        {app: "Editor", text: "the words", read: true, want: true},
		"only in its picture": {app: "Editor", text: "File Edit View", read: true, want: true},
		"picture refused":     {app: "Editor", text: "File Edit View", refused: true, read: true},
		"picture too late":    {app: "Editor", text: "File Edit View", slow: true, read: true, blind: true},
		"paused":              {app: "Editor", text: "the words", paused: true},
		"in a call":           {app: "Editor", text: "the words", inCall: true},
		"blocked":             {app: "Vault", text: "the words"},
		"paused as she reads": {app: "Editor", text: "the words", during: (*Daemon).Pause, read: true},
		"left as she reads":   {app: "Editor", text: "the words", during: func(d *Daemon) { d.eye = fixedEye{&Activity{App: "Vault"}} }, read: true},
	} {
		read := false
		d := &Daemon{eye: fixedEye{&Activity{App: c.app}}, blocklist: []string{"vault"}, inCall: func() bool { return c.inCall }}
		d.bounds.text, d.bounds.screenshot = time.Second, time.Second
		d.paused.Store(c.paused)
		d.text = func() (screenRead, error) {
			read = true
			if c.during != nil {
				c.during(d)
			}
			return screenRead{text: c.text}, nil
		}
		if c.slow {
			d.bounds.screenshot = time.Millisecond
		}
		d.screenshot = func(ctx context.Context, _ string) (windowShot, error) {
			if c.refused {
				return windowShot{}, errors.New("no")
			}
			if c.slow {
				<-ctx.Done()
				return windowShot{}, ctx.Err()
			}
			return windowShot{png: []byte("p")}, nil
		}
		d.ocr = func(context.Context, []byte) string { return "the words" }
		if got, blind := d.FrontShows(t.Context(), func(text string) bool { return text == "the words" }); got != c.want || blind != c.blind || read != c.read {
			t.Errorf("%s: read %t, got %t, blind %t", name, read, got, blind)
		}
	}
}
