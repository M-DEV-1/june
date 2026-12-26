//go:build linux

package tracker

import (
	"bytes"
	"context"
	"fmt"
	"image"
)

// minLookSide is the smallest a front window may measure and still be captured on its own. Anything smaller is a window that reported nonsense — a Wayland client answering with a rectangle it made up — and the whole screen is sent instead, which is never wrong, only wider.
const minLookSide = 200

// shotScale is how many screenshot pixels there are to one logical desktop pixel. Input: the screenshot's width in its own pixels and the desktop's logical width, which is 0 when X could not be read. Output: the ratio between the two, and 1 whenever either width is missing, which leaves an unscaled display untouched.
func shotScale(shotW, logicalW int) float64 {
	if shotW <= 0 || logicalW <= 0 {
		return 1
	}
	return float64(shotW) / float64(logicalW)
}

// grabDesktop takes the whole screen for pictureFront, which cuts it down before anything sees it. Output: the picture, the screen point its pixel 0,0 is, and how many of its pixels one logical desktop pixel is worth: the screenshot is in the display's own pixels while window rectangles and the portal's pointer are in logical ones.
var grabDesktop = func(ctx context.Context) (image.Image, image.Point, float64, error) {
	shot, err := grabScreen(ctx)
	if err != nil {
		return nil, image.Point{}, 0, err
	}
	img, _, err := image.Decode(bytes.NewReader(shot))
	if err != nil {
		return nil, image.Point{}, 0, fmt.Errorf("decode screenshot: %w", err)
	}
	logicalW := 0
	if d, ok := deskNow(); ok {
		logicalW = d.screen.W
	}
	return img, image.Point{}, shotScale(img.Bounds().Dx(), logicalW), nil
}

// frontOnScreen names the application in front, passing over June's own window, and where its window is, for the checks a picture is taken under. Input: a context. Output: the application and its rectangle in screen coordinates, the rectangle empty for the whole screen, which is when X says no window is in front or a Wayland desktop does not say where the window is, or an error in June's words when nothing can tell or a blocked application would be in the picture. It is a variable so a test can stand in for the desktop.
var frontOnScreen = func(ctx context.Context) (string, image.Rectangle, error) {
	var other *Activity
	switch t := (&linuxTracker{}); sessionBackend() {
	case backendX11:
		return xPictured()
	case backendSway:
		other, _ = t.swayWindow()
	case backendHypr:
		other, _ = t.hyprWindow()
	}
	if w := focus(); w != nil {
		if ref, app, ok := w.state.get(); ok && app != "" {
			rect, _ := frontWindowRect(ctx)
			if rect.Dx() < minLookSide || rect.Dy() < minLookSide {
				rect = image.Rectangle{}
			}
			app, title := unframed(app, getName(ctx, w.conn, ref))
			return app, rect, blockedErr(app, title)
		}
	}
	if other != nil && other.App != "Unknown" && !IsJuneWindow(other.App, other.Title) {
		return other.App, image.Rectangle{}, blockedErr(other.App, other.Title)
	}
	return "", image.Rectangle{}, errFrontUnknown
}

// frontWindowRect reads where the window in front sits on the screen, so a look is of that window rather than of the whole desktop. Input: a context. Output: the rectangle in screen coordinates, and false when no window has focus on the accessibility bus or it reports no rectangle.
// It is the same read observe_screen's listing is corrected by (see correctListing): the window's own frame, moved by windowShift, because a native Wayland client cannot know where it is and answers with its own window coordinates.
func frontWindowRect(ctx context.Context) (image.Rectangle, bool) {
	w := focus()
	if w == nil {
		return image.Rectangle{}, false
	}
	ref, _, ok := w.state.get()
	// The compositor's focused window wins here for the same reason it does in Observe: a look must be of the window the user sees in front, and the bus's own idea of focus drifts between two windows of one application.
	if fref, _, found := compositorFront(ctx, w.conn); found {
		ref, ok = fref, true
	}
	if !ok {
		return image.Rectangle{}, false
	}
	frame, _, ok := windowOf(ctx, w.conn, ref)
	if !ok || frame.W <= 0 || frame.H <= 0 {
		return image.Rectangle{}, false
	}
	dx, dy, _ := shiftOf(ctx, w.conn, ref)
	return image.Rect(frame.X+dx, frame.Y+dy, frame.X+frame.W+dx, frame.Y+frame.H+dy), true
}
