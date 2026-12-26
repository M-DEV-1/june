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

// xTurn is held by the one X read running, so a server that never answers holds one goroutine and no more. It also guards xConn.
var (
	xTurn = make(chan struct{}, 1)
	xConn *xgb.Conn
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
			xConn = conn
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

// xWindow is one window as X reports it, its rectangle in root window coordinates. id is 0 for no window.
type xWindow struct {
	id   xproto.Window
	app  string
	name string
	rect image.Rectangle
}

// xActivity names the window in front over X, "Unknown" when none is. Input: whether to look behind June's own window when that is in front.
func xActivity(pastJune bool) (*Activity, error) {
	w, err := withX(xTimeout, func(conn *xgb.Conn) (xWindow, error) { return xFront(conn, pastJune) })
	if err != nil {
		return nil, err
	}
	return Normalize(w.app, w.name), nil
}

// xFront reads the window in front. Input: the connection, and whether to pass over June's own windows to the one highest behind them. Output: the window, the zero one when none is in front, or an error when X did not answer.
func xFront(conn *xgb.Conn, pastJune bool) (xWindow, error) {
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	active, err := xNumbers(conn, root, "_NET_ACTIVE_WINDOW")
	if err != nil || len(active) == 0 || active[0] == 0 {
		return xWindow{}, err
	}
	front := readXWindow(conn, root, xproto.Window(active[0]))
	if !pastJune || !IsJuneWindow(front.app, front.name) {
		return front, nil
	}
	showing, err := xShowing(conn)
	if err != nil {
		return xWindow{}, err
	}
	for _, w := range showing {
		if !IsJuneWindow(w.app, w.name) {
			return w, nil
		}
	}
	return xWindow{}, nil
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

// readXWindow reads one window's application (WM_CLASS), title and rectangle, each left empty when the window does not answer.
func readXWindow(conn *xgb.Conn, root, win xproto.Window) xWindow {
	w := xWindow{id: win, name: x11StringProp(conn, win, "_NET_WM_NAME", "UTF8_STRING")}
	if w.name == "" {
		w.name = x11StringProp(conn, win, "WM_NAME", "STRING")
	}
	// WM_CLASS is two null-terminated strings: instance\0class\0
	if parts := splitNull(x11RawProp(conn, win, "WM_CLASS", "STRING")); len(parts) > 0 {
		w.app = parts[min(1, len(parts)-1)]
	}
	size, err := xproto.GetGeometry(conn, xproto.Drawable(win)).Reply()
	if err != nil {
		return w
	}
	at, err := xproto.TranslateCoordinates(conn, win, root, 0, 0).Reply()
	if err != nil {
		return w
	}
	w.rect = image.Rect(0, 0, int(size.Width), int(size.Height)).Add(image.Pt(int(at.DstX), int(at.DstY)))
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
	w, err := withX(xTimeout, func(conn *xgb.Conn) (xWindow, error) { return xFront(conn, true) })
	if err != nil || w.rect.Empty() {
		return "", image.Rectangle{}, false
	}
	d, _ := deskNow()
	return w.app, atShotScale(w.rect, shotScale(shotWidth, d.screen.W)), true
}

func internAtom(conn *xgb.Conn, name string) (xproto.Atom, error) {
	reply, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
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
