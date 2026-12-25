// Package codejob runs coding goals through the claude or codex command line, several at once, each in its own clone of the owner's repository.
package codejob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"june/internal/actjob"
	"june/internal/db"
	"june/internal/util"
)

// State is where a code job has got to.
type State string

const (
	Queued  State = "queued"
	Running State = "running"
	Stuck         = State(actjob.Stuck)
	Done          = State(actjob.Done)
	Stopped       = State(actjob.Stopped)
	Failed        = State(actjob.Failed)
)

// CodeJob is one job as it is stored in act_runs.job_json and returned by GET /code/{id}.
type CodeJob struct {
	ID        string    `json:"id"`
	Goal      string    `json:"goal"`
	CLI       string    `json:"cli"`
	Repo      string    `json:"repo"`
	Copy      string    `json:"copy"`
	Branch    string    `json:"branch"`
	Base      string    `json:"base"`
	SessionID string    `json:"session_id"`
	State     State     `json:"state"`
	Question  string    `json:"question"`
	Say       string    `json:"say"`
	Err       string    `json:"err"`
	Last      string    `json:"last"`
	Next      string    `json:"next"`
	PID       int       `json:"pid"`
	Commits   int       `json:"commits"`
	StartedAt time.Time `json:"started_at"`

	// shown is when progress was last announced.
	shown time.Time
}

const (
	maxRunning = 3
	memKept    = 2 << 30
	memPerJob  = 3 << 29
	pumpEvery  = 10 * time.Second
	// showEvery is the shortest time between two announcements of one job's progress.
	showEvery  = 5 * time.Second
	gitTimeout = 2 * time.Minute
	// keepCopies is how long the folder of an ended job stays on disk.
	keepCopies = 7 * 24 * time.Hour
	// dirtyNote is the first status line of a job whose repository had uncommitted changes.
	dirtyNote = "Uncommitted changes in your repository are not in this job's copy."
)

// ErrBadRequest and ErrState mark a caller's mistake, as opposed to a failure of the daemon's own.
var (
	ErrBadRequest = errors.New("bad code job request")
	ErrState      = errors.New("the job is not in a state for that")
)

// Runner owns every code job of this daemon.
type Runner struct {
	store *db.Store
	dir   string
	emit  func(CodeJob)
	free  func() uint64

	mu     sync.Mutex
	jobs   map[string]*CodeJob
	procs  map[string]*exec.Cmd
	next   uint64
	closed bool
	wg     sync.WaitGroup
}

// New loads the unfinished jobs, queues those a dead daemon left running, and starts launching. Input: the store, the folder job copies go under, and a sink for state changes, which may be nil. Output: the runner; call Close when the daemon ends.
func New(store *db.Store, dir string, emit func(CodeJob)) (*Runner, error) {
	r := newRunner(store, dir, emit)
	if err := r.load(); err != nil {
		return nil, err
	}
	go func() {
		for !r.pump() {
			time.Sleep(pumpEvery)
		}
	}()
	return r, nil
}

func newRunner(store *db.Store, dir string, emit func(CodeJob)) *Runner {
	if emit == nil {
		emit = func(CodeJob) {}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return &Runner{store: store, dir: dir, emit: emit, free: memAvailable, jobs: map[string]*CodeJob{}, procs: map[string]*exec.Cmd{}}
}

func (r *Runner) load() error {
	ctx := context.Background()
	most, err := r.store.MaxActJobNumber(ctx)
	if err != nil {
		return err
	}
	r.next = most
	rows, err := r.store.UnfinishedActJobs(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		var j CodeJob
		if !strings.HasPrefix(row.ID, db.CodeJobPrefix) || json.Unmarshal(row.Checkpoint, &j) != nil {
			continue
		}
		r.jobs[j.ID] = &j
		if j.State == Running {
			sweep(r.jobDir(j.ID))
			j.State, j.PID = Queued, 0
			if j.SessionID != "" {
				j.Next = "You were interrupted. Carry on with the goal."
			}
			r.save(&j)
		}
	}
	r.removeOld()
	return nil
}

// removeOld deletes the folders of jobs that ended longer ago than keepCopies. A finished job's commits are already in the owner's repository.
func (r *Runner) removeOld() {
	entries, _ := os.ReadDir(r.dir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(e.Name(), db.CodeJobPrefix) || r.jobs[e.Name()] != nil || time.Since(info.ModTime()) < keepCopies {
			continue
		}
		if err := os.RemoveAll(r.jobDir(e.Name())); err != nil {
			slog.Warn("code job: could not remove an old copy", "job", e.Name(), "error", err)
		}
	}
}

func (r *Runner) jobDir(id string) string { return filepath.Join(r.dir, id) }

// Start clones the repository and queues a job for it. Input: the goal, a directory inside a git repository, and "claude" (the default) or "codex". Output: the new job.
func (r *Runner) Start(ctx context.Context, goal, dir, cli string) (CodeJob, error) {
	if cli == "" {
		cli = "claude"
	}
	goal = strings.TrimSpace(goal)
	if goal == "" || dir == "" || (cli != "claude" && cli != "codex") {
		return CodeJob{}, fmt.Errorf("%w: it needs a goal, a dir, and a cli that is claude or codex", ErrBadRequest)
	}
	repo, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return CodeJob{}, fmt.Errorf("%w: %q is not a git repository", ErrBadRequest, dir)
	}
	base, err := git(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return CodeJob{}, fmt.Errorf("%w: %q has no commit", ErrBadRequest, dir)
	}
	changes, err := git(ctx, repo, "status", "--porcelain")
	if err != nil {
		return CodeJob{}, err
	}

	r.mu.Lock()
	r.next++
	id := db.CodeJobPrefix + strconv.FormatUint(r.next, 10)
	r.mu.Unlock()
	j := &CodeJob{ID: id, Goal: goal, CLI: cli, Repo: repo, Copy: filepath.Join(r.jobDir(id), "copy"), Branch: "june/" + id, Base: base, State: Queued, Next: goal, StartedAt: time.Now()}
	if changes != "" {
		j.Last = dirtyNote
	}
	if err := os.MkdirAll(r.jobDir(id), 0o700); err != nil {
		return CodeJob{}, err
	}
	for _, args := range [][]string{{"clone", "--local", "--quiet", repo, j.Copy}, {"-C", j.Copy, "remote", "remove", "origin"}, {"-C", j.Copy, "switch", "--quiet", "-c", j.Branch}} {
		if _, err := git(ctx, repo, args...); err != nil {
			return CodeJob{}, err
		}
	}
	// The job cannot read the owner's global git config, so its copy carries the name and email it commits with.
	for _, key := range []string{"user.name", "user.email"} {
		if value, err := git(ctx, repo, "config", key); err == nil {
			if _, err := git(ctx, j.Copy, "config", key, value); err != nil {
				return CodeJob{}, err
			}
		}
	}
	r.mu.Lock()
	r.jobs[id] = j
	err = r.save(j)
	out := *j
	r.mu.Unlock()
	if err != nil {
		return CodeJob{}, err
	}
	r.emit(out)
	r.pump()
	return r.Get(ctx, id)
}

// Get returns a job, running or finished.
func (r *Runner) Get(ctx context.Context, id string) (CodeJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.jobs[id]; j != nil {
		return *j, nil
	}
	var j CodeJob
	row, err := r.store.ActJob(ctx, id)
	if err != nil {
		return j, err
	}
	if !strings.HasPrefix(id, db.CodeJobPrefix) {
		return j, fmt.Errorf("%w: %s is not a code job", ErrBadRequest, id)
	}
	return j, json.Unmarshal(row.Checkpoint, &j)
}

// Answer queues a stuck job again with the owner's answer.
func (r *Runner) Answer(id, text string) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: the answer is empty", ErrBadRequest)
	}
	err := r.change(id, func(j *CodeJob) error {
		if j.State != Stuck {
			return fmt.Errorf("%w: %s is %s, not waiting for an answer", ErrState, id, j.State)
		}
		j.State, j.Next, j.Question = Queued, text, ""
		return nil
	})
	if err == nil {
		r.pump()
	}
	return err
}

// Stop ends a job and kills every process it started.
func (r *Runner) Stop(id string) error {
	return r.change(id, func(j *CodeJob) error {
		if j.State != Queued && j.State != Running && j.State != Stuck {
			return fmt.Errorf("%w: %s has already ended", ErrState, id)
		}
		j.State, j.Question = Stopped, ""
		r.kill(id)
		return nil
	})
}

// change applies fn to a live job under the lock, then saves and announces it.
func (r *Runner) change(id string, fn func(*CodeJob) error) error {
	r.mu.Lock()
	j := r.jobs[id]
	if j == nil {
		r.mu.Unlock()
		return fmt.Errorf("%w: there is no unfinished job %s", ErrState, id)
	}
	if err := fn(j); err != nil {
		r.mu.Unlock()
		return err
	}
	err := r.save(j)
	out := *j
	r.mu.Unlock()
	r.emit(out)
	return err
}

// save writes a job's row; the caller holds the lock or is the only user.
func (r *Runner) save(j *CodeJob) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	err = r.store.SaveActJob(ctx, db.ActJobRow{ID: j.ID, Goal: j.Goal, Brain: j.CLI, State: string(j.State), Answer: j.Say, Error: j.Err, DurationMS: time.Since(j.StartedAt).Milliseconds(), Checkpoint: b})
	if err != nil {
		slog.Error("code job: could not save", "job", j.ID, "error", err)
	}
	return err
}

// room says whether one more job may start, given the free memory in bytes and the number running.
func room(free uint64, running int) bool {
	return running < maxRunning && free > memKept && (free-memKept)/memPerJob > uint64(running)
}

// memAvailable reads MemAvailable in bytes. Where there is no /proc/meminfo it answers enough for one job at a time.
func memAvailable() uint64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return memKept + memPerJob
	}
	_, rest, _ := strings.Cut(string(b), "MemAvailable:")
	f := strings.Fields(rest)
	if len(f) == 0 {
		return memKept + memPerJob
	}
	kb, _ := strconv.ParseUint(f[0], 10, 64)
	return kb << 10
}

// pump starts queued jobs, oldest first, while there is room. Output: true once the runner is closed.
func (r *Runner) pump() bool {
	r.mu.Lock()
	var queued []*CodeJob
	for _, j := range r.jobs {
		if j.State == Queued && r.procs[j.ID] == nil {
			queued = append(queued, j)
		}
	}
	slices.SortFunc(queued, func(a, b *CodeJob) int { return a.StartedAt.Compare(b.StartedAt) })
	var started []CodeJob
	for _, j := range queued {
		if r.closed || !room(r.free(), len(r.procs)) {
			break
		}
		r.launch(j)
		started = append(started, *j)
	}
	closed := r.closed
	r.mu.Unlock()
	for _, j := range started {
		r.emit(j)
	}
	return closed
}

// launch starts one run of a job's CLI; the caller holds the lock.
func (r *Runner) launch(j *CodeJob) {
	cmd, err := command(r.jobDir(j.ID), j)
	if err != nil {
		j.State, j.Err = Failed, err.Error()
		r.save(j)
		return
	}
	j.State = Running
	r.procs[j.ID] = cmd
	started := make(chan struct{})
	r.wg.Add(1)
	go r.run(j, cmd, started)
	<-started
	r.save(j)
}

// run starts cmd, follows its stream to the end and files the result.
func (r *Runner) run(j *CodeJob, cmd *exec.Cmd, started chan struct{}) {
	defer r.wg.Done()
	// The parent-death signal follows the thread that started the child, so this goroutine keeps its thread until the child ends.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	// A pipe of our own with WaitDelay, so a process the CLI left holding stdout cannot keep the run open.
	stdout, sink := io.Pipe()
	cmd.Stdout = sink
	cmd.WaitDelay = 2 * time.Second
	util.DieWithDaemon(cmd)
	release, err := util.StartProcessGroup(cmd)
	if err == nil {
		util.KillWithDaemon(cmd)
		j.PID = cmd.Process.Pid
	}
	close(started)
	var res result
	if err == nil {
		followed := make(chan struct{})
		go func() {
			defer close(followed)
			res = follow(stdout, j.CLI, func(session, line string) { r.progress(j, session, line) })
		}()
		err = cmd.Wait()
		sink.Close()
		<-followed
		release()
	}
	sweep(r.jobDir(j.ID))
	if j.CLI == "codex" {
		res = codexResult(r.jobDir(j.ID))
	}
	r.finish(j, res, err, util.LogHead(stderr.String()))
	r.pump()
}

// progress records the session id and the latest progress line of a run, and announces the line unless one was announced moments ago.
func (r *Runner) progress(j *CodeJob, session, line string) {
	r.mu.Lock()
	if session != "" && session != j.SessionID {
		j.SessionID = session
		r.save(j)
	}
	if line != "" {
		j.Last = line
	}
	show := line != "" && time.Since(j.shown) > showEvery
	if show {
		j.shown = time.Now()
	}
	out := *j
	r.mu.Unlock()
	if show {
		r.emit(out)
	}
}

// finish moves a job whose process has ended to stuck, done or failed. A stopped job and a closing daemon keep the state they have.
func (r *Runner) finish(j *CodeJob, res result, runErr error, stderr string) {
	r.mu.Lock()
	live := !r.closed && j.State == Running
	r.mu.Unlock()
	var commits int
	var fetchErr error
	if live && res.Status == "done" {
		commits, fetchErr = fetch(j)
	}
	r.mu.Lock()
	delete(r.procs, j.ID)
	if r.closed || j.State != Running {
		r.mu.Unlock()
		return
	}
	j.PID, j.Next = 0, ""
	switch {
	case res.Status == "question":
		j.State, j.Question = Stuck, res.Text
	case res.Status == "done" && fetchErr == nil:
		j.State, j.Say, j.Commits = Done, res.Text, commits
	case res.Status == "done":
		j.State, j.Say, j.Err = Failed, res.Text, "bringing the branch back: "+fetchErr.Error()
	default:
		j.State, j.Err = Failed, strings.TrimSpace(fmt.Sprintf("the run ended without a result: %v %s %s", runErr, res.Text, stderr))
	}
	r.save(j)
	out := *j
	r.mu.Unlock()
	r.emit(out)
}

// fetch adds the job's branch to the owner's repository without touching their files. Output: the number of commits the job made.
func fetch(j *CodeJob) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	ref := "refs/heads/" + j.Branch
	if _, err := git(ctx, j.Repo, "fetch", "--quiet", "--no-tags", j.Copy, ref+":"+ref); err != nil {
		return 0, err
	}
	n, err := git(ctx, j.Repo, "rev-list", "--count", j.Base+".."+ref)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(n)
}

func (r *Runner) kill(id string) {
	if cmd := r.procs[id]; cmd != nil && cmd.Process != nil {
		util.KillProcessGroup(cmd)
	}
	sweep(r.jobDir(id))
}

// Close kills every job's processes and leaves their rows running, so the next daemon resumes them.
func (r *Runner) Close() {
	r.mu.Lock()
	r.closed = true
	for id := range r.procs {
		r.kill(id)
	}
	r.mu.Unlock()
	r.wg.Wait()
}

// git runs one git command in dir. Output: its trimmed stdout.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	util.HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("git %s: %s", args[0], util.LogHead(string(exit.Stderr)))
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}
