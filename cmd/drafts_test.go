package cmd

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"june/internal/actjob"
	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/inbox"
)

// heldScreen is a job's executor whose owner can pause June, and which counts what was typed.
type heldScreen struct {
	paused atomic.Bool
	typed  atomic.Int64
}

func (h *heldScreen) ScreenPaused(context.Context) bool { return h.paused.Load() }

func (h *heldScreen) ExecuteAskTool(_ context.Context, name string, _ map[string]any) string {
	switch name {
	case "type_text":
		h.typed.Add(1)
	case "wait_for":
		return `true: there`
	}
	return "ok"
}

// TestAPausedSendWaitsForANewPress checks that a draft whose sending is held by a pause goes back to the owner as not sent, stays unsent when June is resumed, and is sent once on the next press.
func TestAPausedSendWaitsForANewPress(t *testing.T) {
	ctx, store, screen := t.Context(), dbtest.Open(t), &heldScreen{}
	drafts := &inbox.Service{Store: store, Changed: func() {}}
	model := func(context.Context, string) (string, actjob.Usage, error) {
		return `{"tool":"type_text","args":{"text":"Fine","enter":true},"expect":{"kind":"item_present","value":"Fine"}}`, actjob.Usage{}, nil
	}
	jobs := actjob.New(store, screen, map[string]actjob.Model{"default": model}, "default", func(ev actjob.Event) { go tellDrafts(ctx, drafts, ev) })
	drafts.Start = func(ctx context.Context, d db.Draft) (string, error) {
		return jobs.Start(ctx, inbox.SendGoal(d), actjob.Opts{Budget: actjob.Budget{Steps: 1}})
	}
	drafts.Stop = func(d db.Draft) bool { _ = jobs.Stop(d.Job); return screen.typed.Load() > 0 }
	if err := store.AddDraft(ctx, db.Draft{Place: "chat.example", Chat: "Arjun", Message: "review it", Want: "a review", State: db.DraftQueued}); err != nil {
		t.Fatal(err)
	}
	draft := func() db.Draft {
		found, err := store.Drafts(ctx, "place = ?", "chat.example")
		if err != nil || len(found) != 1 {
			t.Fatal(found, err)
		}
		return found[0]
	}
	d := draft()
	d.State, d.Reply = db.DraftReady, "Fine"
	if err := store.MoveDraft(ctx, d, db.DraftQueued); err != nil {
		t.Fatal(err)
	}
	settled := func() db.Draft {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if d := draft(); d.State != db.DraftSending {
				return d
			}
		}
		t.Fatal("the draft is still being sent")
		return db.Draft{}
	}
	screen.paused.Store(true)
	if err := drafts.Act(ctx, d.ID, "send", "Fine"); err != nil {
		t.Fatal(err)
	}
	if d := settled(); d.State != db.DraftReady || !strings.Contains(d.Note, "did not send") || !strings.Contains(d.Note, "Press Send again") {
		t.Errorf("a held send left %+v, want it ready and asking for a new press", d)
	}
	screen.paused.Store(false)
	time.Sleep(600 * time.Millisecond)
	if n := screen.typed.Load(); n != 0 {
		t.Fatalf("typed %d times after June was resumed, without a new press", n)
	}
	if err := drafts.Act(ctx, d.ID, "send", "Fine"); err != nil {
		t.Fatal(err)
	}
	if settled(); screen.typed.Load() != 1 {
		t.Errorf("typed %d times on the new press, want once", screen.typed.Load())
	}
}
