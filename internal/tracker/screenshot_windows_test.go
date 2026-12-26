package tracker

import (
	"context"
	"testing"

	"june/internal/util"
)

// Smoke test for the Windows capture glue, run on a real unlocked Windows desktop: the grab must be the size of the virtual desktop.
func TestWindowsScreenCapture(t *testing.T) {
	if util.DesktopOff() {
		t.Skip("set JUNE_REAL_DESKTOP=1 to run on the real desktop")
	}
	img, origin, err := grabVirtual()
	if err != nil {
		t.Fatalf("grabVirtual: %v", err)
	}
	if desk := virtualDesktop(); img.Bounds().Size() != desk.Size() || origin != desk.Min {
		t.Fatalf("picture %v at %v, virtual desktop %v", img.Bounds(), origin, desk)
	}

	c, err := CaptureFront(context.Background())
	if err != nil {
		t.Fatalf("CaptureFront: %v", err)
	}
	t.Logf("front capture at %d,%d, %dx%d image, scale %.2f", c.X, c.Y, c.W, c.H, c.Scale)

	idle, err := winInputIdle()
	if err != nil {
		t.Errorf("input idle: %v", err)
	}
	if winSessionLocked() {
		t.Errorf("session reads as locked on an unlocked desktop")
	}
	t.Logf("idle %v", idle)
}
