//go:build linux

package tracker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"sync/atomic"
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
	if shellWindows != nil {
		if all, err := deskWindows(ctx); err == nil {
			return shellPictured(ctx, all)
		}
	}
	if w := focus(); w != nil {
		ref, app, ok := w.state.get()
		if fref, fapp, found := compositorFront(ctx, w.conn); found {
			ref, app, ok = fref, fapp, true
		}
		if ok && app != "" {
			if other != nil {
				if err := blockedErr(other.App, other.Title); err != nil {
					return "", image.Rectangle{}, err
				}
			}
			rect, _ := windowRect(ctx, w, ref)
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

// shellLast is the last window shellPictured saw in front that was neither June's nor a helper.
var shellLast atomic.Uintptr

// shellPictured applies mayPicture to the focused window of the shell's list, passing over June's own, and names it as the accessibility bus does when the bus has it.
func shellPictured(ctx context.Context, all []deskWindow) (string, image.Rectangle, error) {
	showing := slices.DeleteFunc(slices.Clone(all), func(w deskWindow) bool { return w.hidden })
	var front deskWindow
	if i := slices.IndexFunc(showing, func(w deskWindow) bool { return w.front }); i >= 0 {
		front = showing[i]
		if IsJuneWindow(front.app, front.name) || front.helper && offLimits(front.app, front.name) == "" {
			front = lastUsed(showing, shellLast.Load())
		} else {
			shellLast.Store(front.id)
		}
	}
	// An empty or late list looks the same as a bare desktop, so no window in front is never the whole screen.
	if front.id == 0 {
		return "", image.Rectangle{}, errFrontUnknown
	}
	app, rect, err := mayPicture(front, showing)
	if err == nil && (rect.Dx() < minLookSide || rect.Dy() < minLookSide) {
		rect = image.Rectangle{}
		if blockedOver(deskWindow{}, showing) {
			err = errors.New("something I don't look at is on the screen, so I took no picture")
		}
	}
	// An empty title would match any of the application's windows on the bus.
	if w := focus(); err == nil && front.name != "" && w != nil {
		if ref, busApp, _, ok := onBus(ctx, w.conn, front.pid, front.name); ok {
			busApp, title := unframed(busApp, getName(ctx, w.conn, ref))
			return busApp, rect, blockedErr(busApp, title)
		}
	}
	return app, rect, err
}

// windowRect reads where a window on the accessibility bus sits on the screen, and false when it reports no rectangle.
// The window's own frame is moved by shiftOf, because a native Wayland client cannot know where it is and answers with its own window coordinates.
func windowRect(ctx context.Context, w *focusWatcher, ref aref) (image.Rectangle, bool) {
	frame, _, ok := windowOf(ctx, w.conn, ref)
	if !ok || frame.W <= 0 || frame.H <= 0 {
		return image.Rectangle{}, false
	}
	dx, dy, _ := shiftOf(ctx, w.conn, ref)
	return image.Rect(frame.X+dx, frame.Y+dy, frame.X+frame.W+dx, frame.Y+frame.H+dy), true
}
