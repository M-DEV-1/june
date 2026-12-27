package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"june/internal/act"
	"june/internal/tracker"
)

// Both tools take a window by its words, leave the front one to the call without any, and name the rest.
func TestLookAndObserve_AnyOpenWindow(t *testing.T) {
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "FAKE_API_KEY")
	a.windows = func(context.Context) ([]tracker.OpenWindow, error) {
		return []tracker.OpenWindow{
			{ID: 1, App: "Terminal", Title: "build", Front: true, Screen: 1, Seen: 1},
			{ID: 2, App: "brave-browser", Title: "Garden ideas - Brave", Screen: 2, Seen: 0.6},
			{ID: 3, App: "Editor", Title: "garden notes.txt", Screen: 1},
		}, nil
	}
	shot := func(at string) (tracker.Capture, error) {
		return tracker.Capture{Data: []byte(at), Mime: "image/jpeg", W: 10, H: 10, Scale: 1}, nil
	}
	list := func(at string) (string, string, []act.Node, error) {
		return at, at, []act.Node{{Role: "push button", Label: at, W: 9, H: 9, Showing: true}}, nil
	}
	a.capture = func(context.Context) (tracker.Capture, error) { return shot("front") }
	a.observe = func(context.Context) (string, string, []act.Node, error) { return list("front") }
	a.captureWindow = func(_ context.Context, w tracker.OpenWindow) (tracker.Capture, error) {
		if w.ID == 3 {
			return tracker.Capture{}, errors.New("nothing of that window can be seen now")
		}
		return shot("other")
	}
	a.observeWindow = func(context.Context, tracker.OpenWindow) (string, string, []act.Node, error) { return list("other") }
	for _, c := range []struct {
		words, from string
		hears       []string
	}{
		{"", "front", []string{`This window: "build"`, `- "Garden ideas - Brave" (brave-browser), screen 2, 60% in view`}},
		{"terminal", "front", []string{`This window: "build"`}},
		{"brave garden", "other", []string{`This window: "Garden ideas`, "open_app brings", "[quoted]", `- "build" (Terminal), screen 1, in front`}},
		{"notes.txt", "", []string{"error:", "nothing of that window can be seen", `This window: "garden notes.txt"`, "open_app brings", "[quoted]", `- "build"`}},
		{"garden spreadsheet", "", []string{"error:", `no open window is called "garden spreadsheet"`, `- "build"`, "Garden ideas"}},
		{"garden", "", []string{"error:", "more than one", `"Garden ideas - Brave" (brave-browser), screen 2`, `"garden notes.txt" (Editor), screen 1`}},
		{"build screen 1", "front", []string{`This window: "build"`}},
		{"spreadsheet", "", []string{"error:", `no open window is called "spreadsheet"`, `- "build"`, "Garden ideas"}},
	} {
		ctx := withAskLookState(context.Background())
		got := a.executeTool(ctx, "look", map[string]any{"window": c.words})
		for _, want := range c.hears {
			if !strings.Contains(got, want) {
				t.Errorf("look at %q = %q, want %q in it", c.words, got, want)
			}
		}
		if seen, _ := takeLook(ctx); string(seen.Data) != c.from {
			t.Errorf("look at %q took %q, want %q", c.words, seen.Data, c.from)
		}
		if got := a.executeTool(ctx, "observe_screen", map[string]any{"window": c.words}); c.from != "" && (!strings.Contains(got, c.from+" · ") || !strings.Contains(got, c.hears[0])) {
			t.Errorf("observe_screen of %q = %q", c.words, got)
		}
	}
}

// A desk that cannot say which windows show is not reported as one where none does.
func TestWindowsNote_UnknownIsNotHidden(t *testing.T) {
	note := windowsNote([]tracker.OpenWindow{{ID: 1, App: "Terminal", Title: "build", Front: true, Unsure: true}, {ID: 2, App: "Browser", Title: "Page", Unsure: true}}, 1)
	if strings.Contains(note, "covered") || strings.Contains(note, "in view") || !strings.Contains(note, "older than June") {
		t.Errorf("note = %q", note)
	}
}
