//go:build !windows

package pulls

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeGH answers from files beside it: "out" is a signed-out gh, "mine" and "asked" the two lists, and view.N what gh shows of pull request N. It keeps every call in "calls".
const fakeGH = `#!/bin/sh
d=$(dirname "$0")
echo "$*" >> "$d/calls"
[ -e "$d/out" ] && exit 1
case "$*" in
"api user") cat "$d/login" 2>/dev/null || echo '{"login":"owner"}' ;;
*--reviewed-by*) cat "$d/mine" ;;
*user-review-requested:@me*) cat "$d/asked" ;;
"pr view"*) cat "$d/view.${3##*/}" ;;
esac
`

type harness struct {
	*Watcher
	t        *testing.T
	dir      string
	reviewed []string
	changed  int
	blocked  int
	verdict  string
}

func start(t *testing.T) *harness {
	h := &harness{t: t, dir: t.TempDir(), verdict: Ready}
	if err := os.WriteFile(filepath.Join(h.dir, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", h.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	h.write("mine", "[]")
	h.write("asked", "[]")
	h.Watcher = &Watcher{Busy: func() bool { return false }, PerDay: func() int { return 2 }, Changed: func() { h.changed++ }, Why: error.Error, Tell: func(string) { h.blocked++ }}
	h.restart()
	h.Review = func(_ context.Context, url string, before *Verdict) (Verdict, bool, error) {
		n := url[strings.LastIndex(url, "/")+1:]
		s, err := view(t.Context(), url)
		if before != nil {
			n += " after " + before.Head
		}
		h.reviewed = append(h.reviewed, n)
		return Verdict{Head: s.HeadRefOid, Verdict: h.verdict, Note: "a note"}, false, err
	}
	return h
}

func (h *harness) restart() { h.Store = Open(filepath.Join(h.dir, "kept")) }

func (h *harness) write(name, text string) {
	if err := os.WriteFile(filepath.Join(h.dir, name), []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// pr is one entry of a list, last touched so long ago.
func pr(n int, author string, draft bool, ago time.Duration) string {
	return fmt.Sprintf(`{"url":"https://github.com/acme/api/pull/%d","number":%d,"title":"change %d","repository":{"nameWithOwner":"acme/api"},"author":{"login":%q},"isDraft":%t,"updatedAt":%q}`, n, n, n, author, draft, time.Now().Add(-ago).Format(time.RFC3339))
}

// shows sets what gh shows of a pull request, with the commit the owner reviewed or "".
func (h *harness) shows(n int, state, head, reviewed string) {
	reviews := "[]"
	if reviewed != "" {
		reviews = `[{"author":{"login":"owner"},"commit":{"oid":"` + reviewed + `"}}]`
	}
	h.write(fmt.Sprint("view.", n), fmt.Sprintf(`{"state":%q,"headRefOid":%q,"reviews":%s}`, state, head, reviews))
}

func (h *harness) calls() string {
	b, _ := os.ReadFile(filepath.Join(h.dir, "calls"))
	return string(b)
}

func TestLookOrderAndShare(t *testing.T) {
	h := start(t)
	h.write("asked", "["+strings.Join([]string{pr(1, "ines", false, 3*time.Hour), pr(2, "ines", false, time.Hour), pr(3, "ines", true, time.Hour), pr(4, "owner", false, time.Hour), pr(5, "ines", false, 48*time.Hour), pr(6, "ines", false, time.Minute)}, ",")+"]")
	h.write("mine", "["+pr(7, "ines", false, 5*time.Hour)+"]")
	for _, n := range []int{1, 2, 3, 4, 5, 6} {
		h.shows(n, "OPEN", "a", "")
	}
	h.shows(7, "OPEN", "b", "a")
	h.Look(t.Context())
	// The one whose head moved comes first, then the newest request, and the share of the day ends it.
	if want := []string{"7", "2"}; !slices.Equal(h.reviewed, want) {
		t.Fatalf("reviewed %q, want %q", h.reviewed, want)
	}
	h.restart()
	h.Look(t.Context())
	if len(h.reviewed) != 2 {
		t.Errorf("the day's share was forgotten by a restart: %q", h.reviewed)
	}
	h.PerDay = func() int { return 10 }
	h.Look(t.Context())
	// Drafts, the owner's own, the old backlog and the one still being pushed to are left alone.
	if want := []string{"7", "2", "1"}; !slices.Equal(h.reviewed, want) {
		t.Errorf("reviewed %q, want %q", h.reviewed, want)
	}
}

// A review that could not begin takes nothing of the day's share and is begun once one can.
func TestABlockedStartIsNotCounted(t *testing.T) {
	h := start(t)
	h.write("asked", "["+pr(1, "ines", false, time.Hour)+","+pr(2, "ines", false, 2*time.Hour)+"]")
	h.shows(1, "OPEN", "a", "")
	h.shows(2, "OPEN", "a", "")
	works := h.Review
	begun := 0
	h.Review = func(context.Context, string, *Verdict) (Verdict, bool, error) {
		begun++
		return Verdict{}, false, ErrCannotStart
	}
	for range 3 {
		h.Look(t.Context())
	}
	// One of them is tried at each look, and the owner is told once.
	if begun != 3 || h.blocked != 1 {
		t.Errorf("begun %d times, told %d times", begun, h.blocked)
	}
	// One that does not fit on the disk does not hold up a smaller one, and the owner is told this other reason.
	h.Review = func(ctx context.Context, url string, before *Verdict) (Verdict, bool, error) {
		if strings.HasSuffix(url, "/1") {
			return Verdict{}, false, ErrNoRoom
		}
		return works(ctx, url, before)
	}
	h.Look(t.Context())
	if !slices.Equal(h.reviewed, []string{"2"}) || h.blocked != 2 {
		t.Errorf("reviewed %q, told %d times", h.reviewed, h.blocked)
	}
	// June starting again does not tell the owner again.
	stuck := h.Review
	h.restart()
	h.Review = stuck
	h.Look(t.Context())
	if h.blocked != 2 {
		t.Errorf("told %d times after a restart, want 2", h.blocked)
	}
	h.Review = works
	h.Look(t.Context())
	if want := []string{"2", "1"}; !slices.Equal(h.reviewed, want) {
		t.Errorf("reviewed %q, want %q", h.reviewed, want)
	}
}

func TestMovedHeadApprovalAndLeaving(t *testing.T) {
	h := start(t)
	h.write("asked", "["+pr(1, "ines", false, time.Hour)+"]")
	h.shows(1, "OPEN", "a", "")
	h.verdict = "not_ready"
	h.Look(t.Context())
	first := h.Store.Records()[0]
	if err := h.Approve(t.Context(), first.ID); !errors.Is(err, ErrMoved) {
		t.Errorf("a verdict that is not ready: %v", err)
	}
	h.verdict = Ready
	h.shows(1, "OPEN", "b", "")
	// A push moves the time a pull request was last touched.
	h.write("asked", "["+pr(1, "ines", false, 50*time.Minute)+"]")
	h.Look(t.Context())
	records := h.Store.Records()
	if len(records) != 1 || records[0].Verdict.Head != "b" || records[0].ID == first.ID || h.reviewed[1] != "1 after a" {
		t.Fatalf("a moved head gave %+v after %q", records, h.reviewed)
	}
	h.shows(1, "OPEN", "c", "")
	if err := h.Approve(t.Context(), records[0].ID); !errors.Is(err, ErrMoved) {
		t.Errorf("a moved head: %v", err)
	}
	if strings.Contains(h.calls(), "APPROVE") {
		t.Fatal("approved all the same")
	}
	h.shows(1, "OPEN", "b", "")
	if records[0].Author != "ines" {
		t.Errorf("author %q", records[0].Author)
	}
	h.write("login", `{"login":"somebody"}`)
	if err := h.Approve(t.Context(), records[0].ID); !errors.Is(err, ErrMoved) || strings.Contains(h.calls(), "APPROVE") {
		t.Errorf("signed in as somebody else: %v", err)
	}
	h.write("login", `{"login":"owner"}`)
	if err := h.Approve(t.Context(), records[0].ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.calls(), "repos/acme/api/pulls/1/reviews -f event=APPROVE -f commit_id=b\n") || len(h.Store.Records()) != 0 {
		t.Errorf("approval: %s", h.calls())
	}
	for i, end := range [][2]string{{"MERGED", ""}, {"CLOSED", ""}, {"OPEN", "d"}} {
		h.PerDay = func() int { return 10 }
		h.shows(1, "OPEN", "d", "")
		h.Store.change(func(s *state) { clear(s.Tried) })
		h.write("asked", "["+pr(1, "ines", false, time.Duration(40-i)*time.Minute)+"]")
		h.Look(t.Context())
		if len(h.Store.Records()) != 1 {
			t.Fatalf("case %d: nothing was reviewed", i)
		}
		h.shows(1, end[0], "d", end[1])
		h.write("asked", "[]")
		h.Look(t.Context())
		if len(h.Store.Records()) != 0 {
			t.Errorf("%v did not take the record away", end)
		}
	}
}

func TestASignedOutOrMissingGHIsSilent(t *testing.T) {
	h := start(t)
	h.write("out", "")
	h.Look(t.Context())
	t.Setenv("PATH", t.TempDir())
	h.Look(t.Context())
	if len(h.reviewed) != 0 || h.changed != 0 {
		t.Errorf("reviewed %q", h.reviewed)
	}
}

func TestNothingIsStartedForAnOwnerWhoNeverAskedForIt(t *testing.T) {
	h := start(t)
	h.write("asked", "["+pr(1, "ines", false, time.Hour)+"]")
	h.shows(1, "OPEN", "a", "")
	h.PerDay = func() int { return 0 }
	h.Look(t.Context())
	if len(h.reviewed) != 0 || h.calls() != "" {
		t.Errorf("reviewed %q and called gh:\n%s", h.reviewed, h.calls())
	}
}

func TestAnEntryNotTouchedIsNotAskedAboutAgain(t *testing.T) {
	h := start(t)
	h.write("asked", "["+pr(1, "ines", false, time.Hour)+"]")
	h.shows(1, "OPEN", "a", "")
	h.Look(t.Context())
	h.write("calls", "")
	h.Look(t.Context())
	if strings.Contains(h.calls(), "pr view") {
		t.Errorf("asked again:\n%s", h.calls())
	}
}

func TestADamagedFileIsKeptAsideAndIdsDoNotRepeat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(path, []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := Open(path)
	aside, _ := filepath.Glob(path + ".damaged-*")
	if len(aside) != 1 || st.s.LastID < time.Now().Add(-time.Minute).Unix() {
		t.Errorf("kept %q, last id %d", aside, st.s.LastID)
	}
}
