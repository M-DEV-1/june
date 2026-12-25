package recorder

import (
	"context"
	"testing"
	"time"

	"june/internal/db/dbtest"
)

// Everything a recording writes is dated when the meeting happened, on the first filing and on a later one.
func TestFileMinutesDatesTheMeeting(t *testing.T) {
	ctx := context.Background()
	store := dbtest.Open(t)
	r := &Recorder{store: store}
	dir, started := t.TempDir(), time.Date(2020, 3, 2, 10, 0, 0, 0, time.UTC)
	for _, text := range []string{"# Sync\n\n## Action items\n\n- **Orla** — send the plan\n", "# Sync again\n"} {
		r.fileMinutes(ctx, dir, text, started, started.Add(time.Hour))
		notes, err := store.GetNotes(ctx)
		if err != nil || len(notes) != 2 {
			t.Fatalf("notes = %v, %v", notes, err)
		}
		for _, n := range notes {
			if !n.CreatedAt.Equal(started) {
				t.Errorf("%s note dated %v, want %v", n.Kind, n.CreatedAt, started)
			}
		}
	}
}
