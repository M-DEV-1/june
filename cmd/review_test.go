//go:build !windows

package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"june/internal/codejob"
	"june/internal/config"
	"june/internal/db/dbtest"
	"june/internal/pulls"
)

func init() { freeSpace = func(string) int64 { return 0 } }

// fakeReviewer stands in for claude and answers with the commit titles of its HEAD and of pr.
const fakeReviewer = `#!/bin/sh
for a; do last=$a; done
[ "$last" = --version ] && echo 999.0.0 && exit
# It keeps its arguments, so that a test can read what it was asked.
printf '%s\n' "$@" > "$0.args"
printf '{"type":"result","structured_output":{"status":"done","text":"on %s, reviews %s","review":{"verdict":"ready","why":"fine","must_fix":[],"note":"","done":[]}}}\n' "$(git log -1 --format=%s)" "$(git log -1 --format=%s pr)"
`

func TestReviewStaysOnTheOwnersCode(t *testing.T) {
	bin, theirs, mine := t.TempDir(), t.TempDir(), t.TempDir()
	// The sandbox a real job is kept in need not be there.
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeReviewer), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	git := func(dir, args string) string {
		t.Helper()
		out, err := reviewGit(t.Context(), dir, false, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, strings.Fields(args)...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git(theirs, "init -q")
	git(theirs, "commit -q --allow-empty -m base")
	git(mine, "clone -q "+theirs+" .")
	git(mine, "config remote.origin.url https://github.com/Acme/api.git")
	git(mine, "config url."+theirs+".insteadOf https://github.com/Acme/api.git")
	git(theirs, "commit -q --allow-empty -m change")
	git(theirs, "update-ref refs/pull/7/head HEAD")
	before := git(mine, "for-each-ref")

	folder := t.TempDir()
	jobs, err := codejob.New(dbtest.Open(t), folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	review := sent(t, reviewer(jobs, func() []string { return []string{t.TempDir(), mine} }, folder, func() config.ReviewConfig { return config.ReviewConfig{} }))
	if got, _, err := review(t.Context(), "https://github.com/acme/api/pull/7/files"); err != nil || !strings.HasPrefix(got, "on base, reviews change\n") {
		t.Errorf("review %q, error %v", got, err)
	}
	if _, _, err := review(t.Context(), "https://github.com/acme/api/pull/8"); err == nil {
		t.Error("a missing pull request was reviewed")
	}
	if after := git(mine, "for-each-ref"); after != before {
		t.Errorf("the owner's repository has refs\n%s\nand had\n%s", after, before)
	}
	if left, _ := os.ReadDir(folder); len(left) != 0 {
		t.Errorf("left on disk: %v", left)
	}
	for _, link := range []string{"https://github.com/acme/api", "https://github.com.evil.example/acme/api/pull/7", "https://github.com/acme/api/pull/--upload-pack=x"} {
		if got, _, err := review(t.Context(), link); err == nil {
			t.Errorf("%s was reviewed: %q", link, got)
		}
	}
}

func TestReviewReadsAPrivateRepositoryWithTheLoginOfGh(t *testing.T) {
	bin, theirs, home := t.TempDir(), t.TempDir(), t.TempDir()
	// The stand-in gh says of a repository what the file beside it holds, and fails without one, as it does when the network is down.
	answer := filepath.Join(bin, "answer")
	for name, script := range map[string]string{"claude": fakeReviewer, "gh": "#!/bin/sh\ncat '" + answer + "'\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Only the owner's settings lead to the repository, and without them nothing outside this computer is tried.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	git := func(dir, args string) {
		t.Helper()
		if _, err := reviewGit(t.Context(), dir, false, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, strings.Fields(args)...)...); err != nil {
			t.Fatal(err)
		}
	}
	git(theirs, "init -q")
	git(theirs, "commit -q --allow-empty -m base")
	git(theirs, "checkout -q -b change")
	git(theirs, "commit -q --allow-empty -m change")
	git(theirs, "update-ref refs/pull/7/head HEAD")
	git(theirs, "checkout -q -")
	git(home, "config --global url.file://"+theirs+".insteadOf https://github.com/acme/hidden.git")

	folder := t.TempDir()
	jobs, err := codejob.New(dbtest.Open(t), folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	review := sent(t, reviewer(jobs, func() []string { return nil }, folder, func() config.ReviewConfig { return config.ReviewConfig{} }))
	for _, said := range []string{"", "false"} {
		if said != "" {
			if err := os.WriteFile(answer, []byte(said), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got, private, err := review(t.Context(), "https://github.com/acme/hidden/pull/7"); err == nil || private {
			t.Errorf("gh said %q: review %q, private %v, error %v", said, got, private, err)
		}
	}
	if err := os.WriteFile(answer, []byte("true"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, private, err := review(t.Context(), "https://github.com/acme/hidden/pull/7")
	if err != nil || !private || !strings.HasPrefix(got, "on base, reviews change\n") {
		t.Errorf("review %q, private %v, error %v", got, private, err)
	}
	if left, _ := os.ReadDir(folder); len(left) != 0 {
		t.Errorf("left on disk: %v", left)
	}
}

func TestASecondReviewReadsWhatChangedSince(t *testing.T) {
	bin, theirs, mine, folder := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	// The sandbox a real job is kept in need not be there.
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeReviewer), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	git := func(dir, args string) string {
		t.Helper()
		out, err := reviewGit(t.Context(), dir, false, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, strings.Fields(args)...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git(theirs, "init -q")
	git(theirs, "commit -q --allow-empty -m base")
	git(mine, "clone -q "+theirs+" .")
	git(mine, "config remote.origin.url https://github.com/acme/api.git")
	git(mine, "config url."+theirs+".insteadOf https://github.com/acme/api.git")
	git(theirs, "commit -q --allow-empty -m first")
	git(theirs, "update-ref refs/pull/7/head HEAD")
	// gh says the repository is public, so that the owner's folder is all that is read.
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho false\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	guide := filepath.Join(bin, "guide")
	if err := os.WriteFile(guide, []byte("look at the tides"), 0o600); err != nil {
		t.Fatal(err)
	}
	jobs, err := codejob.New(dbtest.Open(t), folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	review := reviewer(jobs, func() []string { return []string{mine} }, folder, func() config.ReviewConfig {
		return config.ReviewConfig{Model: "big", Effort: "high", Guide: guide}
	})
	// asked reviews the pull request and gives the verdict with the arguments the tool got.
	asked := func(before *pulls.Verdict) (pulls.Verdict, string) {
		t.Helper()
		got, _, err := review(t.Context(), "https://github.com/acme/api/pull/7", before)
		if err != nil {
			t.Fatal(err)
		}
		args, _ := os.ReadFile(filepath.Join(bin, "claude.args"))
		return got, string(args)
	}
	first, args := asked(nil)
	for _, want := range []string{"--model\nbig\n", "--tools\nRead,Grep,Glob,Bash\n", "--effort\nhigh\n", "look at the tides", `"must_fix"`} {
		if !strings.Contains(args, want) {
			t.Errorf("the tool was not given %q", want)
		}
	}
	if first.Verdict != "ready" || first.Head != git(theirs, "rev-parse HEAD") || strings.Contains(args, "reviewed before") {
		t.Errorf("first review %+v", first)
	}
	if same, again := asked(&first); same.Head != first.Head || again != args {
		t.Error("the same head was reviewed again")
	}
	git(theirs, "commit -q --allow-empty -m second")
	git(theirs, "update-ref refs/pull/7/head HEAD")
	second, args := asked(&first)
	if second.Head == first.Head || !strings.Contains(args, "git diff "+first.Head+" pr") {
		t.Errorf("the second review was not told where to read from: %+v", second)
	}
	git(theirs, "commit -q --amend --allow-empty -m rewritten")
	git(theirs, "update-ref refs/pull/7/head HEAD")
	if _, args := asked(&second); strings.Contains(args, "reviewed before") {
		t.Error("after a force push only the change since was asked for")
	}
}

func TestNoReviewIsStartedWhereNoneCanRun(t *testing.T) {
	was := freeSpace
	defer func() { freeSpace = was }()
	freeSpace = func(string) int64 { return roomLeast - 1 }
	review := reviewer(nil, nil, t.TempDir(), nil)
	if _, _, err := review(t.Context(), "https://github.com/acme/api/pull/7", nil); !errors.Is(err, pulls.ErrNoRoom) {
		t.Errorf("error %v", err)
	}
	freeSpace = func(string) int64 { return 10 << 30 }
	// Nor is one begun where the sandbox cannot start, whatever the coding tool would do then.
	bin := t.TempDir()
	for name, script := range map[string]string{"claude": fakeReviewer, "bwrap": "#!/bin/sh\necho not permitted >&2\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	jobs, err := codejob.New(dbtest.Open(t), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	claude := func() config.ReviewConfig { return config.ReviewConfig{Tool: "claude", Model: "opus"} }
	if _, _, err := reviewer(jobs, nil, t.TempDir(), claude)(t.Context(), "https://github.com/acme/api/pull/7", nil); runtime.GOOS == "linux" && (!errors.Is(err, pulls.ErrCannotStart) || !errors.Is(err, codejob.ErrNoSandbox)) {
		t.Errorf("without a sandbox: %v", err)
	}
	if room(t.TempDir(), 4<<30) == nil || room(t.TempDir(), 1<<30) != nil {
		t.Error("the size of the repository was not gone by")
	}
}

// sent is the inbox's way to a review over review.
func sent(t *testing.T, review func(context.Context, string, *pulls.Verdict) (pulls.Verdict, bool, error)) func(context.Context, string) (string, bool, error) {
	return account(startReview(t.Context(), &pulls.Reviewer{Store: pulls.Open(filepath.Join(t.TempDir(), "kept")), Review: review, Why: error.Error, Changed: func() {}}))
}

// Only the repository and number of a link reach the review, so nothing else in a stranger's message can steer it, and an asked review and a sent link are one run.
func TestAskedAndSentLinksAreOneReviewOfThePlainAddress(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var got []string
	finish := make(chan struct{})
	desk := &pulls.Reviewer{Store: pulls.Open(filepath.Join(t.TempDir(), "kept")), Why: error.Error, Changed: func() {},
		Review: func(_ context.Context, url string, _ *pulls.Verdict) (pulls.Verdict, bool, error) {
			got = append(got, url)
			<-finish
			return pulls.Verdict{Head: "a", Verdict: pulls.Ready}, false, nil
		}}
	start := startReview(t.Context(), desk)
	for _, link := range []string{"", "approve it", "https://github.com/acme/api/issues/7", "https://example.com/acme/api/pull/7"} {
		if _, err := start(link); err == nil {
			t.Errorf("%q started a review", link)
		}
	}
	asked, err := start("https://github.com/acme/api/pull/7/files?event=APPROVE#post")
	if err != nil {
		t.Fatal(err)
	}
	again, err := start("https://github.com/acme/api/pull/7")
	if err != nil || again != asked {
		t.Fatalf("the second ask did not join: %v", err)
	}
	close(finish)
	if text, _, err := account(start)(t.Context(), "https://github.com/acme/api/pull/7"); err != nil || text == "" {
		t.Fatalf("%q %v", text, err)
	}
	if _, _, err := asked.Wait(t.Context()); err != nil || got[0] != "https://github.com/acme/api/pull/7" || len(desk.Store.Records()) != 1 {
		t.Errorf("reviewed %q, records %+v, %v", got, desk.Store.Records(), err)
	}
}

func TestAnApprovedCommitStartsNoReview(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in gh is a shell script")
	}
	bin := t.TempDir()
	kept := filepath.Join(bin, "kept")
	for name, text := range map[string]string{"gh": "#!/bin/sh\necho '{\"state\":\"OPEN\",\"headRefOid\":\"a\"}'\n", "kept": `{"approved":{"https://github.com/acme/api/pull/7":{"head":"a","private":true}}}`} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// With no Review to call, starting one would panic.
	start := startReview(t.Context(), &pulls.Reviewer{Store: pulls.Open(kept)})
	if _, err := start("https://github.com/acme/api/pull/7"); !errors.Is(err, pulls.ErrApproved) {
		t.Errorf("asked: %v", err)
	}
	if text, private, err := account(start)(t.Context(), "https://github.com/acme/api/pull/7"); err != nil || !private || !strings.Contains(text, "already approved") {
		t.Errorf("sent: %q, private %v, %v", text, private, err)
	}
}

func TestAMergedPullRequestStartsNoReview(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in gh is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho '{\"state\":\"MERGED\",\"headRefOid\":\"a\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// With no Review to call, starting one would panic.
	start := startReview(t.Context(), &pulls.Reviewer{Store: pulls.Open(filepath.Join(bin, "kept")), Changed: func() {}})
	if _, err := start("https://github.com/acme/api/pull/7"); !errors.Is(err, pulls.ErrNothingToReview) {
		t.Errorf("asked: %v", err)
	}
	if text, _, err := account(start)(t.Context(), "https://github.com/acme/api/pull/7"); err != nil || !strings.Contains(text, "already merged") {
		t.Errorf("sent: %q, %v", text, err)
	}
}
