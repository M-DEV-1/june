package tracker

import (
	"context"
	"testing"
	"time"
)

// TestOCRBudget_NewWindowsFirstWithinTheLimit checks that windows not read yet are read at once while runs are left, that a window already read leaves the last run to them, and that the long-run rate holds whatever the user does.
func TestOCRBudget_NewWindowsFirstWithinTheLimit(t *testing.T) {
	start := time.Now()
	a, b, c, e := ocrWindow{"A", "1"}, ocrWindow{"B", "1"}, ocrWindow{"C", "1"}, ocrWindow{"E", "1"}
	var budget ocrBudget
	budget.ran(a, start, 1)
	if got := budget.wait(b, start.Add(5*time.Second)); got != 0 {
		t.Errorf("a window just switched to waits %v, want no wait", got)
	}
	budget.ran(b, start.Add(5*time.Second), 1)
	later := start.Add(minVisionInterval + 10*time.Second)
	if got := budget.wait(a, later); got == 0 {
		t.Error("a window read before took the last run, want it left for a new one")
	}
	if got := budget.wait(c, later); got != 0 {
		t.Errorf("a new window waits %v although a run is left", got)
	}
	budget.ran(c, later, 1)
	if got, want := budget.wait(e, later), start.Add(ocrRuns*minVisionInterval).Sub(later); got != want {
		t.Errorf("with no run left a new window waits %v, want %v", got, want)
	}

	budget, runs := ocrBudget{}, 0
	const hour = time.Hour
	for at := time.Duration(0); at < hour; at += time.Second {
		w := ocrWindow{"App", start.Add(at).String()}
		if budget.wait(w, start.Add(at)) == 0 {
			budget.ran(w, start.Add(at), 1)
			runs++
		}
	}
	if most := int(hour/minVisionInterval) + ocrRuns; runs > most {
		t.Errorf("a new window every second got %d runs in an hour, want at most %d", runs, most)
	}
}

// TestTieredCapture_ASecondBlindWindowIsRead checks that a window switched to right after another was read is read too, and that one turned away is tried again when a run is free.
func TestTieredCapture_ASecondBlindWindowIsRead(t *testing.T) {
	d := NewDaemon(nil, time.Second, time.Second, nil, nil)
	t.Cleanup(func() { watching.Store(nil) })
	d.text = func() (screenRead, error) { return screenRead{}, nil }
	d.media = func(context.Context) bool { return false }
	d.screenshot = func(_ context.Context, app string) (windowShot, error) {
		return windowShot{png: []byte(app), sum: 1}, nil
	}
	d.ocr = func(_ context.Context, pic []byte) string { return "text of " + string(pic) }
	var a11y, vision string
	var limiter time.Time
	for i, app := range []string{"One", "Two", "Three", "Four"} {
		got := d.tieredCapture(context.Background(), Activity{App: app, Title: "a title"}, &a11y, &vision, &limiter).text
		if i < ocrRuns && (got != "text of "+app || d.readAgain.Load() != 0) {
			t.Errorf("window %s: text %q, want its own", app, got)
		}
		if i >= ocrRuns && (got != "" || d.readAgain.Load() == 0) {
			t.Errorf("window %s: text %q and next try %d, want no text and a time to try again", app, got, d.readAgain.Load())
		}
	}

	// The next try, once a run is free: OCR alone, without a description and without putting off the ordinary read.
	d.visionFn = func(context.Context, []byte) Sight { t.Error("a try for OCR ran a description"); return Sight{} }
	limiter = time.Time{}
	d.ocrBudget.runs = nil
	d.readAgain.Store(1)
	ordinary := d.lastCapture.Load()
	if got := d.tieredCapture(context.Background(), Activity{App: "Four", Title: "a title"}, &a11y, &vision, &limiter).text; got != "text of Four" {
		t.Errorf("the next try read %q, want the window's text", got)
	}
	if d.lastCapture.Load() != ordinary {
		t.Error("the next try put off the ordinary read")
	}
}

// TestTieredCapture_AStillWindowIsNotReadAgain checks that a window whose pixels stay the same is read by OCR once, however long it stays in front.
func TestTieredCapture_AStillWindowIsNotReadAgain(t *testing.T) {
	d := NewDaemon(nil, time.Second, time.Second, nil, nil)
	t.Cleanup(func() { watching.Store(nil) })
	d.text = func() (screenRead, error) { return screenRead{}, nil }
	d.media = func(context.Context) bool { return false }
	d.screenshot = func(context.Context, string) (windowShot, error) { return windowShot{png: []byte("pic"), sum: 1}, nil }
	reads := 0
	d.ocr = func(context.Context, []byte) string { reads++; return "text" }
	var a11y, vision string
	var limiter time.Time
	window := ocrWindow{"App", "a title"}
	for range 5 {
		d.tieredCapture(context.Background(), Activity{App: window.app, Title: window.title}, &a11y, &vision, &limiter)
		// The next read comes recaptureInterval later.
		last := d.ocrBudget.reads[window]
		last.at = last.at.Add(-recaptureInterval)
		d.ocrBudget.reads[window] = last
	}
	if reads != 1 {
		t.Errorf("OCR read the same pixels %d times, want once", reads)
	}
}

// TestTieredCapture_ARefusedPictureWaitsForTheNextRead checks that a window that cannot be pictured is left for the next ordinary read.
func TestTieredCapture_ARefusedPictureWaitsForTheNextRead(t *testing.T) {
	d := NewDaemon(nil, time.Second, time.Second, nil, nil)
	t.Cleanup(func() { watching.Store(nil) })
	d.text = func() (screenRead, error) { return screenRead{}, nil }
	d.media = func(context.Context) bool { return false }
	d.screenshot = func(context.Context, string) (windowShot, error) { return windowShot{}, errFrontUnknown }
	d.ocr = func(context.Context, []byte) string { return "" }
	var a11y, vision string
	var limiter time.Time
	d.tieredCapture(context.Background(), Activity{App: "App", Title: "a title"}, &a11y, &vision, &limiter)
	if at := d.readAgain.Load(); at != 0 {
		t.Errorf("a refused picture set another try at %d, want none", at)
	}
}
