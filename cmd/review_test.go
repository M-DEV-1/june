//go:build !windows

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"june/internal/codejob"
	"june/internal/db/dbtest"
)

// fakeReviewer stands in for claude and answers with the commit titles of its HEAD and of pr.
const fakeReviewer = `#!/bin/sh
for a; do last=$a; done
[ "$last" = --version ] && echo 999.0.0 && exit
printf '{"type":"result","structured_output":{"status":"done","text":"on %s, reviews %s"}}\n' "$(git log -1 --format=%s)" "$(git log -1 --format=%s pr)"
`

func TestReviewStaysOnTheOwnersCode(t *testing.T) {
	bin, theirs, mine := t.TempDir(), t.TempDir(), t.TempDir()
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
	review := reviewer(jobs, func() []string { return []string{t.TempDir(), mine} }, folder)
	if got, _, err := review(t.Context(), "https://github.com/acme/api/pull/7/files"); err != nil || got != "on base, reviews change" {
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
	review := reviewer(jobs, func() []string { return nil }, folder)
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
	if err != nil || !private || got != "on base, reviews change" {
		t.Errorf("review %q, private %v, error %v", got, private, err)
	}
	if left, _ := os.ReadDir(folder); len(left) != 0 {
		t.Errorf("left on disk: %v", left)
	}
}
