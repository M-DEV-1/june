package tracker

import (
	"context"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

// minLookSide is the smallest a front window may measure and still be captured on its own, the same floor as on Linux. A smaller frame is a window that is minimized or not really there, and the whole desktop is sent instead.
const minLookSide = 200

// grabDesktop takes the whole virtual desktop for pictureFront, which cuts it down before anything sees it. Input: a context, unused because a GDI grab does not wait on anything. Output: the picture, the screen point its pixel 0,0 is, and 1, because everything here is in physical pixels.
var grabDesktop = func(context.Context) (image.Image, image.Point, float64, error) {
	defer standAside()()
	img, origin, err := grabVirtual()
	if err != nil {
		return nil, image.Point{}, 0, err
	}
	return img, origin, 1, nil
}

// frontOnScreen is mayPicture for the window in front, or, when that is June's own, the one the user came from (see frontWindow), as on Linux. A frame below minLookSide that is not that window's is one minimised or not really there, and counts as no window in front. It is a variable so a test can stand in for the desktop.
var frontOnScreen = func(context.Context) (string, image.Rectangle, error) {
	var showing []deskWindow
	for _, h := range topWindows() {
		if winListable(h) && !winIconic(h) {
			showing = append(showing, readDeskWindow(h, trimExe(winOf(h).exe)))
		}
	}
	hwnd := windows.GetForegroundWindow()
	front := readDeskWindow(hwnd, windowApp(uintptr(hwnd)))
	if IsJuneWindow(front.app, "") {
		front = deskWindow{}
		if w, ok := frontWindow(); ok {
			front = readDeskWindow(w.hwnd, trimExe(w.exe))
		}
	} else if offLimits(front.app, front.name) == "" && (front.rect.Dx() < minLookSide || front.rect.Dy() < minLookSide) {
		front = deskWindow{}
	}
	return mayPicture(front, showing)
}

// readDeskWindow reads one window. Input: its handle and its application's name.
func readDeskWindow(h windows.HWND, app string) deskWindow {
	frame, _ := windowFrame(h)
	return deskWindow{id: uintptr(h), app: app, name: winTitle(h), rect: frame.Intersect(virtualDesktop())}
}

// windowFrame reads the rectangle a window visibly occupies on the desktop, in physical pixels. DWMWA_EXTENDED_FRAME_BOUNDS leaves out the invisible resize border GetWindowRect counts on Windows 10 and 11, which is several pixels of whatever sits behind the window on each side. Input: a window handle. Output: the rectangle, and false when there is no window or DWM cannot say.
func windowFrame(hwnd windows.HWND) (image.Rectangle, bool) {
	if hwnd == 0 {
		return image.Rectangle{}, false
	}
	var r windows.Rect
	if err := windows.DwmGetWindowAttribute(hwnd, windows.DWMWA_EXTENDED_FRAME_BOUNDS, unsafe.Pointer(&r), uint32(unsafe.Sizeof(r))); err != nil {
		return image.Rectangle{}, false
	}
	rect := image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
	return rect, !rect.Empty()
}
