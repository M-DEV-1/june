//go:build linux

package tracker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

type linuxTracker struct {
	getActive func() (*Activity, error)
}

// backend identifies the active-window detection strategy chosen for this session.
type backend int

const (
	backendNone backend = iota
	backendSway
	backendHypr
	backendATSPI
	backendX11
)

// selectBackend picks a strategy from session capabilities. AT-SPI takes priority over X11 on Wayland because XWayland's _NET_ACTIVE_WINDOW reports 0x0 for native Wayland windows, making X11 useless there. On native X11, X11 is preferred.
func selectBackend(haveSway, haveHypr, wayland, haveX11 bool) backend {
	switch {
	case haveSway:
		return backendSway
	case haveHypr:
		return backendHypr
	case wayland:
		return backendATSPI
	case haveX11:
		return backendX11
	default:
		return backendNone
	}
}

// sessionBackend picks the strategy for the desktop this process runs in.
func sessionBackend() backend {
	haveSway := false
	if sock := os.Getenv("SWAYSOCK"); sock != "" {
		if _, err := os.Stat(sock); err == nil {
			haveSway = true
		}
	}
	haveHypr := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != ""
	wayland := os.Getenv("XDG_SESSION_TYPE") == "wayland" || os.Getenv("WAYLAND_DISPLAY") != ""
	haveX11 := os.Getenv("XDG_SESSION_TYPE") == "x11" || os.Getenv("DISPLAY") != ""
	return selectBackend(haveSway, haveHypr, wayland, haveX11)
}

func New() (Tracker, error) {
	t := &linuxTracker{}

	// Coax GTK3/Qt/VTE apps into exposing their accessibility trees.
	enableATSPI()

	switch sessionBackend() {
	case backendSway:
		t.getActive = t.swayWindow
		return t, nil
	case backendHypr:
		t.getActive = t.hyprWindow
		return t, nil
	case backendATSPI:
		t.getActive = t.atspiWindow
		return t, nil
	case backendX11:
		t.getActive = func() (*Activity, error) { return xActivity(false) }
		windowBehindJune = func() (*Activity, error) { return xActivity(true) }
		return t, nil
	}

	t.getActive = func() (*Activity, error) {
		return Normalize("Unknown", "Unknown"), nil
	}
	return t, nil
}

// atspiWindow reports the focused window via AT-SPI over D-Bus — the only pure-Go path that sees native Wayland windows on GNOME/KDE. Output: the window, "Unknown" when none is in front, or an error when the accessibility bus is unavailable.
func (t *linuxTracker) atspiWindow() (*Activity, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()

	app, title := atspiActiveWindow(ctx)
	if app == "" && title == "" && !accessibilityUp() {
		return nil, errors.New("the accessibility bus is not reachable")
	}
	return Normalize(unframed(app, title)), nil
}

func (t *linuxTracker) GetActiveWindow() (*Activity, error) {
	return t.getActive()
}

// swayWindow names the window sway has in focus.
func (t *linuxTracker) swayWindow() (*Activity, error) {
	node, err := swayFront()
	if node == nil || err != nil {
		return Normalize("Unknown", "Unknown"), nil
	}
	app := node.AppID
	if app == "" {
		app = node.WindowProperties.Class
	}
	return Normalize(app, privateLooks.title(app, windowID{node.Pid, node.ID}, node.Name, func() string {
		if now, _ := swayFront(); now != nil && now.ID == node.ID {
			return now.Name
		}
		return ""
	})), nil
}

// swayFront reads the node sway has in focus, nil when there is none.
func swayFront() (*swayNode, error) {
	sock := os.Getenv("SWAYSOCK")
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	// sway IPC framing: magic(6) + len(4 LE) + type(4 LE) + payload
	const magic = "i3-ipc"
	const msgGetTree = uint32(4)
	msg := make([]byte, 6+4+4)
	copy(msg[0:], magic)
	binary.LittleEndian.PutUint32(msg[6:], 0) // payload length = 0
	binary.LittleEndian.PutUint32(msg[10:], msgGetTree)

	if _, err := conn.Write(msg); err != nil {
		return nil, err
	}

	header := make([]byte, 14)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, err
	}
	bodyLen := binary.LittleEndian.Uint32(header[6:10])
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, err
	}

	return findFocusedSwayNode(body), nil
}

type swayNode struct {
	ID               int64  `json:"id"`
	Pid              uint32 `json:"pid"`
	Focused          bool   `json:"focused"`
	Name             string `json:"name"`
	AppID            string `json:"app_id"`
	WindowProperties struct {
		Class string `json:"class"`
	} `json:"window_properties"`
	Nodes         []swayNode `json:"nodes"`
	FloatingNodes []swayNode `json:"floating_nodes"`
}

func findFocusedSwayNode(data []byte) *swayNode {
	var root swayNode
	if err := json.Unmarshal(data, &root); err != nil {
		return nil
	}
	return walkSwayNodes(&root)
}

func walkSwayNodes(n *swayNode) *swayNode {
	if n.Focused {
		return n
	}
	for i := range n.Nodes {
		if found := walkSwayNodes(&n.Nodes[i]); found != nil {
			return found
		}
	}
	for i := range n.FloatingNodes {
		if found := walkSwayNodes(&n.FloatingNodes[i]); found != nil {
			return found
		}
	}
	return nil
}

// hyprSocketTimeout bounds the dial and the whole exchange with Hyprland's IPC socket, which answers in well under a millisecond when it answers at all.
const hyprSocketTimeout = time.Second

// hyprWindow names the window Hyprland has in focus.
func (t *linuxTracker) hyprWindow() (*Activity, error) {
	win, err := hyprFront()
	if err != nil {
		return Normalize("Unknown", "Unknown"), nil
	}
	return Normalize(win.Class, privateLooks.title(win.Class, windowID{win.Pid, win.Address}, win.Title, func() string {
		if now, _ := hyprFront(); now.Address == win.Address {
			return now.Title
		}
		return ""
	})), nil
}

type hyprClient struct {
	Address string `json:"address"`
	Pid     uint32 `json:"pid"`
	Class   string `json:"class"`
	Title   string `json:"title"`
}

// hyprFront queries the active window via Hyprland's IPC socket.
func hyprFront() (win hyprClient, err error) {
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	sockPath := fmt.Sprintf("/tmp/hypr/%s/.socket.sock", sig)
	if _, err := os.Stat(sockPath); err != nil {
		// newer hyprland may use XDG_RUNTIME_DIR
		runtime := os.Getenv("XDG_RUNTIME_DIR")
		sockPath = fmt.Sprintf("%s/hypr/%s/.socket.sock", runtime, sig)
	}

	conn, err := net.DialTimeout("unix", sockPath, hyprSocketTimeout)
	if err != nil {
		return win, err
	}
	defer conn.Close()
	// The tracker samples on a fixed interval, so a compositor that stops answering must cost one missed sample, not a hung loop.
	_ = conn.SetDeadline(time.Now().Add(hyprSocketTimeout))

	if _, err := conn.Write([]byte("j/activewindow")); err != nil {
		return win, err
	}

	data, err := io.ReadAll(conn)
	if err != nil {
		return win, err
	}

	return win, json.Unmarshal(data, &win)
}
