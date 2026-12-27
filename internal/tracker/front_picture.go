package tracker

import (
	"bytes"
	"context"
	"errors"
	"hash/maphash"
	"image"
	"image/draw"
	"image/png"
	"slices"
)

// deskWindow is one window on the desktop. id is 0 for no window.
type deskWindow struct {
	id   uintptr
	app  string
	name string
	// rect is what the window shows of itself in screen coordinates, without its shadow.
	rect image.Rectangle
	// parent is the window a dialog belongs to, 0 for a window of its own, and parts are the rectangles of both once withParent joined them.
	parent uintptr
	parts  []image.Rectangle
	// above is whether it is kept on top of the others, and helper whether it is a window the taskbar leaves out and that belongs to no other.
	above, helper bool
	// pid is the process it belongs to, front whether it is the one in use, hidden whether it is minimised or on another workspace, and unsure whether nothing says if it is hidden. Only deskWindows fills these.
	pid                   uint32
	front, hidden, unsure bool
	// overlay is whether it is the clear window June draws on, over every screen.
	overlay bool
}

// withParent joins a dialog and the window it belongs to into one: the parent's application, both titles, or a private parent's alone so that it is still known as private, and the rectangle around both. A blocked dialog keeps its own application, so it is still refused.
func withParent(dialog, parent deskWindow) deskWindow {
	joined := dialog
	joined.parts = []image.Rectangle{dialog.rect, parent.rect}
	joined.rect = dialog.rect.Union(parent.rect)
	if parent.app != "" && !Blocklisted(dialog.app) {
		joined.app = parent.app
	}
	if IsPrivateWindow(parent.app, parent.name) {
		joined.name = parent.name
	} else if parent.name != "" && parent.name != dialog.name {
		joined.name = parent.name + " · " + dialog.name
	}
	return joined
}

// blockedOver names what a picture of front would show that is off limits. Input: the window to picture, the zero one for the whole screen, and the windows showing, the top one first. Output: its name from offLimits, or "" when none would be in the picture.
func blockedOver(front deskWindow, showing []deskWindow) string {
	own := map[uintptr]bool{front.id: true}
	if front.parent != 0 {
		own[front.parent] = true
	}
	for _, w := range showing {
		if own[w.id] {
			delete(own, w.id)
			continue
		}
		off := offLimits(w.app, w.name)
		if off == "" {
			continue
		}
		if front.id == 0 {
			return off
		}
		over := w.rect.Intersect(front.rect)
		// Below the window, or below both a dialog and its parent, it is hidden wherever one of them covers it.
		hidden := len(own) == 0 && (over.In(front.rect) && len(front.parts) == 0 || slices.ContainsFunc(front.parts, over.In))
		if !over.Empty() && !hidden {
			return off
		}
	}
	return ""
}

// errFrontUnknown is the refusal of a picture when nothing can name the window in front.
var errFrontUnknown = errors.New("I can't tell which window is in front, and it could be one I was told not to look at, so I took no picture")

// mayPicture decides whether the window in front may be pictured. Input: that window, the zero one when none is in front, and the windows showing, the top one first. Output: its application and rectangle, both empty for the whole screen, or an error in June's words when it is blocked, a blocked one would be in the picture, or it cannot be named or placed.
func mayPicture(front deskWindow, showing []deskWindow) (string, image.Rectangle, error) {
	if err := blockedErr(front.app, front.name); err != nil {
		return "", image.Rectangle{}, err
	}
	if blockedOver(front, showing) != "" {
		return "", image.Rectangle{}, errors.New("something I don't look at is on the screen where the picture would be, so I took no picture")
	}
	if front.id != 0 && (front.app == "" || front.rect.Empty()) {
		return "", image.Rectangle{}, errFrontUnknown
	}
	return front.app, front.rect, nil
}

// frontPicture is a picture June was allowed to take: the application in it, the desktop's pixels, the part of them that may be used, and what maps that part back to the screen (see grabDesktop). whole is set when that part is the whole screen.
type frontPicture struct {
	app    string
	img    image.Image
	region image.Rectangle
	origin image.Point
	ratio  float64
	whole  bool
}

// pictureFront takes the picture of the window in front, for a look and for OCR. Input: a context, which bounds the screenshot. Output: the picture of the window in front, or an error in June's words when she is paused, the screen is locked, the window may not be pictured (see mayPicture), or it changed while the picture was taken.
func pictureFront(ctx context.Context) (frontPicture, error) { return pictureAt(ctx, frontOnScreen) }

// pictureAt takes the picture for pictureFront and CaptureWindow. Input: a context, and what finds the window and says whether it may be pictured, which is asked before and after.
func pictureAt(ctx context.Context, find func(context.Context) (string, image.Rectangle, error)) (frontPicture, error) {
	if Paused() {
		return frontPicture{}, ErrPaused
	}
	if SessionLocked() {
		return frontPicture{}, errors.New("the screen is locked, so I took no picture")
	}
	app, rect, err := find(ctx)
	if err != nil {
		return frontPicture{}, err
	}
	img, origin, ratio, err := grabDesktop(ctx)
	if err != nil {
		return frontPicture{}, err
	}
	nowApp, nowRect, err := find(ctx)
	if err != nil {
		return frontPicture{}, err
	}
	if nowApp != app || nowRect != rect {
		return frontPicture{}, errors.New("the window changed while I took the picture, so I dropped it")
	}
	p := frontPicture{app: app, img: img, region: img.Bounds(), origin: origin, ratio: ratio, whole: rect.Empty()}
	if !p.whole {
		p.region = atShotScale(rect.Sub(origin), ratio).Intersect(img.Bounds())
	}
	if p.region.Empty() {
		return frontPicture{}, errors.New("the window is not on the screen, so I took no picture")
	}
	return p, nil
}

// CaptureFront returns the picture of the window in front (see pictureFront), scaled and encoded for a model to look at, with the origin and scale that map a point in it back to a point on the screen, in the pixels the pointer takes.
func CaptureFront(ctx context.Context) (Capture, error) { return captureAt(ctx, frontOnScreen) }

// captureAt is CaptureFront for whichever window find names (see pictureAt).
func captureAt(ctx context.Context, find func(context.Context) (string, image.Rectangle, error)) (Capture, error) {
	p, err := pictureAt(ctx, find)
	if err != nil {
		return Capture{}, err
	}
	c, err := encodeCapture(p.img, p.region)
	if err != nil {
		return Capture{}, err
	}
	c = toLogical(c, p.ratio)
	c.X += p.origin.X
	c.Y += p.origin.Y
	return c, nil
}

// windowShot is the picture a background capture works with: the front window as a PNG for OCR (see forOCR), and a hash of its pixels.
type windowShot struct {
	png []byte
	sum uint64
}

// shootWindow is pictureFront for a background capture, which is about one window and so takes no picture of the whole screen. Input: a context and the application the capture is for. Output: the picture, or an error as pictureFront's, and when another application or no single window is what would be pictured.
func shootWindow(ctx context.Context, app string) (windowShot, error) {
	p, err := pictureFront(ctx)
	if err != nil {
		return windowShot{}, err
	}
	if p.whole || p.app != app {
		return windowShot{}, errors.New("the window being recorded could not be pictured alone")
	}
	window := forOCR(p.img, p.region)
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, window); err != nil {
		return windowShot{}, err
	}
	return windowShot{png: out.Bytes(), sum: maphash.Bytes(pixelSeed, window.Pix)}, nil
}

// forOCR copies region of img in shades of grey, with light and dark swapped when the region is mostly dark. Tesseract reads dark text on a light ground in about a third of the time it takes for a dark terminal.
func forOCR(img image.Image, region image.Rectangle) *image.Gray {
	grey := image.NewGray(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(grey, grey.Bounds(), img, region.Min, draw.Src)
	total := 0
	for _, v := range grey.Pix {
		total += int(v)
	}
	if total < len(grey.Pix)*128 {
		for i, v := range grey.Pix {
			grey.Pix[i] = 255 - v
		}
	}
	return grey
}

// toLogical rewrites a capture's mapping from the screenshot's own pixels into the logical desktop pixels the portal's pointer takes. Input: the capture encodeCapture made, whose origin and scale are both in screenshot pixels, and the screenshot-to-logical ratio. Output: the capture with X, Y and Scale divided by that ratio, so ToScreen answers in logical pixels; the capture unchanged at a ratio of 1. W and H are the image's own size in image pixels and do not move.
func toLogical(c Capture, ratio float64) Capture {
	if ratio <= 0 || ratio == 1 {
		return c
	}
	c.X = int(float64(c.X) / ratio)
	c.Y = int(float64(c.Y) / ratio)
	c.Scale /= ratio
	return c
}

// atShotScale grows a rectangle measured in logical desktop pixels to the screenshot's own pixels, so it names the same part of the picture. Input: the rectangle and the screenshot-to-logical ratio. Output: the rectangle multiplied by that ratio, unchanged at a ratio of 1.
func atShotScale(r image.Rectangle, ratio float64) image.Rectangle {
	if ratio <= 0 || ratio == 1 {
		return r
	}
	return image.Rect(int(float64(r.Min.X)*ratio), int(float64(r.Min.Y)*ratio), int(float64(r.Max.X)*ratio), int(float64(r.Max.Y)*ratio))
}
