package tracker

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

// tinyPNG is a real, decodable picture, because a vision capture splits the screenshot into frames and a stand-in byte string would give none.
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A window that publishes no text is read off the screenshot by the OCR program, but only then and only as often as vision would be: the picture is not taken for a window that has text, for the bare desktop, or when the machine has no OCR program, and a second capture inside the vision interval does not run it again. Pictures are kept only when a model saw them.
func TestTieredCapture_OCRFallback(t *testing.T) {
	shot := tinyPNG(t)
	longText := strings.Repeat("a line of text from the page ", 20)
	seesNothing := func(context.Context, []byte) Sight { return Sight{} }
	seesSomething := func(context.Context, []byte) Sight { return Sight{UserActivity: "reading a manual"} }

	cases := []struct {
		name       string
		app        string
		a11y       string
		vision     func(context.Context, []byte) Sight
		ocrText    string
		noOCR      bool
		wantText   string
		wantShots  int
		wantOCR    int
		wantFrames bool
	}{
		{name: "blind window, no model", app: "Brave", ocrText: "text from pixels", wantText: "text from pixels", wantShots: 1, wantOCR: 1},
		{name: "window with text", app: "Brave", a11y: longText, ocrText: "text from pixels", wantText: longText},
		{name: "window with a little text", app: "Brave", a11y: "Save", ocrText: "text from pixels", wantText: "Save"},
		{name: "model reads the screen", app: "Brave", vision: seesSomething, ocrText: "text from pixels", wantText: "reading a manual", wantShots: 1, wantFrames: true},
		{name: "model reads nothing", app: "Brave", vision: seesNothing, ocrText: "text from pixels", wantText: "text from pixels", wantShots: 1, wantOCR: 1, wantFrames: true},
		{name: "bare desktop", app: "gnome-shell", ocrText: "wallpaper caption"},
		{name: "no OCR program", app: "Brave", noOCR: true},
		{name: "OCR finds nothing", app: "Brave", wantText: "a page title", wantShots: 1, wantOCR: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewDaemon(nil, time.Second, time.Second, nil, nil)
			var shots, reads int
			d.text = func() (screenRead, error) { return screenRead{text: c.a11y}, nil }
			d.media = func(context.Context) bool { return false }
			d.screenshot = func(context.Context) ([]byte, error) { shots++; return shot, nil }
			d.visionFn = c.vision
			d.ocr = func(context.Context, []byte) string { reads++; return c.ocrText }
			if c.noOCR {
				d.ocr = nil
			}

			var lastA11y, lastVision string
			var lastVisionTime time.Time
			act := Activity{App: c.app, Title: "a page title"}
			out := d.tieredCapture(context.Background(), act, &lastA11y, &lastVision, &lastVisionTime)

			if out.text != c.wantText {
				t.Errorf("text = %q, want %q", out.text, c.wantText)
			}
			if shots != c.wantShots || reads != c.wantOCR {
				t.Errorf("screenshots = %d, OCR runs = %d, want %d and %d", shots, reads, c.wantShots, c.wantOCR)
			}
			if got := len(out.frames) > 0; got != c.wantFrames {
				t.Errorf("stored a picture = %v, want %v", got, c.wantFrames)
			}

			// A second capture straight after is inside the vision interval, so the screen is not read again.
			d.tieredCapture(context.Background(), act, &lastA11y, &lastVision, &lastVisionTime)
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
	d.media = func(context.Context) bool { return false }
	d.screenshot = func(context.Context) ([]byte, error) { return []byte("png"), nil }
	d.visionFn = nil
	d.ocr = func(context.Context, []byte) string { <-forever; return "" }

	var lastA11y, lastVision string
	var lastVisionTime time.Time
	done := make(chan captureOut, 1)
	go func() {
		done <- d.tieredCapture(context.Background(), Activity{App: "Brave", Title: "a page title"}, &lastA11y, &lastVision, &lastVisionTime)
	}()
	select {
	case out := <-done:
		if out.text != "a page title" {
			t.Fatalf("text = %q, want the window title", out.text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the capture did not return after its OCR bound passed")
	}
}

// deskPNG is a made-up 1920x1080 screen of small text-like marks, with a clock area at the top that differs per tick.
func deskPNG(t testing.TB, tick int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for y := 60; y < 1060; y += 18 {
		for x := 20; x < 1880; x += 3 {
			if (x*7+y*13)%11 < 5 {
				for dy := range 9 {
					img.Set(x, y+dy, color.Black)
				}
			}
		}
	}
	for x := range 1 + tick%60 {
		img.Set(900+x, 10, color.Black)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestTieredCapture_OCRReadsOnlyAChangedFrontWindow checks that OCR gets the front window's pixels alone, is not run again while they stay the same, and never on another application's window.
func TestTieredCapture_OCRReadsOnlyAChangedFrontWindow(t *testing.T) {
	d := NewDaemon(nil, time.Second, time.Second, nil, nil)
	front, rect := "Terminal", image.Rect(0, 40, 800, 640)
	d.frontPixels = func(int) (string, image.Rectangle, bool) { return front, rect, true }
	d.text = func() (screenRead, error) { return screenRead{}, nil }
	d.media = func(context.Context) bool { return false }
	d.visionFn = nil
	tick := 0
	d.screenshot = func(context.Context) ([]byte, error) { tick++; return deskPNG(t, tick), nil }
	reads := 0
	d.ocr = func(_ context.Context, pic []byte) string {
		reads++
		if c, err := png.DecodeConfig(bytes.NewReader(pic)); err != nil || c.Width != 800 || c.Height != 600 {
			t.Errorf("OCR was given %dx%d (%v), want the window's 800x600", c.Width, c.Height, err)
		}
		return "text from pixels"
	}
	var lastA11y, lastVision string
	capture := func() captureOut {
		var limiter time.Time
		return d.tieredCapture(context.Background(), Activity{App: "Terminal", Title: "a page title"}, &lastA11y, &lastVision, &limiter)
	}
	if out := capture(); out.text != "text from pixels" || reads != 1 {
		t.Fatalf("first read: text %q after %d OCR runs", out.text, reads)
	}
	if capture(); reads != 1 {
		t.Errorf("OCR ran %d times on an unchanged window, want 1", reads)
	}
	rect = rect.Add(image.Pt(1, 0))
	if capture(); reads != 2 {
		t.Errorf("OCR ran %d times after the window's pixels changed, want 2", reads)
	}
	front = "Vault"
	if out := capture(); reads != 2 || out.text != "" {
		t.Errorf("another application's window was read: %q", out.text)
	}
}

// BenchmarkOCRPicture_Unchanged is what one reread of an unchanged 1920x1000 window costs before OCR would start.
func BenchmarkOCRPicture_Unchanged(b *testing.B) {
	shot := deskPNG(b, 1)
	d := &Daemon{frontPixels: func(int) (string, image.Rectangle, bool) {
		return "Terminal", image.Rect(0, 40, 1920, 1040), true
	}}
	_, d.lastRead, _ = d.ocrPicture("Terminal", shot)
	for b.Loop() {
		if _, read, ok := d.ocrPicture("Terminal", shot); !ok || read != d.lastRead {
			b.Fatal("the same picture was not recognised")
		}
	}
}
