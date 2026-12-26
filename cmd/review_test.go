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
