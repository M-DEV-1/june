//go:build linux

package tracker

import (
	"encoding/binary"
	"errors"
	"image"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// dialX connects to the X server DISPLAY names. It tries the socket file first and then the Linux abstract socket of the same name, which still works when the file was deleted or replaced.
func dialX() (*xgb.Conn, error) {
	conn, err := xgb.NewConn()
	if err == nil {
		return conn, nil
	}
	host, screen, _ := strings.Cut(os.Getenv("DISPLAY"), ":")
	number, _, _ := strings.Cut(screen, ".")
	if number == "" || (host != "" && host != "unix") {
		return nil, err
	}
	sock, abstractErr := net.Dial("unix", "@/tmp/.X11-unix/X"+number)
	if abstractErr != nil {
		return nil, err
	}
	conn, err = xgb.NewConnNet(sock)
	if err != nil {
		sock.Close()
		return nil, err
	}
	return conn, nil
}

// xTimeout bounds one read of the desktop over X, waiting for the connection included.
const xTimeout = time.Second

var errXStuck = errors.New("the X server did not answer")

// xTurn is held by the one X read running, so a server that never answers holds one goroutine and no more. It also guards the values below it, which belong to one connection.
var (
	xTurn  = make(chan struct{}, 1)
	xConn  *xgb.Conn
	xAtoms map[string]xproto.Atom
	// xLastUsed is the window that was last in front and was neither June's own nor a helper.
	xLastUsed xproto.Window
)

// withX runs read over June's one X connection, dialling it on first use and again after a failure. Input: how long to wait and the read. Output: what read returned, or an error when X cannot be reached or did not answer in time.
func withX[T any](wait time.Duration, read func(*xgb.Conn) (T, error)) (T, error) {
	type answer struct {
		value T
		err   error
	}
	var none T
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case xTurn <- struct{}{}:
	case <-timer.C:
		return none, errXStuck
	}
	done := make(chan answer, 1)
	go func() {
		defer func() { <-xTurn }()
		if xConn == nil {
			conn, err := dialX()
			if err != nil {
				done <- answer{err: err}
				return
			}
			xConn, xAtoms, xLastUsed = conn, map[string]xproto.Atom{}, 0
			go followFront(conn)
		}
		value, err := read(xConn)
		if err != nil {
			xConn.Close()
			xConn = nil
		}
		done <- answer{value, err}
	}()
	select {
	case a := <-done:
		return a.value, a.err
	case <-timer.C:
		return none, errXStuck
	}
}

// followFront records every window that comes to the front, the moment it does, so the one used just before June is known exactly. It ends with the connection.
func followFront(conn *xgb.Conn) {
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	if err := xproto.ChangeWindowAttributesChecked(conn, root, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check(); err != nil {
		return
	}
	for {
		event, err := conn.WaitForEvent()
		if event == nil && err == nil {
			return
		}
		change, ok := event.(xproto.PropertyNotifyEvent)
		if !ok {
			continue
		}
		_, _ = withX(xTimeout, func(now *xgb.Conn) (xWindow, error) {
			if now != conn || change.Atom != xAtoms["_NET_ACTIVE_WINDOW"] {
				return xWindow{}, nil
			}
			return xFront(conn, false)
		})
	}
}

// xWindow is one window as X reports it. id is 0 for no window.
type xWindow struct {
	id   xproto.Window
	app  string
	name string
	// rect is what the window shows of itself in root window coordinates, without its shadow.
	rect image.Rectangle
	// parent is the window a dialog belongs to, 0 for a window of its own, and parts are the rectangles of both once withParent joined them.
	parent xproto.Window
	parts  []image.Rectangle
	// above is whether it is kept on top of the others, and helper whether it is a window the taskbar leaves out and that belongs to no other.
	above, helper bool
	// covered is the blocked application a picture of this window would show, set by xPictured.
	covered string
}

// xActivity names the window in front over X, "Unknown" when none is. Input: whether to look behind June's own window when that is in front.
func xActivity(pastJune bool) (*Activity, error) {
	w, err := withX(xTimeout, func(conn *xgb.Conn) (xWindow, error) { return xFront(conn, pastJune) })
	if err != nil {
		return nil, err
	}
	return Normalize(w.app, w.name), nil
}

// xFront reads the window in front. A helper, such as a small bar kept on top, is passed over for the window the user works in, unless it is a blocked application's. Input: the connection, and whether to pass over June's own windows as well. Output: the window, joined with the one it is a dialog of; the zero one when none is in front; or an error when X did not answer.
func xFront(conn *xgb.Conn, pastJune bool) (xWindow, error) {
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	active, err := xNumbers(conn, root, "_NET_ACTIVE_WINDOW")
	if err != nil || len(active) == 0 || active[0] == 0 {
		return xWindow{}, err
	}
	front := readXWindow(conn, root, xproto.Window(active[0]))
	switch june := IsJuneWindow(front.app, front.name); {
	case june && !pastJune:
		return front, nil
	case june, front.helper && !Blocklisted(front.app):
		showing, err := xShowing(conn)
		if err != nil {
			return xWindow{}, err
		}
		front = lastUsed(showing, xLastUsed)
	default:
		xLastUsed = front.id
	}
	if front.parent != 0 {
		front = withParent(front, readXWindow(conn, root, front.parent))
	}
	return front, nil
}

// lastUsed picks the window the user was in before June or a helper came to the front. Input: the windows showing, the top one first, and the one last seen in front. Output: that window while it still shows, else the highest one that is not kept on top, else the zero one.
func lastUsed(showing []xWindow, last xproto.Window) xWindow {
	next := xWindow{}
	for _, w := range showing {
		if IsJuneWindow(w.app, w.name) {
			continue
		}
		if w.id == last {
			return w
		}
		if next.id == 0 && !w.helper && !w.above {
			next = w
		}
	}
	return next
}

// withParent joins a dialog and the window it belongs to into one: the parent's application, both titles, and the rectangle around both. A blocked dialog keeps its own application, so it is still refused.
func withParent(dialog, parent xWindow) xWindow {
	joined := dialog
	joined.parts = []image.Rectangle{dialog.rect, parent.rect}
	joined.rect = dialog.rect.Union(parent.rect)
	if parent.app != "" && !Blocklisted(dialog.app) {
		joined.app = parent.app
	}
	if parent.name != "" && parent.name != dialog.name {
		joined.name = parent.name + " · " + dialog.name
	}
	return joined
}

// blockedOver names a blocked application that a picture of front would show. Input: the window to picture, the zero one for the whole screen, and the windows showing, the top one first. Output: the application, or "" when none would be in the picture.
func blockedOver(front xWindow, showing []xWindow) string {
	own := map[xproto.Window]bool{front.id: true}
	if front.parent != 0 {
		own[front.parent] = true
	}
	for _, w := range showing {
		if own[w.id] {
			delete(own, w.id)
			continue
		}
		if !Blocklisted(w.app) {
			continue
		}
		if front.id == 0 {
			return w.app
		}
		over := w.rect.Intersect(front.rect)
		// Below the window, or below both a dialog and its parent, it is hidden wherever one of them covers it.
		hidden := len(own) == 0 && (over.In(front.rect) && len(front.parts) == 0 || slices.ContainsFunc(front.parts, over.In))
		if !over.Empty() && !hidden {
			return w.app
		}
	}
	return ""
}

// xPictured reads the window a picture may be taken of. Output: the window, with the blocked application that would be in the picture, the zero window when none is in front, or an error when X did not answer.
func xPictured() (xWindow, error) {
	return withX(xTimeout, func(conn *xgb.Conn) (xWindow, error) {
		front, err := xFront(conn, true)
		if err != nil {
			return xWindow{}, err
		}
		showing, err := xShowing(conn)
		if err != nil {
			return xWindow{}, err
		}
		front.covered = blockedOver(front, showing)
		return front, nil
	})
}

// xShowing lists the windows open on the current workspace and not minimised, the top one first, without panels and the desktop.
func xShowing(conn *xgb.Conn) ([]xWindow, error) {
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	stack, err := xNumbers(conn, root, "_NET_CLIENT_LIST_STACKING")
	if err != nil {
		return nil, err
	}
	hidden, err := internAtom(conn, "_NET_WM_STATE_HIDDEN")
	if err != nil {
		return nil, err
	}
	dock, err := internAtom(conn, "_NET_WM_WINDOW_TYPE_DOCK")
	if err != nil {
		return nil, err
	}
	desktop, err := internAtom(conn, "_NET_WM_WINDOW_TYPE_DESKTOP")
	if err != nil {
		return nil, err
	}
	workspace, err := xNumbers(conn, root, "_NET_CURRENT_DESKTOP")
	if err != nil {
		return nil, err
	}
	const everyWorkspace = 0xFFFFFFFF
	var showing []xWindow
	for _, id := range slices.Backward(stack) {
		win := xproto.Window(id)
		// A window that closed since the list was read answers these with an error, and is passed over.
		state, err := xNumbers(conn, win, "_NET_WM_STATE")
		if err != nil || slices.Contains(state, uint32(hidden)) {
			continue
		}
		kind, _ := xNumbers(conn, win, "_NET_WM_WINDOW_TYPE")
		if slices.Contains(kind, uint32(dock)) || slices.Contains(kind, uint32(desktop)) {
			continue
		}
		on, _ := xNumbers(conn, win, "_NET_WM_DESKTOP")
		if len(on) > 0 && len(workspace) > 0 && on[0] != workspace[0] && on[0] != everyWorkspace {
			continue
		}
		showing = append(showing, readXWindow(conn, root, win))
	}
	return showing, nil
}

// readXWindow reads one window, leaving empty what the window does not answer.
func readXWindow(conn *xgb.Conn, root, win xproto.Window) xWindow {
	w := xWindow{id: win, name: x11StringProp(conn, win, "_NET_WM_NAME", "UTF8_STRING")}
	if w.name == "" {
		w.name = x11StringProp(conn, win, "WM_NAME", "STRING")
	}
	// WM_CLASS is two null-terminated strings: instance\0class\0
	if parts := splitNull(x11RawProp(conn, win, "WM_CLASS", "STRING")); len(parts) > 0 {
		w.app = parts[min(1, len(parts)-1)]
	}
	// Only a dialog names a parent. The root window stands for "every window of the program", which is no parent to picture.
	if parent, _ := xNumbers(conn, win, "WM_TRANSIENT_FOR"); len(parent) > 0 && parent[0] != uint32(root) && parent[0] != uint32(win) {
		w.parent = xproto.Window(parent[0])
	}
	state, _ := xNumbers(conn, win, "_NET_WM_STATE")
	onTop, _ := internAtom(conn, "_NET_WM_STATE_ABOVE")
	noTaskbar, _ := internAtom(conn, "_NET_WM_STATE_SKIP_TASKBAR")
	w.above = slices.Contains(state, uint32(onTop))
	w.helper = w.parent == 0 && slices.Contains(state, uint32(noTaskbar))
	size, err := xproto.GetGeometry(conn, xproto.Drawable(win)).Reply()
	if err != nil {
		return w
	}
	at, err := xproto.TranslateCoordinates(conn, win, root, 0, 0).Reply()
	if err != nil {
		return w
	}
	w.rect = image.Rect(0, 0, int(size.Width), int(size.Height)).Add(image.Pt(int(at.DstX), int(at.DstY)))
	// A window that draws its own frame says how wide its shadow is: left, right, top, bottom.
	if shadow, _ := xNumbers(conn, win, "_GTK_FRAME_EXTENTS"); len(shadow) == 4 {
		w.rect.Min = w.rect.Min.Add(image.Pt(int(shadow[0]), int(shadow[2])))
		w.rect.Max = w.rect.Max.Sub(image.Pt(int(shadow[1]), int(shadow[3])))
	}
	return w
}

// xNumbers reads a window property that is a list of 32-bit numbers. Output: the numbers, none when the property is not set, or an error when X did not answer.
func xNumbers(conn *xgb.Conn, win xproto.Window, name string) ([]uint32, error) {
	atom, err := internAtom(conn, name)
	if err != nil {
		return nil, err
	}
	prop, err := xproto.GetProperty(conn, false, win, atom, xproto.GetPropertyTypeAny, 0, 4096).Reply()
	if err != nil {
		return nil, err
	}
	if prop.Format != 32 {
		return nil, nil
	}
	numbers := make([]uint32, 0, prop.ValueLen)
	for b := prop.Value; len(b) >= 4; b = b[4:] {
		numbers = append(numbers, binary.LittleEndian.Uint32(b))
	}
	return numbers, nil
}

// xFrontPixels is frontPixels over X. The rectangle X gives is in desktop pixels, so it is scaled to the screenshot's own.
func xFrontPixels(shotWidth int) (string, image.Rectangle, bool) {
	w, err := xPictured()
	if err != nil || w.covered != "" || w.rect.Empty() {
		return "", image.Rectangle{}, false
	}
	d, _ := deskNow()
	return w.app, atShotScale(w.rect, shotScale(shotWidth, d.screen.W)), true
}

func internAtom(conn *xgb.Conn, name string) (xproto.Atom, error) {
	if atom, ok := xAtoms[name]; ok {
		return atom, nil
	}
	reply, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	xAtoms[name] = reply.Atom
	return reply.Atom, nil
}

func x11StringProp(conn *xgb.Conn, win xproto.Window, atomName, typeName string) string {
	atom, err := internAtom(conn, atomName)
	if err != nil {
		return ""
	}
	typeAtom, err := internAtom(conn, typeName)
	if err != nil {
		return ""
	}
	prop, err := xproto.GetProperty(conn, false, win, atom, typeAtom, 0, (1<<32)-1).Reply()
	if err != nil || prop.ValueLen == 0 {
		return ""
	}
	return string(prop.Value)
}

func x11RawProp(conn *xgb.Conn, win xproto.Window, atomName, typeName string) []byte {
	atom, err := internAtom(conn, atomName)
	if err != nil {
		return nil
	}
	typeAtom, err := internAtom(conn, typeName)
	if err != nil {
		return nil
	}
	prop, err := xproto.GetProperty(conn, false, win, atom, typeAtom, 0, (1<<32)-1).Reply()
	if err != nil {
		return nil
	}
	return prop.Value
}

func splitNull(b []byte) []string {
	var parts []string
	start := 0
	for i, c := range b {
		if c == 0 {
			if i > start {
				parts = append(parts, string(b[start:i]))
			}
			start = i + 1
		}
	}
	if start < len(b) {
		parts = append(parts, string(b[start:]))
	}
	return parts
}
