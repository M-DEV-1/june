package util

import (
	"os"
	"testing"
)

// In a test binary, every way to the desktop is pointed at nothing before any test runs, so no test, and no program a test starts, can see the owner's screen, type, listen or play a sound. A test that needs the real desktop runs only with JUNE_REAL_DESKTOP=1.
func init() {
	if !testing.Testing() || os.Getenv("JUNE_REAL_DESKTOP") == "1" {
		return
	}
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_SESSION_TYPE", "SWAYSOCK", "HYPRLAND_INSTANCE_SIGNATURE", "AT_SPI_BUS_ADDRESS", "PULSE_SERVER", "PIPEWIRE_REMOTE", "PIPEWIRE_RUNTIME_DIR"} {
		os.Unsetenv(name)
	}
	// These two are set rather than cleared, since an unset bus address falls back to the socket in /run/user.
	os.Setenv("XDG_RUNTIME_DIR", "/nonexistent")
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
}
