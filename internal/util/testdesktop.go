package util

import (
	"errors"
	"os"
	"testing"
)

// ErrDesktopOff is what a way to the desktop returns in a test binary.
var ErrDesktopOff = errors.New("no real desktop in tests; set JUNE_REAL_DESKTOP=1")

// DesktopOff reports whether this is a test binary that must not see, hear or act on the owner's desktop, which every test is unless it runs with JUNE_REAL_DESKTOP=1.
func DesktopOff() bool {
	return testing.Testing() && os.Getenv("JUNE_REAL_DESKTOP") != "1"
}
