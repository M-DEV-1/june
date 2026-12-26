//go:build !windows

package codejob

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"june/internal/actjob"
	"june/internal/db"
	"june/internal/spend"
)

// fakeCLI stands in for claude. It hangs before its first line on "mute", asks a question on "ask", commits and asks on "commit and ask", commits and breaks on "break", commits and sleeps with a child process on "hang", and otherwise commits and finishes.
const fakeCLI = `#!/bin/sh
for a; do goal=$a; done
[ "$goal" = --version ] && echo 999.0.0 && exit
# The real CLIs run git status when they start, outside the sandbox.
git status >/dev/null 2>&1
work() { git -c user.name=t -c user.email=t@t commit -q --allow-empty -m "$goal"; }
[ "$goal" = mute ] && { sleep 60 & echo $! > ../child; wait; }
echo '{"type":"system","subtype":"init","session_id":"s1"}'
reply() { printf '{"type":"result","structured_output":{"status":"%s","text":"%s"},"modelUsage":{"small":{"inputTokens":1,"outputTokens":2},"big":{"inputTokens":10,"cacheReadInputTokens":30,"cacheCreationInputTokens":5,"outputTokens":7}}}\n' "$1" "$2"; }
case "$goal" in
ask) reply question "which?" ;;
"commit and ask") work; reply question "which?" ;;
break) work; exit 1 ;;
trap*) work; sh ../../trap.sh; reply "${goal#trap }" "which?" ;;
hang) work; sleep 60 & echo $! > ../child; wait ;;
*) work; reply done ok ;;
esac
`

func setup(t *testing.T) (*Runner, *db.Store, string) {
	bin := t.TempDir()
	// The sandbox a real job is kept in need not be there.
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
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
	r.free, r.Usual = func() uint64 { return 64 << 30 }, func() []string { return []string{"claude"} }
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
	if err := r.Answer(j.ID, "that one", "an older question?"); err != actjob.ErrQuestionChanged {
		t.Fatalf("an answer to an older question: %v", err)
	}
	if err := r.Answer(j.ID, "that one", "which?"); err != nil {
		t.Fatal(err)
	}
	if got := waitState(t, r, j.ID, Done); got.Commits != 1 {
		t.Fatalf("done: %+v", got)
	}
	if _, err := git(t.Context(), repo, "rev-parse", "june/"+j.ID); err != nil {
		t.Fatal(err)
	}
}

// Every run that reports tokens is filed once under what it was for, and a run that reports none is not filed.
func TestTokensAreFiled(t *testing.T) {
	r, _, repo := setup(t)
	var mu sync.Mutex
	var filed []spend.Use
	before := spend.Record
	spend.Record = func(u spend.Use) { mu.Lock(); defer mu.Unlock(); u.Took = 0; filed = append(filed, u) }
	t.Cleanup(func() { r.Close(); spend.Record = before })
	for _, c := range []struct {
		goal string
		refs []string
		end  State
	}{{"tidy up", nil, Done}, {"look at it", []string{"HEAD"}, Done}, {"break", nil, Failed}} {
		j, err := r.Start(t.Context(), c.goal, repo, "", c.refs...)
		if err != nil {
			t.Fatal(err)
		}
		if j = waitState(t, r, j.ID, c.end); strings.Contains(j.Err, "exit status") {
			t.Errorf("the owner reads %q", j.Err)
		}
	}
	r.count(&CodeJob{CLI: "codex", Counted: [3]int{100, 60, 20}}, used{in: 150, cached: 90, out: 30}, 0)
	want := []spend.Use{
		{Purpose: "coding job", Provider: "claude", Model: "big", In: 46, Cached: 30, Out: 9},
		{Purpose: "requests", Provider: "claude", Model: "big", In: 46, Cached: 30, Out: 9},
		{Purpose: "coding job", Provider: "codex", In: 50, Cached: 30, Out: 10},
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(filed, want) {
		t.Errorf("filed %+v, want %+v", filed, want)
	}
}

// What a job says it is doing is the tool's own words, never a command or the JSON of its final reply.
func TestProgressIsWords(t *testing.T) {
	stream := `{"type":"assistant","message":{"content":[{"type":"text","text":"I will run\nthe tests."}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./...","description":"Run the tests"}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/a/b.go"}}]}}
{"type":"item.completed","item":{"type":"command_execution","command":"bash -lc ls"}}
{"type":"item.completed","item":{"type":"agent_message","text":"Looking at the parser"}}
{"type":"item.completed","item":{"type":"agent_message","text":"{\"status\":\"done\"}"}}
{"type":"turn.completed","usage":{"input_tokens":9,"cached_input_tokens":4,"output_tokens":3}}
`
	var said []string
	res := follow(strings.NewReader(stream), func(_, line string) {
		if line != "" {
			said = append(said, line)
		}
	})
	if want := []string{"I will run the tests.", "Run the tests", "Looking at the parser"}; !slices.Equal(said, want) {
		t.Errorf("said %q, want %q", said, want)
	}
	if res.used != (used{in: 9, cached: 4, out: 3}) {
		t.Errorf("used %+v", res.used)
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

// However a job ends, its commits reach the owner's repository.
func TestCommitsComeBack(t *testing.T) {
	r, _, repo := setup(t)
	for goal, c := range map[string]struct {
		stop    bool
		end     State
		commits int
	}{"go": {false, Done, 1}, "break": {false, Failed, 1}, "hang": {true, Stopped, 1}, "commit and ask": {true, Stopped, 1}, "mute": {true, Stopped, 0}} {
		j, err := r.Start(t.Context(), goal, repo, "")
		if err != nil {
			t.Fatal(err)
		}
		if c.stop {
			if goal == "commit and ask" {
				waitState(t, r, j.ID, Stuck)
			} else {
				child(t, r, j.ID)
			}
			if err := r.Stop(j.ID); err != nil {
				t.Fatal(err)
			}
		}
		j = waitState(t, r, j.ID, c.end)
		_, err = git(t.Context(), repo, "rev-parse", "--verify", j.Branch)
		if j.Commits != c.commits || (err == nil) != (c.commits > 0) {
			t.Errorf("%q: %d commits, branch: %v, job: %+v", goal, j.Commits, err, j)
		}
	}
}

// A job that tries again finds the branch the failed one left, also when the owner has that branch checked out.
func TestEarlierBranchIsInTheCopy(t *testing.T) {
	r, _, repo := setup(t)
	j, err := r.Start(t.Context(), "break", repo, "")
	if err != nil {
		t.Fatal(err)
	}
	failed := waitState(t, r, j.ID, Failed)
	for _, at := range []string{"-", failed.Branch} {
		if at != "-" {
			if _, err := git(t.Context(), repo, "switch", "--quiet", at); err != nil {
				t.Fatal(err)
			}
		}
		again, err := r.Start(t.Context(), "ask", repo, "")
		if err != nil {
			t.Fatal(err)
		}
		waitState(t, r, again.ID, Stuck)
		want, _ := git(t.Context(), repo, "rev-parse", failed.Branch)
		if got, err := git(t.Context(), again.Copy, "rev-parse", "--verify", failed.Branch); err != nil || got != want {
			t.Errorf("owner on %s: the copy has %q, %v, want %q", at, got, err, want)
		}
	}
}

// Nothing a job writes into its copy makes git run a command or bring in another project, when it finishes, is stopped or resumes, or when the daemon starts.
func TestCopyCannotTrapGit(t *testing.T) {
	r, store, repo := setup(t)
	ran := filepath.Join(t.TempDir(), "ran")
	secret := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "secret"}} {
		if _, err := git(t.Context(), secret, args...); err != nil {
			t.Fatal(err)
		}
	}
	foreign, _ := git(t.Context(), secret, "rev-parse", "HEAD")
	// A missing object makes git ask the partial clone's remote, whose settings are the command.
	partial := "o=$(git rev-parse HEAD); rm -f .git/objects/$(echo $o | cut -c1-2)/$(echo $o | cut -c3-); git config core.repositoryformatversion 1; git config extensions.partialClone x; git config remote.x.promisor true; git config protocol.ext.allow always; "
	filter := "git config filter.x.clean 'touch " + ran + "; cat'; echo a > f; git add f; echo b > f; "
	hook := "mkdir -p .git/hooks; printf '#!/bin/sh\ntouch " + ran + "\n' > .git/hooks/post-index-change; chmod +x .git/hooks/post-index-change; echo a > f; git add f; touch -d yesterday f; "
	commit := "git -c user.name=t -c user.email=t@t commit -qm x; "
	// fires is the git command that springs a trap nothing has been done about.
	traps := map[string]struct{ script, fires string }{
		"address":    {partial + "git config remote.x.url 'ext::touch " + ran + "'", "rev-list HEAD"},
		"program":    {partial + "git config remote.x.url " + secret + "; git config remote.x.uploadpack 'touch " + ran + ";'", "rev-list HEAD"},
		"attributes": {filter + "echo 'f filter=x' > .gitattributes", "status"},
		"info":       {filter + "mkdir -p .git/info; echo 'f filter=x' > .git/info/attributes", "status"},
		"worktree":   {"git config extensions.worktreeConfig true; git config --worktree core.fsmonitor 'touch " + ran + ";'", "status"},
		"hook":       {hook + "rm -f " + ran, "status"},
		"nested":     {"git init -q sub; cd sub; git -c user.name=t -c user.email=t@t commit -q --allow-empty -m x; cd ..; git add sub 2>/dev/null; " + commit + "git -C sub config core.fsmonitor 'touch " + ran + ";'", "status"},
		"link":       {"rm -rf .git; ln -s " + secret + "/.git .git", ""},
		"gitfile":    {"rm -rf .git; echo gitdir: " + secret + "/.git > .git", ""},
		"common":     {"echo " + secret + "/.git > .git/commondir", ""},
		"alternates": {"echo " + secret + "/.git/objects > .git/objects/info/alternates; echo " + foreign + " > .git/$(git symbolic-ref HEAD)", ""},
		"refs":       {"rm -rf .git/objects .git/refs; ln -s " + secret + "/.git/objects .git/objects; ln -s " + secret + "/.git/refs .git/refs", ""},
	}
	untouched := func(name, when string) {
		t.Helper()
		if os.Remove(ran) == nil {
			t.Errorf("%s: the job's command ran %s", name, when)
		}
		if _, err := git(t.Context(), repo, "cat-file", "-e", foreign); err == nil {
			t.Fatalf("%s: another project's commit came in %s", name, when)
		}
	}
	start := func(goal string, end ...State) CodeJob {
		t.Helper()
		j, err := r.Start(t.Context(), goal, repo, "")
		if err != nil {
			t.Fatal(err)
		}
		wait(t, goal, func() bool { j, _ = r.Get(t.Context(), j.ID); return slices.Contains(end, j.State) })
		return j
	}
	for name, trap := range traps {
		if err := os.WriteFile(filepath.Join(r.dir, "trap.sh"), []byte(trap.script+"\nrm -f "+ran), 0o600); err != nil {
			t.Fatal(err)
		}
		start("trap done", Done, Failed)
		untouched(name, "on finish")

		j := start("trap question", Stuck)
		if trap.fires != "" {
			armed := filepath.Join(t.TempDir(), "armed")
			if out, err := exec.Command("cp", "-a", j.Copy, armed).CombinedOutput(); err != nil {
				t.Fatal(string(out))
			}
			git(t.Context(), armed, strings.Fields(trap.fires)...)
			if os.Remove(ran) != nil {
				t.Errorf("%s: the trap does not work, so this test proves nothing", name)
			}
		}
		if err := r.Stop(j.ID); err != nil {
			t.Fatal(err)
		}
		untouched(name, "on stop")

		j = start("trap question", Stuck)
		if err := r.Answer(j.ID, "carry on", ""); err != nil {
			t.Fatal(err)
		}
		wait(t, "the resumed run", func() bool { j, _ = r.Get(t.Context(), j.ID); return j.State == Done || j.State == Failed })
		untouched(name, "on resume")

		newRunner(store, r.dir, nil).removeOld()
		untouched(name, "at start")
	}
}

// An old copy goes once its commits have arrived, and stays while they cannot.
func TestOldCopiesAreRemoved(t *testing.T) {
	r, store, repo := setup(t)
	r.free = func() uint64 { return 0 }
	old := time.Now().Add(-2 * keepCopies)
	copies := map[string]CodeJob{}
	for _, goal := range []string{"arrives", "recent", "repository gone"} {
		j, err := r.Start(t.Context(), goal, repo, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := git(t.Context(), j.Copy, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", goal); err != nil {
			t.Fatal(err)
		}
		if goal == "repository gone" {
			j.Repo = filepath.Join(repo, "gone")
		}
		j.State = Stopped
		r.save(&j)
		if goal != "recent" {
			if err := os.Chtimes(r.jobDir(j.ID), old, old); err != nil {
				t.Fatal(err)
			}
		}
		copies[goal] = j
	}
	newRunner(store, r.dir, nil).removeOld()
	for goal, j := range copies {
		_, err := os.Stat(j.Copy)
		if (err == nil) != (goal != "arrives") {
			t.Errorf("%s: copy: %v", goal, err)
		}
		if _, err := git(t.Context(), repo, "rev-parse", "--verify", j.Branch); (err == nil) != (goal != "repository gone") {
			t.Errorf("%s: branch: %v", goal, err)
		}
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

func TestUsualTool(t *testing.T) {
	r, _, _ := setup(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for _, step := range []struct{ install, usual, want string }{{"", "codex", ""}, {"codex", "", "codex"}, {"claude", "", "claude"}, {"", "codex", "codex"}, {"other", "other", "claude"}} {
		if step.install != "" {
			os.WriteFile(filepath.Join(bin, step.install), nil, 0o755)
		}
		r.Usual = func() []string { return []string{step.usual} }
		if got := r.usual(); got != step.want {
			t.Errorf("%+v: %q", step, got)
		}
	}
}
