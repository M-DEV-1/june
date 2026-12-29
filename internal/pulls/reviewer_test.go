//go:build !windows

package pulls

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH answers from files beside it: "login" is who is signed in and "view" what gh shows of the pull request. It keeps every call in "calls".
const fakeGH = `#!/bin/sh
d=$(dirname "$0")
echo "$*" >> "$d/calls"
case "$*" in
"api user") cat "$d/login" ;;
"pr view"*) cat "$d/view" ;;
esac
`

func TestOnlyAReadyReviewOfTheSameHeadIsApproved(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	write("kept", `{"records":[{"id":1,"repo":"acme/api","number":1,"by":"owner","url":"u1","verdict":{"head":"b","verdict":"ready"}},{"id":2,"verdict":{"verdict":"not_ready"}}]}`)
	w := &Reviewer{Store: Open(filepath.Join(dir, "kept")), Changed: func() {}}
	for _, c := range []struct {
		id          int64
		login, head string
	}{{2, "owner", "b"}, {1, "somebody", "b"}, {1, "owner", "c"}} {
		write("login", `{"login":"`+c.login+`"}`)
		write("view", `{"state":"OPEN","headRefOid":"`+c.head+`"}`)
		if err := w.Approve(t.Context(), c.id); !errors.Is(err, ErrMoved) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	write("view", `{"state":"OPEN","headRefOid":"b"}`)
	if err := w.Approve(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if strings.Count(string(calls), "APPROVE") != 1 || !strings.Contains(string(calls), "repos/acme/api/pulls/1/reviews -f event=APPROVE -f commit_id=b\n") {
		t.Errorf("calls: %s", calls)
	}
	if left := Open(filepath.Join(dir, "kept")).Records(); len(left) != 1 || left[0].ID != 2 {
		t.Errorf("left %+v", left)
	}
}

func TestADamagedFileIsKeptAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(path, []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	Open(path)
	if aside, _ := filepath.Glob(path + ".damaged-*"); len(aside) != 1 {
		t.Errorf("kept %q", aside)
	}
}

func TestAReviewKeepsOneRecordAndTellsAFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	head, fault := "a", error(nil)
	w := &Reviewer{Store: Open(filepath.Join(t.TempDir(), "kept")), Changed: func() {}, Why: func(error) string { return "No room." },
		Review: func(context.Context, string, *Verdict) (Verdict, bool, error) {
			return Verdict{Head: head, Verdict: Ready}, false, fault
		}}
	record := func() Record {
		t.Helper()
		_, _, _ = w.Start(t.Context(), "https://github.com/acme/api/pull/7").Wait(t.Context())
		if all := w.Store.Records(); len(all) != 1 {
			t.Fatalf("records %+v", all)
		}
		return w.Store.Records()[0]
	}
	first := record()
	if first.Repo != "acme/api" || first.Number != 7 || first.Title != "acme/api #7" {
		t.Errorf("record %+v", first)
	}
	if same := record(); same.ID != first.ID {
		t.Errorf("the same commit got a new record: %d after %d", same.ID, first.ID)
	}
	head = "b"
	moved := record()
	if moved.ID == first.ID || moved.Verdict.Head != "b" {
		t.Errorf("a new commit: %+v", moved)
	}
	fault = ErrNoRoom
	if got := record(); got.Verdict.Head != "b" || got.Verdict.Verdict != Ready || got.Unfinished != "No room." {
		t.Errorf("a failed second review: %+v", got)
	}
	w.Store.settled(first.URL)
	if got := record(); got.Verdict.Verdict != failed || got.Verdict.Why != "No room." || !errors.Is(w.Approve(t.Context(), got.ID), ErrMoved) {
		t.Errorf("a failed first review: %+v", got)
	}
}

// ghShows puts a gh on PATH that shows every pull request in the state and head the returned func sets.
func ghShows(t *testing.T) func(state, head string) {
	dir := t.TempDir()
	for name, text := range map[string]string{"gh": fakeGH, "login": `{"login":"owner"}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(state, head string) {
		if err := os.WriteFile(filepath.Join(dir, "view"), []byte(`{"state":"`+state+`","headRefOid":"`+head+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestASettledPullRequestLosesItsCardAndCannotBeApproved(t *testing.T) {
	shows := ghShows(t)
	path := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(path, []byte(`{"records":[{"id":1,"by":"owner","url":"u1","verdict":{"head":"a","verdict":"ready"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	changed := make(chan struct{}, 2)
	w := &Reviewer{Store: Open(path), Changed: func() { changed <- struct{}{} }}
	shows("MERGED", "a")
	if err := w.Approve(t.Context(), 1); !errors.Is(err, ErrSettled) || len(w.Store.Records()) != 0 {
		t.Errorf("approve: %v, left %+v", err, w.Store.Records())
	}
	<-changed
	w.Store.change(func(s *state) { s.Records = []Record{{ID: 2, URL: "u2"}} })
	shows("CLOSED", "a")
	w.Check(t.Context(), []string{"u2"})
	<-changed
	if left := w.Store.Records(); len(left) != 0 {
		t.Errorf("left %+v", left)
	}
}

func TestAnApprovedCommitIsKnownUntilANewOne(t *testing.T) {
	shows := ghShows(t)
	path := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(path, []byte(`{"records":[{"id":1,"by":"owner","url":"u1","verdict":{"head":"a","verdict":"ready"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &Reviewer{Store: Open(path), Changed: func() {}}
	shows("OPEN", "a")
	if err := w.Approve(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	w.Store = Open(path)
	if _, err := w.Refused(t.Context(), "U1"); !errors.Is(err, ErrApproved) {
		t.Errorf("the approval was forgotten: %v", err)
	}
	shows("OPEN", "b")
	if _, err := w.Refused(t.Context(), "u1"); err != nil {
		t.Errorf("a new commit: %v", err)
	}
	shows("MERGED", "a")
	if _, err := w.Refused(t.Context(), "u1"); !errors.Is(err, ErrNothingToReview) {
		t.Errorf("a merged one: %v", err)
	}
	if _, ok := w.Store.approvedAt("u1"); ok {
		t.Error("the approval of a merged pull request is still kept")
	}
}
