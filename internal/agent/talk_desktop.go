//go:build taskeval

package agent

import (
	"context"
	"errors"

	"june/internal/act"
	"june/internal/tracker"

	"google.golang.org/genai"
)

// Desktop is an invented screen for the talk evals: its open windows, the top one first, and what each shows and looks like.
type Desktop interface {
	WindowRaiser
	Front() (app, title string, nodes []act.Node)
	Picture() (tracker.Capture, error)
	Open() []tracker.OpenWindow
	ObserveWindow(id int64) (app, title string, nodes []act.Node, err error)
	CaptureWindow(id int64) (tracker.Capture, error)
}

// UseDesktop points every tool that reads or acts on the screen at d, starts no application, and turns web search off, so a talk eval never touches the machine it runs on.
func (a *Agent) UseDesktop(d Desktop) {
	node := func(ref string) act.Node {
		for _, w := range d.Open() {
			_, _, nodes, _ := d.ObserveWindow(w.ID)
			for _, n := range nodes {
				if n.Ref == ref {
					return n
				}
			}
		}
		return act.Node{}
	}
	a.raiser = d
	a.observe = func(context.Context) (string, string, []act.Node, error) {
		app, title, nodes := d.Front()
		return app, title, nodes, nil
	}
	a.capture = func(context.Context) (tracker.Capture, error) { return d.Picture() }
	a.windows = func(context.Context) ([]tracker.OpenWindow, error) { return d.Open(), nil }
	a.captureWindow = func(_ context.Context, w tracker.OpenWindow) (tracker.Capture, error) { return d.CaptureWindow(w.ID) }
	a.observeWindow = func(_ context.Context, w tracker.OpenWindow) (string, string, []act.Node, error) {
		return d.ObserveWindow(w.ID)
	}
	a.verify = func(_ context.Context, ref, role, label string, _, _, _, _ int) error {
		n := node(ref)
		return tracker.VerifyAgainst(n.Role, n.Label, role, label)
	}
	a.extents = func(_ context.Context, ref string) (int, int, int, int, error) {
		n := node(ref)
		if n.Ref == "" {
			return 0, 0, 0, 0, errors.New("no such element on screen")
		}
		return n.X, n.Y, n.W, n.H, nil
	}
	a.focused = func(context.Context, string) (bool, error) { return false, nil }
	a.doAction = func(context.Context, string) (string, error) { return "press", nil }
	a.scrollTo = func(context.Context, string) error { return nil }
	a.desktopEntries = func() map[string]string { return nil }
	a.launchApp = func(string) error { return errors.New("no such application") }
	a.webSearch = func(context.Context, string) (string, error) { return "", errors.New("the web cannot be reached") }
	a.webAsk = a.webSearch
	// Every turn of an eval is something the user has just said, which is what end_conversation asks for.
	a.ending.Store(true)
}

// OfferedTools is the tool list an ask on this agent sends the model.
func (a *Agent) OfferedTools() []*genai.Tool { return a.askTools() }
