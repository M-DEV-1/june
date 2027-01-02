package tracker

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"
)

// tinyPNG is a real, decodable picture, so that it stands for a real screenshot.
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A window that publishes little or no text is read off the screenshot by the OCR program, but only then and only as often as ocrInterval allows: the picture is not taken for a window that has text, plays a video, or is behind a call being recorded, for the bare desktop, or when the machine has no OCR program, and a second capture inside the vision interval does not run it again. Pictures are kept only when a model saw them.
func TestTieredCapture_OCRFallback(t *testing.T) {
	shot := tinyPNG(t)
	longText := strings.Repeat("a line of text from the page ", 20)

	cases := []struct {
		name      string
		app       string
		a11y      string
		ocrText   string
		noOCR     bool
		wantText  string
		wantShots int
		wantOCR   int
		playing   bool
		inCall    bool
	}{
		{name: "blind window, no model", app: "Brave", ocrText: "text from pixels", wantText: "text from pixels", wantShots: 1, wantOCR: 1},
		{name: "window with text", app: "Brave", a11y: longText, ocrText: "text from pixels", wantText: longText},
		{name: "window with a little text", app: "Brave", a11y: "Save", ocrText: "text from pixels", wantText: "text from pixels", wantShots: 1, wantOCR: 1},
		{name: "a picture that gives less than the window", app: "Brave", a11y: "Save the draft", ocrText: "Save", wantText: "Save the draft", wantShots: 1, wantOCR: 1},
		{name: "a video playing in the window", app: "Brave", a11y: "Pause", ocrText: "text from pixels", playing: true, wantText: "Pause"},
		{name: "a call being recorded", app: "Brave", ocrText: "text from pixels", inCall: true},
		{name: "bare desktop", app: "gnome-shell", ocrText: "wallpaper caption"},
		{name: "no OCR program", app: "Brave", noOCR: true},
		{name: "OCR finds nothing", app: "Brave", wantShots: 1, wantOCR: 1},
		{name: "window that publishes only its title bar", app: "Editor", a11y: "a page\ntitle", ocrText: "text from pixels", wantText: "text from pixels", wantShots: 1, wantOCR: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewDaemon(nil, time.Second, time.Second, nil, nil)
			var shots, reads int
			d.text = func() (screenRead, error) { return screenRead{text: c.a11y}, nil }
			d.media = func(context.Context, Activity) bool { return c.playing }
			d.SetInCall(func() bool { return c.inCall })
			d.screenshot = func(context.Context, string) (windowShot, error) {
				shots++
				return windowShot{png: shot, sum: 1}, nil
			}
			d.ocr = func(context.Context, []byte) string { reads++; return c.ocrText }
			if c.noOCR {
				d.ocr = nil
			}

			var lastA11y, lastOCR string
			act := Activity{App: c.app, Title: "a page title"}
			out := d.tieredCapture(context.Background(), act, &lastA11y, &lastOCR)

			if out.text != c.wantText {
				t.Errorf("text = %q, want %q", out.text, c.wantText)
			}
			if want := c.wantText != "" && c.wantText == c.ocrText; out.fromPicture != want {
				t.Errorf("marked as read off a picture = %v, want %v", out.fromPicture, want)
			}
			if shots != c.wantShots || reads != c.wantOCR {
				t.Errorf("screenshots = %d, OCR runs = %d, want %d and %d", shots, reads, c.wantShots, c.wantOCR)
			}

			// Once the window publishes its own text it is no longer known by its picture.
			if (d.lastPictured.Load() != nil) != out.fromPicture {
				t.Errorf("the window is known by its picture = %v, want %v", d.lastPictured.Load() != nil, out.fromPicture)
			}
			full, seen := d.text, lastA11y
			d.text = func() (screenRead, error) { return screenRead{text: longText}, nil }
			if d.tieredCapture(context.Background(), act, &seen, &lastOCR); d.lastPictured.Load() != nil {
				t.Error("a window with its own text is still known by its picture")
			}
			d.text = full

			// A second capture straight after is inside the OCR interval, so the screen is not read again.
			d.tieredCapture(context.Background(), act, &lastA11y, &lastOCR)
			if shots != c.wantShots || reads != c.wantOCR {
				t.Errorf("after a second capture: screenshots = %d, OCR runs = %d, want %d and %d", shots, reads, c.wantShots, c.wantOCR)
			}
		})
	}
}

// An OCR run that never returns costs the capture its bound and no more, like every other call out of the capture path.
func TestTieredCapture_ReturnsWhenOCRNeverAnswers(t *testing.T) {
	forever := make(chan struct{})
	defer close(forever)

	d := NewDaemon(nil, time.Second, time.Second, nil, nil)
	d.bounds.ocr = 20 * time.Millisecond
	d.text = func() (screenRead, error) { return screenRead{}, nil }
	d.media = func(context.Context, Activity) bool { return false }
	d.screenshot = func(context.Context, string) (windowShot, error) {
		return windowShot{png: []byte("png"), sum: 1}, nil
	}
	d.ocr = func(context.Context, []byte) string { <-forever; return "" }

	var lastA11y, lastOCR string
	done := make(chan captureOut, 1)
	go func() {
		done <- d.tieredCapture(context.Background(), Activity{App: "Brave", Title: "a page title"}, &lastA11y, &lastOCR)
	}()
	select {
	case out := <-done:
		if out.text != "" {
			t.Fatalf("text = %q, want none: nothing was read", out.text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the capture did not return after its OCR bound passed")
	}
}
