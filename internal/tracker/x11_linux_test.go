//go:build linux

package tracker

import (
	"fmt"
	"net"
	"os"
	"testing"
	"time"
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
