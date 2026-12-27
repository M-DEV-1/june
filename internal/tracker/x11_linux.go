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
	xLastUsed uintptr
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
		_, _ = withX(xTimeout, func(now *xgb.Conn) (deskWindow, error) {
			if now != conn || change.Atom != xAtoms["_NET_ACTIVE_WINDOW"] {
				return deskWindow{}, nil
			}
			return xFront(conn, false)
		})
	}
}

// xActivity names the window in front over X, "Unknown" when none is. Input: whether to look behind June's own window when that is in front.
func xActivity(pastJune bool) (*Activity, error) {
	w, err := withX(xTimeout, func(conn *xgb.Conn) (deskWindow, error) { return xFront(conn, pastJune) })
	if err != nil {
		return nil, err
	}
	return Normalize(w.app, w.name), nil
}

// xFront reads the window in front. A helper, such as a small bar kept on top, is passed over for the window the user works in, unless that helper is off limits. Input: the connection, and whether to pass over June's own windows as well. Output: the window, joined with the one it is a dialog of; the zero one when none is in front; or an error when X did not answer.
func xFront(conn *xgb.Conn, pastJune bool) (deskWindow, error) {
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	active, err := xNumbers(conn, root, "_NET_ACTIVE_WINDOW")
	if err != nil || len(active) == 0 || active[0] == 0 {
		return deskWindow{}, err
	}
	front := readXWindow(conn, root, xproto.Window(active[0]))
	switch june := IsJuneWindow(front.app, front.name); {
	case june && !pastJune:
		return front, nil
	case june, front.helper && offLimits(front.app, front.name) == "":
		showing, err := xShowing(conn)
		if err != nil {
			return deskWindow{}, err
		}
		front = lastUsed(showing, xLastUsed)
	default:
		xLastUsed = front.id
	}
	if front.parent != 0 {
		front = withParent(front, readXWindow(conn, root, xproto.Window(front.parent)))
	}
	return front, nil
}

// xFullScreen reports whether the window in front fills the screen. A native Wayland window is not on X, so it is never reported.
func xFullScreen() bool {
	full, err := withX(xTimeout, func(conn *xgb.Conn) (bool, error) {
		active, err := xNumbers(conn, xproto.Setup(conn).DefaultScreen(conn).Root, "_NET_ACTIVE_WINDOW")
		if err != nil || len(active) == 0 || active[0] == 0 {
			return false, err
		}
		atom, err := internAtom(conn, "_NET_WM_STATE_FULLSCREEN")
		// A window that has just closed answers with an error, and fills nothing.
		state, _ := xNumbers(conn, xproto.Window(active[0]), "_NET_WM_STATE")
		return slices.Contains(state, uint32(atom)), err
	})
	return err == nil && full
}

func init() { fullScreen = xFullScreen }

// lastUsed picks the window the user was in before June or a helper came to the front. Input: the windows showing, the top one first, and the one last seen in front. Output: that window while it still shows, else the highest one that is not kept on top, else the zero one.
func lastUsed(showing []deskWindow, last uintptr) deskWindow {
	next := deskWindow{}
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

// xPictured applies mayPicture to the window in front over X.
func xPictured() (string, image.Rectangle, error) {
	type desktop struct {
		front   deskWindow
		showing []deskWindow
	}
	d, err := withX(xTimeout, func(conn *xgb.Conn) (d desktop, err error) {
		if d.front, err = xFront(conn, true); err == nil {
			d.showing, err = xShowing(conn)
		}
		return d, err
	})
	if err != nil {
		return "", image.Rectangle{}, errFrontUnknown
	}
	return mayPicture(d.front, d.showing)
}

// xShowing lists the windows open on the current workspace and not minimised, the top one first, without panels and the desktop.
func xShowing(conn *xgb.Conn) ([]deskWindow, error) {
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
	var showing []deskWindow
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

// overlayInstance is the instance half of the WM_CLASS that OVERLAY_WM_CLASS_INSTANCE in app/src-tauri/src/lib.rs gives the window June draws on.
const overlayInstance = "june-overlay"

// xPid is the process a window says it belongs to, 0 when it does not.
func xPid(conn *xgb.Conn, win xproto.Window) uint32 {
	pid, _ := xNumbers(conn, win, "_NET_WM_PID")
	return append(pid, 0)[0]
}

// readXWindow reads one window, leaving empty what the window does not answer.
func readXWindow(conn *xgb.Conn, root, win xproto.Window) deskWindow {
	readName := func() string {
		if name := x11StringProp(conn, win, "_NET_WM_NAME", "UTF8_STRING"); name != "" {
			return name
		}
		return x11StringProp(conn, win, "WM_NAME", "STRING")
	}
	w := deskWindow{id: uintptr(win), name: readName()}
	// WM_CLASS is two null-terminated strings: instance\0class\0
	if parts := splitNull(x11RawProp(conn, win, "WM_CLASS", "STRING")); len(parts) > 0 {
		w.app = parts[min(1, len(parts)-1)]
		w.overlay = parts[0] == overlayInstance
	}
	if chromiumApp.MatchString(w.app) {
		w.pid = xPid(conn, win)
		w.name = privateLooks.title(w.app, windowID{w.pid, win}, w.name, readName)
	}
	// Only a dialog names a parent. The root window stands for "every window of the program", which is no parent to picture.
	if parent, _ := xNumbers(conn, win, "WM_TRANSIENT_FOR"); len(parent) > 0 && parent[0] != uint32(root) && parent[0] != uint32(win) {
		w.parent = uintptr(parent[0])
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
