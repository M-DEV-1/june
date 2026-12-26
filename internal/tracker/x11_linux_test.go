//go:build linux

package tracker

import (
	"fmt"
	"image"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
)

// TestDialX_FindsTheServerWithoutItsSocketFile checks that a server listening only on the abstract socket is still reached.
func TestDialX_FindsTheServerWithoutItsSocketFile(t *testing.T) {
	display := fmt.Sprintf(":%d", 100000+os.Getpid())
	server, err := net.Listen("unix", "@/tmp/.X11-unix/X"+display[1:])
	if err != nil {
		t.Skipf("no abstract sockets here: %v", err)
	}
	defer server.Close()
	reached := make(chan struct{})
	go func() {
		if c, err := server.Accept(); err == nil {
			c.Close()
			close(reached)
		}
	}()
	t.Setenv("DISPLAY", display+".0")
	if conn, err := dialX(); err == nil {
		conn.Close()
	}
	select {
	case <-reached:
	case <-time.After(time.Second):
		t.Error("dialX never tried the abstract socket")
	}
}

// TestWithX_AStuckServerHoldsOneGoroutine checks that reads of an X server that accepts and never answers all come back, and do not pile up.
func TestWithX_AStuckServerHoldsOneGoroutine(t *testing.T) {
	display := fmt.Sprintf(":%d", 200000+os.Getpid())
	server, err := net.Listen("unix", "@/tmp/.X11-unix/X"+display[1:])
	if err != nil {
		t.Skipf("no abstract sockets here: %v", err)
	}
	dialled := make(chan net.Conn, 100)
	go func() {
		for {
			c, err := server.Accept()
			if err != nil {
				return
			}
			dialled <- c
		}
	}()
	t.Setenv("DISPLAY", display)
	for range 5 {
		if _, err := withX(20*time.Millisecond, func(*xgb.Conn) (int, error) { return 0, nil }); err != errXStuck {
			t.Fatalf("withX on a stuck server = %v, want %v", err, errXStuck)
		}
	}
	server.Close()
	if n := len(dialled); n != 1 {
		t.Errorf("%d reads were started on a stuck server, want 1", n)
	}
	// Hanging up lets the read that is held finish, so the next test starts with a free turn.
	(<-dialled).Close()
	xTurn <- struct{}{}
	<-xTurn
}

// TestLastUsed covers which window counts as the user's own when June or a helper is in front.
func TestLastUsed(t *testing.T) {
	june := deskWindow{id: 1, app: "june"}
	pip := deskWindow{id: 2, app: "Browser", above: true}
	bar := deskWindow{id: 3, app: "Dictation", helper: true}
	editor, terminal := deskWindow{id: 4, app: "Editor"}, deskWindow{id: 5, app: "Terminal"}
	showing := []deskWindow{june, pip, bar, editor, terminal}
	for _, c := range []struct {
		name string
		last uintptr
		want uintptr
	}{
		{"the last one in front wins over the stack", 5, 5},
		{"a window kept on top counts when it was the one used", 2, 2},
		{"unknown: the highest ordinary window", 0, 4},
		{"closed since: the highest ordinary window", 99, 4},
	} {
		if got := lastUsed(showing, c.last); got.id != c.want {
			t.Errorf("%s: got window %d, want %d", c.name, got.id, c.want)
		}
	}
}

// TestBlockedOver covers when a blocked application would be in a picture of the front window.
func TestBlockedOver(t *testing.T) {
	SetBlocklist([]string{"vault"})
	t.Cleanup(func() { SetBlocklist(nil) })
	parent := deskWindow{id: 1, app: "Editor", name: "main", rect: image.Rect(0, 0, 100, 100)}
	dialog := deskWindow{id: 2, app: "Portal", name: "Open", rect: image.Rect(50, 50, 150, 150), parent: 1}
	both := withParent(dialog, parent)
	if both.app != "Editor" || both.name != "main · Open" || both.rect != image.Rect(0, 0, 150, 150) {
		t.Fatalf("withParent = %+v, want the parent's application, both titles and both rectangles", both)
	}
	vault := func(r image.Rectangle) deskWindow { return deskWindow{id: 9, app: "Vault", rect: r} }
	inside, beside, corner := vault(image.Rect(10, 10, 40, 40)), vault(image.Rect(200, 0, 300, 100)), vault(image.Rect(110, 0, 140, 40))
	for _, c := range []struct {
		name    string
		front   deskWindow
		showing []deskWindow
		want    string
	}{
		{"on top of it", parent, []deskWindow{inside, parent}, "Vault"},
		{"hidden behind it", parent, []deskWindow{parent, inside}, ""},
		{"beside it", parent, []deskWindow{beside, parent}, ""},
		{"whole screen", deskWindow{}, []deskWindow{beside}, "Vault"},
		{"between a dialog and its parent", both, []deskWindow{dialog, inside, parent}, "Vault"},
		{"behind both, in the gap between them", both, []deskWindow{dialog, parent, corner}, "Vault"},
		{"behind both, covered", both, []deskWindow{dialog, parent, inside}, ""},
	} {
		if got := blockedOver(c.front, c.showing); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
