package work

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/db"
)

// A failed job of June's counts among what needs the owner, says why in one plain sentence with the raw words behind the fold, and can be tried again before the page has been written about it: the same goal in the same project, going on from its branch.
func TestAFailedJobNeedsTheOwnerAndCanBeTriedAgain(t *testing.T) {
	now := time.Now()
	s := stepService(t, t.TempDir())
	raw := "exit status 1: fatal: raw-cause-9f3"
	if got := s.stopped(raw); got != jobStopped {
		t.Fatalf("with no reason known: %q", got)
	}
	s.Why = func(err error) string {
		if strings.Contains(err.Error(), "raw-cause") {
			return "The model's login has expired."
		}
		return ""
	}
	it := Item{ID: "job:code-9", Source: "job", State: NeedsYou, failed: true, Title: "Fix the export", Dir: "/w/ledger", Branch: "june/code-9", Question: s.stopped(raw), more: raw, left: true, LastAt: now}
	if it.Question != "The model's login has expired." || strings.Contains(it.Question, "raw-cause") {
		t.Fatalf("question %q", it.Question)
	}
	items := []Item{it}
	page := arrange(nil, nil, items, now)
	if !slices.Equal(page.Needs, []string{"job:code-9"}) || page.Parts[0].More != raw {
		t.Fatalf("needs %v, more %q", page.Needs, page.Parts[0].More)
	}
	s.mu.Lock()
	o := s.dress(page, items).Parts[0].Offer
	s.mu.Unlock()
	if o == nil || o.Kind != StepJob || o.Label != "Try again" || o.Dir != "/w/ledger" || o.Goal != "Fix the export" {
		t.Fatalf("offer %+v", o)
	}
	// An attempt that left nothing is tried again with no word of a branch.
	bare := it
	bare.left = false
	if earlier(bare) != "" || !strings.Contains(earlier(it), "june/code-9") {
		t.Fatalf("told %q and %q", earlier(bare), earlier(it))
	}
	// A step the page wrote for it stands in place of the plain one.
	page.Parts[0].Offer = &Offer{Kind: StepAsk, Label: "Look into why", Goal: "Why did it fail?"}
	s.mu.Lock()
	o = s.dress(page, items).Parts[0].Offer
	s.mu.Unlock()
	if o.Label != "Look into why" {
		t.Fatalf("the page's own step was replaced: %+v", o)
	}
}

// A finished job of June's shows what it did and the branch it left, on a part of its own, for 48 hours, with no step and no model call; one with nothing to say, or an older one, is off the page as before.
func TestAFinishedJobShowsWhatItDid(t *testing.T) {
	now := time.Now()
	s := stepService(t, t.TempDir())
	done := Item{ID: "job:code-4", Source: "job", State: Done, Title: "Add a packing list", Branch: "june/code-4", say: "Added the packing list and two tests. All 31 tests pass.", LastAt: now.Add(-3 * time.Hour), ended: now.Add(-time.Hour)}
	silent := Item{ID: "job:code-5", Source: "job", State: Done, Title: "Tidy", LastAt: now.Add(-time.Hour), ended: now.Add(-time.Hour)}
	old := done
	old.ID, old.ended = "job:code-6", now.Add(-reportFor-time.Hour)
	items := []Item{done, silent, old}
	page := arrange(nil, nil, items, now)
	if len(page.Parts) != 1 || page.Parts[0].Item != "job:code-4" || page.Parts[0].Why[1] != "Finished" || len(page.Needs) != 0 {
		t.Fatalf("parts %+v, needs %v", page.Parts, page.Needs)
	}
	s.mu.Lock()
	p := s.dress(page, items).Parts[0]
	s.mu.Unlock()
	if p.Ready == nil || p.Ready.Label != "Finished" || p.Ready.Text != done.say || !strings.Contains(p.Ready.Note, "june/code-4") || !p.Ready.At.Equal(done.ended) || p.Offer != nil {
		t.Fatalf("part %+v, ready %+v", p, p.Ready)
	}
}

// With jobs in the store: a press on "Try again" starts exactly one job and the failed one leaves what needs the owner at once, and only when the new one has started; Done and Not now each take a finished job's part away.
func TestStoredJobsAreRetriedOnceAndPutAway(t *testing.T) {
	ctx := context.Background()
	s := stepService(t, t.TempDir())
	s.cache.Page = nil
	save := func(id, state, checkpoint string) {
		if err := s.store.SaveActJob(ctx, db.ActJobRow{ID: db.CodeJobPrefix + id, Goal: "Fix the export\nKeep the old names.", Brain: "claude", State: state, Checkpoint: []byte(checkpoint)}); err != nil {
			t.Fatal(err)
		}
	}
	save("f", "failed", `{"repo":"/w/ledger","branch":"june/code-f","err":"no disk","arrived":true,"commits":2}`)
	ended, _ := json.Marshal(time.Now().Add(-time.Minute))
	save("d1", "done", `{"repo":"/w/ledger","branch":"june/code-d1","say":"Fixed it.","ended_at":`+string(ended)+`}`)
	save("d2", "done", `{"repo":"/w/ledger","branch":"june/code-d2","say":"Fixed it too.","ended_at":`+string(ended)+`}`)
	shown := func() (needs []string, parts map[string]*Ready) {
		list, err := s.build(ctx, DefaultDays)
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		page := s.dress(arrange(nil, nil, list.Items, time.Now()), list.Items)
		parts = map[string]*Ready{}
		for _, p := range page.Parts {
			// A job is named by the first line of its goal.
			if p.Text != "Fix the export" {
				t.Fatalf("a job is called %q", p.Text)
			}
			parts[p.Item] = p.Ready
		}
		return page.Needs, parts
	}
	failed, d1, d2 := "job:"+db.CodeJobPrefix+"f", "job:"+db.CodeJobPrefix+"d1", "job:"+db.CodeJobPrefix+"d2"
	needs, parts := shown()
	if !slices.Contains(needs, failed) || parts[d1] == nil || parts[d2] == nil || time.Since(parts[d1].At) > 2*time.Minute {
		t.Fatalf("needs %v, parts %v", needs, parts)
	}
	started, fail := 0, true
	var goal string
	s.StartJob = func(_ context.Context, g, dir string) error {
		if fail {
			return errors.New("no room")
		}
		started, goal = started+1, g
		return nil
	}
	if err := s.Take(ctx, failed, "Try again", nil); err == nil {
		t.Fatal("a start that failed was told as started")
	}
	if needs, _ = shown(); !slices.Contains(needs, failed) {
		t.Fatal("the failed job left before a new one had started")
	}
	fail = false
	if err := s.Take(ctx, failed, "Try again", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Take(ctx, failed, "Try again", nil); err == nil || started != 1 || !strings.Contains(goal, "june/code-f") || !strings.Contains(goal, "Keep the old names.") {
		t.Fatalf("a second press: %v, %d starts, goal %q", err, started, goal)
	}
	if needs, parts = shown(); slices.Contains(needs, failed) {
		t.Fatalf("the failed job still needs the owner: %v", needs)
	}
	// A step the page wrote for a failed job stands for it in the same way, and its job hears of the earlier branch too.
	save("g", "failed", `{"repo":"/w/ledger","branch":"june/code-g","err":"no disk","arrived":true,"commits":1}`)
	written := "job:" + db.CodeJobPrefix + "g"
	s.cache.Page = &Page{Parts: []Part{{Item: written, Offer: &Offer{Kind: StepJob, Label: "Finish the export", Goal: "Finish the export", Dir: "/w/ledger"}}}}
	if err := s.Take(ctx, written, "Finish the export", nil); err != nil || started != 2 || !strings.Contains(goal, "june/code-g") {
		t.Fatalf("a written step: %v, %d starts, goal %q", err, started, goal)
	}
	if needs, _ = shown(); slices.Contains(needs, written) {
		t.Fatalf("the failed job still needs the owner after its written step: %v", needs)
	}
	if err := s.Mark(ctx, d1, MarkDone); err != nil {
		t.Fatal(err)
	}
	if err := s.Mark(ctx, d2, MarkHidden); err != nil {
		t.Fatal(err)
	}
	if _, parts = shown(); parts[d1] != nil || parts[d2] != nil {
		t.Fatalf("after Done and Not now: %v", parts)
	}
}

// A job of June's that broke stands behind a person who waits for a reply, however old each is.
func TestABrokenJobDoesNotLead(t *testing.T) {
	now := time.Now()
	for _, age := range []time.Duration{time.Minute, 20 * time.Hour} {
		page := arrange(nil, nil, []Item{
			{ID: "job:code-9", Source: "job", State: NeedsYou, failed: true, Title: "Fix the export", Question: jobStopped, LastAt: now.Add(-age)},
			{ID: "draft:1", Source: "draft", State: NeedsYou, Draft: "Yes, Friday works.", Title: "Asks about Friday", LastAt: now.Add(-time.Hour)},
		}, now)
		if page.Parts[0].Item != "draft:1" {
			t.Errorf("a job %s old leads: %+v", age, page.Parts[0])
		}
	}
}
