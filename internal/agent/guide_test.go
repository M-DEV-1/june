package agent

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"june/internal/act"
	"june/internal/tracker"
)

func TestPointAtWait(t *testing.T) {
	oldPoll, oldTimeout := guidePoll, guideTimeout
	guidePoll, guideTimeout = time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { guidePoll, guideTimeout = oldPoll, oldTimeout })

	save := act.Node{Role: "push button", Label: "Save", X: 10, Y: 20, W: 80, H: 30, Showing: true, Ref: "r-save"}
	other := act.Node{Role: "link", Label: "Help", X: 1, Y: 1, W: 9, H: 9, Showing: true, Ref: "r-help"}
	moved, renamed := save, save
	moved.Y, renamed.Label = 90, "Saved"

	for _, tc := range []struct {
		name  string
		after []act.Node
		stop  bool
		want  string
		rings []int
	}{
		{name: "pressed", after: []act.Node{renamed, other}, want: `acted: [1] push button "Save" is now labelled "Saved"`, rings: []int{20}},
		{name: "vanished", after: []act.Node{other}, want: "acted:", rings: []int{20}},
		{name: "something else", after: []act.Node{save}, want: "changed:", rings: []int{20}},
		{name: "nothing", after: []act.Node{save, other}, want: "nothing:", rings: []int{20}},
		{name: "moved", after: []act.Node{moved, other}, want: "nothing:", rings: []int{20, 90}},
		{name: "stopped", stop: true, want: "stopped waiting", rings: []int{20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := observingAgent(t)
			var mu sync.Mutex
			nodes, rings, up := []act.Node{save, other}, []int(nil), false
			a.observe = func(context.Context) (string, string, []act.Node, error) {
				mu.Lock()
				defer mu.Unlock()
				return "editor", "notes", slices.Clone(nodes), nil
			}
			a.verify = func(ctx context.Context, ref, role, label string, x, y, w, h int) error {
				_, _, now, _ := a.observe(ctx)
				for _, n := range now {
					if n.Ref == ref {
						return tracker.VerifyAgainst(n.Role, n.Label, role, label)
					}
				}
				return context.Canceled
			}
			a.focused = func(context.Context, string) (bool, error) { return false, nil }
			shown := make(chan struct{}, 1)
			a.Hold = func(x, y, w, h int, label string) error {
				mu.Lock()
				defer mu.Unlock()
				if up = w > 0; up {
					rings = append(rings, y)
					select {
					case shown <- struct{}{}:
					default:
					}
				}
				return nil
			}
			a.executeTool(context.Background(), "observe_screen", nil)
			result := make(chan string)
			go func() {
				result <- a.executeTool(context.Background(), "point_at", map[string]any{"n": 1.0, "wait": true})
			}()
			<-shown
			if tc.stop {
				a.stopWalk()
			} else {
				mu.Lock()
				nodes = tc.after
				mu.Unlock()
			}
			if got := <-result; !strings.HasPrefix(got, tc.want) {
				t.Errorf("result = %q, want prefix %q", got, tc.want)
			}
			if up || !slices.Equal(rings, tc.rings) {
				t.Errorf("ring up = %v, rings at y = %v, want %v and down", up, rings, tc.rings)
			}
		})
	}
}
