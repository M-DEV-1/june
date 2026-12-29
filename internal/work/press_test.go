package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"june/internal/db/dbtest"
	"june/internal/pulls"
)

// pressed gives a service a Press that keeps what it was told.
func pressed(s *Service) *[]string {
	got := &[]string{}
	s.Press = func(kind, key, press string) { *got = append(*got, kind+"|"+key+"|"+press) }
	return got
}

// Done is recorded as "took" and Not now as "later", each once, with the item's source and folder; taking a Not now back is "back" and a Done nothing; and June takes no step by herself where Less says so.
func TestMarksAreRecordedOnceAndLessLeavesAFolderOut(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		body := line(map[string]any{"type": "user", "cwd": "/w/" + name, "entrypoint": "cli", "timestamp": time.Now(), "message": map[string]any{"role": "user", "content": "do it"}}) + invented("cli", "finished", "Go?", time.Now())
		if err := os.WriteFile(filepath.Join(dir, "p", name+".jsonl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(dbtest.Open(t), dir, t.TempDir())
	s.Scan(ctx)
	got := pressed(s)
	list, err := s.build(ctx, DefaultDays)
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("%+v, %v", list.Items, err)
	}
	s.Ahead = func() bool { return true }
	s.Asker = func(context.Context, string) (string, error) { return "", errors.New("not asked") }
	s.cache.Page = &Page{}
	for _, it := range list.Items {
		s.cache.Page.Parts = append(s.cache.Page.Parts, Part{Item: it.ID, Offer: &Offer{Kind: StepAsk, Label: "Draft it"}})
	}
	for _, out := range list.Items {
		s.Less = func(kind, key string) bool { return kind == "session" && key == out.Dir }
		if it := next(s, list.Items); it == "" || it == out.ID {
			t.Errorf("leaving out %s took %q", out.Dir, it)
		}
	}
	for _, it := range list.Items {
		for _, mark := range []string{MarkHidden, MarkHidden, "", MarkDone, MarkDone, ""} {
			if err := s.Mark(ctx, it.ID, mark); err != nil {
				t.Fatal(err)
			}
		}
	}
	var want []string
	for _, it := range list.Items {
		want = append(want, "session|"+it.Dir+"|later", "session|"+it.Dir+"|back", "session|"+it.Dir+"|took")
	}
	if !slices.Equal(*got, want) || list.Items[0].Dir == list.Items[1].Dir {
		t.Errorf("recorded %q, want %q", *got, want)
	}
}

// A pressed step is "took" once when its text is made and nothing when it fails; a text of June's own is "ignored" once when it passes its time, and not when the item was marked first.
func TestStepsAndPreparedTextsAreRecordedOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		body := line(map[string]any{"type": "user", "cwd": "/w/api", "entrypoint": "cli", "timestamp": time.Now(), "message": map[string]any{"role": "user", "content": "do it"}}) + invented("cli", "finished", "Go?", time.Now())
		if err := os.WriteFile(filepath.Join(dir, "p", name+".jsonl"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(dbtest.Open(t), dir, t.TempDir())
	s.Changed = func(Headline, bool) {}
	s.Scan(ctx)
	got := pressed(s)
	ids := []string{"session:a", "session:b", "session:c"}
	s.cache.Page = &Page{Parts: []Part{{Item: ids[0], Offer: &Offer{Kind: StepAsk, Label: "Draft it", Goal: "Write it."}}}}
	answer := ""
	s.Asker = func(context.Context, string) (string, error) { return answer, nil }
	take := func() {
		done := make(chan struct{})
		if err := s.Take(ctx, ids[0], "Draft it", func(Ready, error) { close(done) }); err != nil {
			t.Fatal(err)
		}
		<-done
	}
	take()
	if len(*got) != 0 {
		t.Errorf("a step that failed recorded %q", *got)
	}
	answer = `{"text":"Hi.","note":""}`
	take()
	if !s.Worth(ids[0]) || s.Worth(ids[1]) {
		t.Error("an item is worth a notice while June has its text ready, and not without a step")
	}
	old := Ready{Ahead: true, Text: "Hi.", At: time.Now().Add(-aheadFor)}
	s.cache.Ready[ids[1]], s.cache.Ready[ids[2]] = old, old
	if err := s.Mark(ctx, ids[1], MarkHidden); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		list, err := s.build(ctx, DefaultDays)
		if err != nil {
			t.Fatal(err)
		}
		s.ignored(list.Items)
	}
	if want := []string{"session|/w/api|took", "session|/w/api|later", "session|/w/api|ignored"}; !slices.Equal(*got, want) {
		t.Errorf("recorded %q, want %q", *got, want)
	}
}

// An answer typed into a session is recorded once and not also as Not now: whether the words were June's or not.
func TestSayIsRecordedOnce(t *testing.T) {
	for _, text := range []string{"yes", "no, wait"} {
		p := paned(t, inHerdr...)
		p.screens(t, emptyBox, boxOf(text), emptyBox)
		got := pressed(p.Service)
		p.cache.Page = &Page{Parts: []Part{{Item: "session:" + paneSession, Replies: []string{"yes"}}}}
		if err := p.Say(t.Context(), "session:"+paneSession, text, "Merge it?"); err != nil {
			t.Fatal(err)
		}
		if len(*got) != 1 || (*got)[0] != "session|"+p.Dirs()[0]+"|took" {
			t.Errorf("%q recorded %q", text, *got)
		}
	}
}

func TestADismissedReviewCardIsNotLookedUp(t *testing.T) {
	s := stepService(t, t.TempDir())
	s.Reviews = func() []pulls.Record {
		return []pulls.Record{{ID: 1, URL: "u1", At: time.Now().Add(-time.Hour)}, {ID: 2, URL: "u2", At: time.Now().Add(-time.Hour)}}
	}
	var waiting []string
	s.LookUp = func(urls []string) { waiting = urls }
	if err := s.SetMark(t.Context(), "review:1", MarkHidden); err != nil {
		t.Fatal(err)
	}
	if _, err := s.build(t.Context(), DefaultDays); err != nil || !slices.Equal(waiting, []string{"u2"}) {
		t.Errorf("looked up %q, %v", waiting, err)
	}
}
