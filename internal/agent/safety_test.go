package agent

import (
	"testing"
)

func TestEntersText(t *testing.T) {
	for _, k := range []string{"a", "7", "space", "Shift+A", "minus", "Ctrl+V", "ctrl+shift+v", "Shift+Insert"} {
		if !entersText(k) {
			t.Errorf("entersText(%q) = false", k)
		}
	}
	for _, k := range []string{"Tab", "Shift+Tab", "Escape", "Enter", "Left", "Page_Down", "Home", "Backspace", "Ctrl+L", "Alt+Tab", "Ctrl+A", "F5"} {
		if entersText(k) {
			t.Errorf("entersText(%q) = true", k)
		}
	}
}
