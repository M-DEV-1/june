//go:build !windows

package codejob

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"june/internal/db"
)

// fakeCLI stands in for claude. It asks a question on a first run whose goal is "ask", sleeps with a child process on "hang", and otherwise commits and finishes.
const fakeCLI = `#!/bin/sh
for a; do goal=$a; done
[ "$goal" = --version ] && echo 999.0.0 && exit
echo '{"type":"system","subtype":"init","session_id":"s1"}'
reply() { printf '{"type":"result","structured_output":{"status":"%s","text":"%s"}}\n' "$1" "$2"; }
case "$goal" in
ask) reply question "which?" ;;
hang) sleep 60 & echo $! > ../child; wait ;;
*) git -c user.name=t -c user.email=t@t commit -q --allow-empty -m work; reply done ok ;;
esac
`

func setup(t *testing.T) (*Runner, *db.Store, string) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeCLI), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if _, err := git(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	store, err := db.New(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	r := newRunner(store, t.TempDir(), nil)
	r.free = func() uint64 { return 64 << 30 }
	t.Cleanup(r.Close)
	return r, store, repo
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func waitState(t *testing.T, r *Runner, id string, want State) CodeJob {
	t.Helper()
	var j CodeJob
	wait(t, string(want), func() bool { j, _ = r.Get(context.Background(), id); return j.State == want })
	return j
}

func TestRoom(t *testing.T) {
	for gib, want := range map[int]int{0: 0, 2: 0, 3: 0, 4: 1, 5: 2, 7: 3, 64: 3} {
		n := 0
		for room(uint64(gib)<<30, n) {
			n++
		}
		if n != want {
			t.Errorf("%d GiB free: %d jobs, want %d", gib, n, want)
		}
	}
}

func TestQueuedStuckAnsweredDone(t *testing.T) {
	r, _, repo := setup(t)
	r.free = func() uint64 { return 0 }
	if err := os.WriteFile(filepath.Join(repo, "uncommitted"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	j, err := r.Start(t.Context(), "ask", repo, "")
	if err != nil || j.State != Queued || j.Last != dirtyNote {
		t.Fatalf("start: %+v, %v", j, err)
	}
	r.free = func() uint64 { return 64 << 30 }
	r.pump()
	if got := waitState(t, r, j.ID, Stuck); got.Question != "which?" || got.SessionID != "s1" {
		t.Fatalf("stuck: %+v", got)
	}
	if err := r.Answer(j.ID, "that one"); err != nil {
		t.Fatal(err)
	}
	if got := waitState(t, r, j.ID, Done); got.Commits != 1 {
		t.Fatalf("done: %+v", got)
	}
	if _, err := git(t.Context(), repo, "rev-parse", "june/"+j.ID); err != nil {
		t.Fatal(err)
	}
}

func alive(pid string) bool {
	return exec.Command("sh", "-c", "kill -0 "+pid+" && ! grep -q 'State:.Z' /proc/"+pid+"/status").Run() == nil
}

func child(t *testing.T, r *Runner, id string) string {
	var pid []byte
	wait(t, "the child", func() bool { pid, _ = os.ReadFile(filepath.Join(r.jobDir(id), "child")); return len(pid) > 0 })
	return strings.TrimSpace(string(pid))
}

func TestStopKillsGroup(t *testing.T) {
	r, _, repo := setup(t)
	j, err := r.Start(t.Context(), "hang", repo, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := child(t, r, j.ID)
	// The owner may have a terminal open in the job's copy, which must stay open.
	terminal := exec.Command("sleep", "60")
	terminal.Dir = r.jobDir(j.ID)
	if err := terminal.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { terminal.Process.Kill(); terminal.Wait() })
	if err := r.Stop(j.ID); err != nil {
		t.Fatal(err)
	}
	wait(t, "the child to die", func() bool { return !alive(pid) })
	waitState(t, r, j.ID, Stopped)
	if !alive(strconv.Itoa(terminal.Process.Pid)) {
		t.Error("stopping the job killed the owner's own process")
	}
}

func TestOldCopiesAreRemoved(t *testing.T) {
	r, _, _ := setup(t)
	old := time.Now().Add(-2 * keepCopies)
	for name, age := range map[string]time.Time{db.CodeJobPrefix + "1": old, db.CodeJobPrefix + "2": time.Now(), "other": old} {
		if err := os.Mkdir(filepath.Join(r.dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(r.dir, name), age, age); err != nil {
			t.Fatal(err)
		}
	}
	r.removeOld()
	left, _ := os.ReadDir(r.dir)
	if len(left) != 2 || left[0].Name() != db.CodeJobPrefix+"2" || left[1].Name() != "other" {
		t.Fatalf("left behind: %v", left)
	}
}

func TestRestartResumesDeadRun(t *testing.T) {
	r, store, repo := setup(t)
	r.free = func() uint64 { return 0 }
	j, err := r.Start(t.Context(), "go", repo, "")
	if err != nil {
		t.Fatal(err)
	}
	// The row a daemon that died mid-run leaves behind.
	j.State, j.SessionID, j.PID = Running, "s1", syscall.Getpid()
	r.save(&j)
	next := newRunner(store, r.dir, nil)
	next.free = func() uint64 { return 64 << 30 }
	t.Cleanup(next.Close)
	if err := next.load(); err != nil {
		t.Fatal(err)
	}
	next.pump()
	waitState(t, next, j.ID, Done)
}
