package work

import (
	"slices"
	"strings"
	"testing"
	"time"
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
	it := Item{ID: "job:code-9", Source: "job", State: NeedsYou, failed: true, Title: "Fix the export", Dir: "/w/ledger", Branch: "june/code-9", Question: s.stopped(raw), more: raw, LastAt: now}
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
	if o == nil || o.Kind != StepJob || o.Label != "Try again" || o.Dir != "/w/ledger" || !strings.HasPrefix(o.Goal, "Fix the export") || !strings.Contains(o.Goal, "june/code-9") {
		t.Fatalf("offer %+v", o)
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
	done := Item{ID: "job:code-4", Source: "job", State: Done, Title: "Add a packing list", Branch: "june/code-4", say: "Added the packing list and two tests. All 31 tests pass.", LastAt: now.Add(-time.Hour)}
	silent := Item{ID: "job:code-5", Source: "job", State: Done, Title: "Tidy", LastAt: now.Add(-time.Hour)}
	old := done
	old.ID, old.LastAt = "job:code-6", now.Add(-reportFor-time.Hour)
	items := []Item{done, silent, old}
	page := arrange(nil, nil, items, now)
	if len(page.Parts) != 1 || page.Parts[0].Item != "job:code-4" || len(page.Needs) != 0 {
		t.Fatalf("parts %+v, needs %v", page.Parts, page.Needs)
	}
	s.mu.Lock()
	p := s.dress(page, items).Parts[0]
	s.mu.Unlock()
	if p.Ready == nil || p.Ready.Label != "Finished" || p.Ready.Text != done.say || !strings.Contains(p.Ready.Note, "june/code-4") || !p.Ready.At.Equal(done.LastAt) || p.Offer != nil {
		t.Fatalf("part %+v, ready %+v", p, p.Ready)
	}
}
