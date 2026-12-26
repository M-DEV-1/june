package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"june/internal/browser"
	"june/internal/tracker"
)

// TestKeysGoTo_RefusedWhilePaused checks that no keys are sent while June may not read which control would get them.
func TestKeysGoTo_RefusedWhilePaused(t *testing.T) {
	d := tracker.NewDaemon(nil, time.Second, time.Second, nil, nil)
	d.Pause()
	t.Cleanup(d.Resume)
	if _, refused := (&Agent{}).keysGoTo(context.Background(), true); !strings.Contains(refused, "paused") {
		t.Errorf("keysGoTo while paused = %q, want a refusal saying June is paused", refused)
	}
}

// TestActs_RefusedWhilePaused checks that every tool that acts on the owner's screen is refused while June is paused, and that a job on a page of June's own browser is neither refused nor held.
func TestActs_RefusedWhilePaused(t *testing.T) {
	d := tracker.NewDaemon(nil, time.Second, time.Second, nil, nil)
	d.Pause()
	t.Cleanup(d.Resume)
	a := &Agent{}
	onScreen := a.NewScreenScope(context.Background(), "a goal", "", false)
	a.Browser = browser.New(t.TempDir())
	onPage := a.NewScreenScope(t.Context(), "a goal", "", false)
	for name := range screenActions {
		if got := a.executeTool(onScreen, name, map[string]any{"commits": "nothing"}); got != toolError(tracker.ErrPaused.Error()) {
			t.Errorf("%s while paused = %q, want the refusal that says June is paused", name, got)
		}
		if got := a.screenRefused(onPage, name); got != "" {
			t.Errorf("%s on June's own page is refused: %q", name, got)
		}
	}
	if !a.ScreenPaused(onScreen) || a.ScreenPaused(onPage) {
		t.Error("want a job on the owner's screen held, and one on June's own page not")
	}
}
