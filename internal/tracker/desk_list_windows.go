package tracker

import (
	"context"
	"image"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"

	"june/internal/act"
	"june/internal/util"
	"june/internal/window"
)

// UseWindowList does nothing on Windows, which lists its windows itself.
func UseWindowList(func(context.Context) ([]window.Window, error)) {}

// deskWindows lists the windows on the desktop, the top one first. It is a variable so a test can stand in for the desktop.
var deskWindows = func(context.Context) ([]deskWindow, error) {
	if util.DesktopOff() {
		return nil, util.ErrDesktopOff
	}
	front, _ := frontWindow()
	var all []deskWindow
	for _, h := range topWindows() {
		if winListable(h) {
			w := readDeskWindow(h, trimExe(winOf(h).exe))
			w.front, w.hidden = h == front.hwnd, winIconic(h)
			w.overlay = IsJuneWindow(w.app, w.name) && winExStyle(h)&wsExTransparent != 0
			all = append(all, w)
		}
	}
	return all, nil
}

var procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")

// Go never frees a callback, so the one for the monitors is made once. monitorsMu guards the list it fills.
var (
	monitorsMu      sync.Mutex
	monitorsFound   []image.Rectangle
	monitorCallback = syscall.NewCallback(func(_, _ uintptr, r *windows.Rect, _ uintptr) uintptr {
		monitorsFound = append(monitorsFound, image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)))
		return 1
	})
)

// screens lists the monitors, in the pixels window rectangles are in.
var screens = func() []image.Rectangle {
	monitorsMu.Lock()
	defer monitorsMu.Unlock()
	monitorsFound = nil
	procEnumDisplayMonitors.Call(0, 0, monitorCallback, 0)
	return monitorsFound
}

// readWindow reads what is in a window through UI Automation.
func readWindow(ctx context.Context, w deskWindow) ([]act.Node, error) {
	ctx, cancel := context.WithTimeout(ctx, uiaObserveTimeout)
	defer cancel()
	r, err := uiaCall(ctx, uiaRequest{Op: "walk", Hwnd: int64(w.id), MS: uiaObserveWalkMS})
	if err != nil {
		return nil, err
	}
	return uiaActNodes(r.Nodes), nil
}
