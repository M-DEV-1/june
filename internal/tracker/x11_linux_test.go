//go:build linux

package tracker

import (
	"fmt"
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
