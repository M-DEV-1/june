package tracker

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"
	"time"
)

// fakeDesk stands a made-up desktop in for the real one: a 600x500 screen, red but for the front window's rectangle, which is blue with a pixel that changes per grab when it is told to. Output: how many times the screen was grabbed.
func fakeDesk(t testing.TB, front deskWindow, showing []deskWindow, changes bool) *int {
	t.Helper()
	oldFront, oldGrab := frontOnScreen, grabDesktop
	t.Cleanup(func() { frontOnScreen, grabDesktop = oldFront, oldGrab })
	frontOnScreen = func(context.Context) (string, image.Rectangle, error) { return mayPicture(front, showing) }
	grabs := new(int)
	grabDesktop = func(context.Context) (image.Image, image.Point, float64, error) {
		*grabs++
		img := image.NewRGBA(image.Rect(0, 0, 600, 500))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
		draw.Draw(img, front.rect, image.NewUniform(color.RGBA{0, 0, 255, 255}), image.Point{}, draw.Src)
		if changes {
			img.Set(front.rect.Min.X+*grabs, front.rect.Min.Y, color.White)
		}
		return img, image.Point{}, 1, nil
	}
	return grabs
}

// pictures runs the two things that use a picture of the screen, and returns the bytes each was given, nil for one that got none.
func pictures(t *testing.T, d *Daemon) (look, read []byte) {
	t.Helper()
	if c, err := CaptureFront(context.Background()); err == nil {
		look = c.Data
	}
	d.text = func() (screenRead, error) { return screenRead{}, nil }
	d.media = func(context.Context, Activity) bool { return false }
	d.ocr = func(_ context.Context, pic []byte) string { read = pic; return "text from pixels" }
	var a11y, seen string
	d.tieredCapture(context.Background(), Activity{App: "Editor", Title: "main"}, &a11y, &seen)
	return look, read
}

// TestPictures_OneRule checks that a look and OCR both get the front window alone, and that neither gets a picture June may not take.
func TestPictures_OneRule(t *testing.T) {
	editor := deskWindow{id: 1, app: "Editor", name: "main", rect: image.Rect(100, 100, 400, 350)}
	vault := deskWindow{id: 2, app: "Vault", rect: image.Rect(350, 300, 500, 450)}
	cases := []struct {
		name           string
		front          deskWindow
		showing        []deskWindow
		paused, locked bool
		allowed        bool
	}{
		{name: "nothing in the way", front: editor, showing: []deskWindow{editor}, allowed: true},
		{name: "a blocked window overlapping", front: editor, showing: []deskWindow{vault, editor}},
		{name: "a blocked window in front", front: vault, showing: []deskWindow{vault, editor}},
		{name: "a window nothing can name", front: deskWindow{id: 3, rect: editor.rect}, showing: []deskWindow{editor}},
		{name: "paused", front: editor, showing: []deskWindow{editor}, paused: true},
		{name: "locked", front: editor, showing: []deskWindow{editor}, locked: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewDaemon(nil, time.Second, time.Second, []string{"vault"}, nil)
			wasLocked := sessionLocked
			sessionLocked = func() bool { return c.locked }
			t.Cleanup(func() { sessionLocked = wasLocked; watching.Store(nil); SetBlocklist(nil) })
			if c.paused {
				d.Pause()
			}
			grabs := fakeDesk(t, c.front, c.showing, false)
			look, read := pictures(t, d)
			for user, pic := range map[string][]byte{"look": look, "OCR": read} {
				if !c.allowed {
					if pic != nil || *grabs != 0 {
						t.Errorf("%s got a picture, after %d grabs of the screen; want none", user, *grabs)
					}
					continue
				}
				img, _, err := image.Decode(bytes.NewReader(pic))
				if err != nil || img.Bounds().Size() != c.front.rect.Size() {
					t.Fatalf("%s: got %v, %v; want the front window's own size", user, img, err)
				}
				for _, at := range []image.Point{img.Bounds().Min, img.Bounds().Max.Sub(image.Pt(1, 1))} {
					// OCR gets shades of grey with light and dark swapped, in which the blue window is lighter than the red around it.
					r, _, b, _ := img.At(at.X, at.Y).RGBA()
					if user == "look" && (r > 0x4000 || b < 0xc000) || user == "OCR" && b < 0xd000 {
						t.Errorf("%s shows something besides the front window at %v", user, at)
					}
				}
			}
		})
	}
}

// TestShootWindow_OnlyTheWindowBeingRecorded checks that a background capture takes neither another application's window nor the whole screen, which a look may take when no window is in front.
func TestShootWindow_OnlyTheWindowBeingRecorded(t *testing.T) {
	editor := deskWindow{id: 1, app: "Editor", rect: image.Rect(100, 100, 400, 350)}
	fakeDesk(t, editor, nil, false)
	if _, err := shootWindow(context.Background(), "Browser"); err == nil {
		t.Error("a picture of the Editor was taken for the Browser")
	}
	fakeDesk(t, deskWindow{}, nil, false)
	if _, err := shootWindow(context.Background(), "Editor"); err == nil {
		t.Error("the whole screen was taken for the Editor")
	}
	if c, err := CaptureFront(context.Background()); err != nil || c.W != 600 {
		t.Errorf("a look with no window in front = %d wide, %v; want the whole screen", c.W, err)
	}
}

// TestPictureFront_DropsAPictureOfAChangedDesktop checks that a window that came to the front during the screenshot is not in a picture that was allowed for the one before it.
func TestPictureFront_DropsAPictureOfAChangedDesktop(t *testing.T) {
	fakeDesk(t, deskWindow{id: 1, app: "Editor", rect: image.Rect(100, 100, 400, 350)}, nil, false)
	asked := 0
	before := frontOnScreen
	frontOnScreen = func(ctx context.Context) (string, image.Rectangle, error) {
		if asked++; asked > 1 {
			return "", image.Rectangle{}, errFrontUnknown
		}
		return before(ctx)
	}
	if _, err := CaptureFront(context.Background()); !errors.Is(err, errFrontUnknown) || !strings.Contains(err.Error(), "can't tell") {
		t.Errorf("CaptureFront = %v, want %v", err, errFrontUnknown)
	}
}

// TestTieredCapture_OCRReadsOnlyAChangedWindow checks that OCR is not run again while the window's pixels stay the same.
func TestTieredCapture_OCRReadsOnlyAChangedWindow(t *testing.T) {
	for _, changes := range []bool{false, true} {
		d := NewDaemon(nil, time.Second, time.Second, nil, nil)
		t.Cleanup(func() { watching.Store(nil) })
		fakeDesk(t, deskWindow{id: 1, app: "Editor", rect: image.Rect(100, 100, 400, 350)}, nil, changes)
		first := func() bool { _, read := pictures(t, d); return read != nil }
		if !first() {
			t.Fatal("OCR was not given the window")
		}
		// Long enough ago that only the pixels decide.
		for w, read := range d.ocrBudget.reads {
			read.at = read.at.Add(-2 * ocrInterval)
			d.ocrBudget.reads[w] = read
		}
		if again := first(); again != changes {
			t.Errorf("OCR ran again = %v on a window whose pixels changed = %v", again, changes)
		}
	}
}

// TestForOCR checks that OCR gets dark text on a light ground whichever way round the window has it.
func TestForOCR(t *testing.T) {
	for name, colours := range map[string][2]color.Color{"dark window": {color.Black, color.White}, "light window": {color.White, color.Black}} {
		img := image.NewRGBA(image.Rect(0, 0, 40, 40))
		draw.Draw(img, img.Bounds(), image.NewUniform(colours[0]), image.Point{}, draw.Src)
		img.Set(12, 13, colours[1])
		got := forOCR(img, image.Rect(10, 10, 30, 30))
		if got.Bounds().Size() != image.Pt(20, 20) || got.GrayAt(2, 3).Y != 0 || got.GrayAt(5, 5).Y != 255 {
			t.Errorf("%s: %v, text %d, ground %d; want 20x20 with black on white", name, got.Bounds(), got.GrayAt(2, 3).Y, got.GrayAt(5, 5).Y)
		}
	}
}

// BenchmarkShootWindow is what one background picture of a 1920x1000 window costs after the screenshot itself.
func BenchmarkShootWindow(b *testing.B) {
	fakeDesk(b, deskWindow{id: 1, app: "Editor", rect: image.Rect(0, 40, 1920, 1040)}, nil, false)
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for i := range img.Pix {
		img.Pix[i] = byte(i * i >> 7)
	}
	var shot bytes.Buffer
	if err := png.Encode(&shot, img); err != nil {
		b.Fatal(err)
	}
	grabDesktop = func(context.Context) (image.Image, image.Point, float64, error) {
		img, err := png.Decode(bytes.NewReader(shot.Bytes()))
		return img, image.Point{}, 1, err
	}
	for b.Loop() {
		if _, err := shootWindow(context.Background(), "Editor"); err != nil {
			b.Fatal(err)
		}
	}
}
