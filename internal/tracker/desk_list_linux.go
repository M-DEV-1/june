package tracker

import (
	"context"
	"errors"
	"fmt"
	"image"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"june/internal/act"
	"june/internal/window"
)

// shellWindows lists every window the shell has, the top one first, nil until UseWindowList is called.
var shellWindows func(context.Context) ([]window.Window, error)

// UseWindowList gives the tracker the shell's window list, which is the only one there is on Wayland.
func UseWindowList(f func(context.Context) ([]window.Window, error)) { shellWindows = f }

// deskWindows lists the windows on the desktop, the top one first. It is a variable so a test can stand in for the desktop.
var deskWindows = func(ctx context.Context) ([]deskWindow, error) {
	if sessionBackend() == backendX11 {
		return withX(xTimeout, func(conn *xgb.Conn) ([]deskWindow, error) {
			front, err := xFront(conn, true)
			if err != nil {
				return nil, err
			}
			all, err := xShowing(conn)
			for i := range all {
				all[i].front = all[i].id == front.id
			}
			return all, err
		})
	}
	if shellWindows == nil {
		return nil, errors.New("there is no list of windows on this desktop")
	}
	list, err := shellWindows(ctx)
	if err != nil {
		return nil, err
	}
	var all []deskWindow
	for _, w := range list {
		name := privateLooks.title(w.WmClass, windowID{w.Pid, w.ID}, w.Title, func() string { return shellTitle(ctx, w.ID) })
		all = append(all, deskWindow{id: uintptr(w.ID), pid: w.Pid, app: w.WmClass, name: name, rect: image.Rect(w.X, w.Y, w.X+w.W, w.Y+w.H),
			front: w.Focused, hidden: w.Showing != nil && !*w.Showing, unsure: w.Showing == nil, overlay: w.Instance == overlayInstance})
	}
	return all, nil
}

// shellTitle reads the title of one of the shell's windows again, "" when it has closed.
func shellTitle(ctx context.Context, id int64) string {
	now, _ := shellWindows(ctx)
	for _, w := range now {
		if w.ID == id {
			return w.Title
		}
	}
	return ""
}

// screens lists the monitors, in the pixels window rectangles are in.
var screens = func() []image.Rectangle {
	d, _ := deskNow()
	var out []image.Rectangle
	for _, m := range d.mons {
		out = append(out, image.Rect(m.X, m.Y, m.X+m.W, m.Y+m.H))
	}
	return out
}

// readWindow reads what is in a window from the accessibility bus. The title there is checked too, because that is where a private window says so.
func readWindow(ctx context.Context, w deskWindow) ([]act.Node, error) {
	bus := focus()
	if bus == nil {
		return nil, errors.New("the accessibility bus is not reachable")
	}
	ctx, cancel := context.WithTimeout(ctx, observeTimeout)
	defer cancel()
	pid := w.pid
	if pid == 0 && sessionBackend() == backendX11 {
		pid, _ = withX(xTimeout, func(conn *xgb.Conn) (uint32, error) { return xPid(conn, xproto.Window(w.id)), nil })
	}
	ref, app, alone, ok := onBus(ctx, bus.conn, pid, w.name)
	if !ok {
		return nil, fmt.Errorf("%s does not say what is in that window", w.app)
	}
	if !alone {
		return nil, fmt.Errorf("%s has more than one window with that title and does not say which is which", w.app)
	}
	if offLimits(app, getName(ctx, bus.conn, ref)) != "" {
		return nil, errWindowGone
	}
	visited := 0
	nodes := observeWalk(ctx, bus.conn, ref, 0, &visited, nil)
	correctListing(ctx, bus.conn, ref, nodes)
	return nodes, nil
}
