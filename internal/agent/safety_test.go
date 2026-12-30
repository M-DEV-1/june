package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"june/internal/act"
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

// A click whose place or window cannot be read never goes to the pointer.
func TestClick_RefusesWhatItCannotPlace(t *testing.T) {
	gone := errors.New("gone")
	for name, lose := range map[string]func(a *Agent){
		"place": func(a *Agent) {
			a.extents = func(context.Context, string) (int, int, int, int, error) { return 0, 0, 0, 0, gone }
		},
		"window": func(a *Agent) {
			a.observe = func(context.Context) (string, string, []act.Node, error) { return "", "", nil, gone }
		},
	} {
		for _, args := range []map[string]any{
			{"n": float64(1)},
			{"n": float64(1), "button": "right"},
			{"n": float64(1), "then": []any{map[string]any{"n": float64(1)}}},
		} {
			a, _ := actingAgent(t)
			a.executeTool(context.Background(), "observe_screen", map[string]any{})
			a.doAction = func(context.Context, string) (string, error) { return "", errors.New("no action") }
			lose(a)
			args["commits"] = "nothing"
			if got := a.executeTool(context.Background(), "click", args); strings.HasPrefix(got, "clicked") || strings.HasPrefix(got, "tapped") || strings.HasPrefix(got, "right-clicked") {
				t.Errorf("%s lost, %v: %q", name, args, got)
			}
		}
	}
}
