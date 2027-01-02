package browser

import (
	"context"
	"fmt"
	"strings"

	"june/internal/input"
)

// namedKeys are the keys that have a name rather than a character, by the names input.KeyNames gives them: the DevTools name, the key code and the text the key enters.
var namedKeys = map[string]struct {
	key  string
	code int
	text string
}{
	"enter": {"Enter", 13, "\r"}, "return": {"Enter", 13, "\r"}, "tab": {"Tab", 9, ""}, "escape": {"Escape", 27, ""}, "esc": {"Escape", 27, ""},
	"backspace": {"Backspace", 8, ""}, "delete": {"Delete", 46, ""}, "space": {" ", 32, " "},
	"up": {"ArrowUp", 38, ""}, "down": {"ArrowDown", 40, ""}, "left": {"ArrowLeft", 37, ""}, "right": {"ArrowRight", 39, ""},
	"home": {"Home", 36, ""}, "end": {"End", 35, ""}, "pageup": {"PageUp", 33, ""}, "pagedown": {"PageDown", 34, ""},
}

// modifierBits are the DevTools bits for the keys held with another.
var modifierBits = map[string]int{"alt": 1, "ctrl": 2, "shift": 8}

// PressKey presses one key or chord on the page, written like Enter, Shift+Tab or Ctrl+A.
func (t *Tab) PressKey(ctx context.Context, keys string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	names, written := input.KeyNames(keys), keys[strings.LastIndex(keys, "+")+1:]
	last, held := len(names)-1, 0
	for _, m := range names[:last] {
		bit := modifierBits[m]
		if bit == 0 {
			return fmt.Errorf("there is no key called %q", m)
		}
		held |= bit
	}
	k, ok := namedKeys[names[last]]
	if !ok {
		// A space or a line break presses keys that have a name, and the gate knows them by it.
		if len([]rune(written)) != 1 || written <= " " {
			return fmt.Errorf("there is no key called %q", written)
		}
		k.key, k.code, k.text = written, int(strings.ToUpper(written)[0]), written
	}
	params := map[string]any{"type": "keyDown", "key": k.key, "windowsVirtualKeyCode": k.code, "modifiers": held}
	if held&^modifierBits["shift"] == 0 && k.text != "" {
		params["text"] = k.text
	}
	if held == modifierBits["ctrl"] && names[last] == "a" {
		params["commands"] = []string{"selectAll"}
	}
	if err := t.act(ctx, "Input.dispatchKeyEvent", params, nil); err != nil {
		return err
	}
	err := t.act(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": k.key, "windowsVirtualKeyCode": k.code, "modifiers": held}, nil)
	t.loaded(ctx)
	return err
}
