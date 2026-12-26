package agent

import (
	"context"
	"strings"
	"testing"
	"time"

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
