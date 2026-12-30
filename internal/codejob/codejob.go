// Package codejob runs coding goals through a coding tool's command line, several at once, each in its own clone of the owner's repository.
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
	"june/internal/spend"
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
	ID        string `json:"id"`
	Goal      string `json:"goal"`
	CLI       string `json:"cli"`
	Repo      string `json:"repo"`
	Copy      string `json:"copy"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	SessionID string `json:"session_id"`
	State     State  `json:"state"`
	Question  string `json:"question"`
	Say       string `json:"say"`
	Err       string `json:"err"`
	Last      string `json:"last"`
	Next      string `json:"next"`
	PID       int    `json:"pid"`
	Commits   int    `json:"commits"`
	// Arrived says that the commits of an ended job are in the owner's repository.
	Arrived bool `json:"arrived"`
	// Review marks a job that only reads somebody else's change: nothing comes back from its folder, which goes when it ends.
	Review bool `json:"review,omitempty"`
	// Ask is what a review asks of the tool, and Report the part of its reply under "review" when Ask names a shape for it.
	Ask       Ask       `json:"ask,omitzero"`
	Report    string    `json:"report,omitempty"`
	StartedAt time.Time `json:"started_at"`
	// EndedAt is when the job last stopped running: done, failed or with a question.
	EndedAt time.Time `json:"ended_at,omitzero"`
	// Counted is the input, cached and output tokens filed so far, for a tool that reports those of the whole session.
	Counted [3]int `json:"counted"`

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

// notBack is what the owner reads when fetch failed.
const notBack = "Its commits could not be brought into your repository, and are still in the job's own copy."

// ErrBadRequest marks a job that cannot start as it was asked for, as opposed to a failure of the daemon's own.
var ErrBadRequest = errors.New("bad code job request")

// ErrTool means the coding tool is there and cannot be used as it is, for example because it is too old.
var ErrTool = errors.New("the coding tool cannot be used")

// Runner owns every code job of this daemon.
type Runner struct {
	store *db.Store
	dir   string
	emit  func(j CodeJob, moved bool)
	free  func() uint64

	// Usual lists the coding tools a job that names none may run on, best first: the owner's choice, then those they used last.
	Usual func() []string
	// Projects lists the folders of the owner's projects, latest first, for a dir given by name.
	Projects func() []string

	mu     sync.Mutex
	jobs   map[string]*CodeJob
	procs  map[string]*exec.Cmd
	next   uint64
	closed bool
	wg     sync.WaitGroup
	// fetching lets one branch come back at a time. It is taken before mu.
	fetching sync.Mutex
}

// New loads the unfinished jobs, queues those a dead daemon left running, and starts launching. Input: the store, the folder job copies go under, and a sink for changes, which may be nil; moved tells a new state or question from mere progress. Output: the runner; call Close when the daemon ends.
func New(store *db.Store, dir string, emit func(j CodeJob, moved bool)) (*Runner, error) {
	r := newRunner(store, dir, emit)
	if err := r.load(); err != nil {
		return nil, err
	}
	r.wg.Go(r.removeOld)
	go func() {
		for !r.pump() {
			time.Sleep(pumpEvery)
		}
	}()
	return r, nil
}

func newRunner(store *db.Store, dir string, emit func(j CodeJob, moved bool)) *Runner {
	if emit == nil {
		emit = func(CodeJob, bool) {}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return &Runner{store: store, dir: dir, emit: emit, free: memAvailable, Usual: Names, jobs: map[string]*CodeJob{}, procs: map[string]*exec.Cmd{}}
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
		if j.Review {
			// Whoever asked for the account is gone, and asks again.
			sweep(r.jobDir(j.ID))
			j.State = Stopped
			r.bringBack(&j)
			r.save(&j)
		}
		if j.State == Running {
			sweep(r.jobDir(j.ID))
			j.State, j.PID = Queued, 0
			if j.SessionID != "" {
				j.Next = "You were interrupted. Carry on with the goal."
			}
			r.save(&j)
		}
	}
	return nil
}

// removeOld brings back the branches a daemon that died left in the copies of ended jobs, and deletes the copies older than keepCopies whose commits have arrived.
func (r *Runner) removeOld() {
	entries, _ := os.ReadDir(r.dir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(e.Name(), db.CodeJobPrefix) {
			continue
		}
		// The row is read before the live jobs, so a job that starts meanwhile is seen as live.
		row, err := r.store.ActJob(context.Background(), e.Name())
		r.mu.Lock()
		skip := r.closed || r.jobs[e.Name()] != nil
		r.mu.Unlock()
		var j CodeJob
		if skip || err != nil || json.Unmarshal(row.Checkpoint, &j) != nil {
			continue
		}
		before := j
		r.bringBack(&j)
		if j != before {
			row.Checkpoint, _ = json.Marshal(&j)
			row.Error = j.Err
			if err := r.store.SaveActJob(context.Background(), row); err != nil {
				slog.Error("code job: could not save", "job", j.ID, "error", err)
			}
		}
		if j.Arrived && time.Since(info.ModTime()) > keepCopies {
			if err := os.RemoveAll(r.jobDir(j.ID)); err != nil {
				slog.Warn("code job: could not remove an old copy", "job", j.ID, "error", err)
			}
		}
	}
}

func (r *Runner) jobDir(id string) string { return filepath.Join(r.dir, id) }

// Ask is how a review job runs. Tool is one of Names, or "" for the owner's usual one, Model and Effort are the tool's own names, "" for its usual ones, Shape is the JSON schema of an object the reply must also hold under "review", "" for none.
type Ask struct {
	Tool   string `json:"tool,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Shape  string `json:"shape,omitempty"`
}

// StartReview is Start for a job that only reads the change at ref, run as ask says.
func (r *Runner) StartReview(ctx context.Context, goal, dir, ref string, ask Ask) (CodeJob, error) {
	return r.start(ctx, goal, dir, ask.Tool, ask, ref)
}

// Start clones the repository and queues a job for it. Input: the goal, a directory inside a git repository, a tool from Names or "" for the owner's usual one, and for a review one ref of the repository, which the copy gets as the branch "pr". Output: the new job.
func (r *Runner) Start(ctx context.Context, goal, dir, cli string, refs ...string) (CodeJob, error) {
	return r.start(ctx, goal, dir, cli, Ask{}, refs...)
}

func (r *Runner) start(ctx context.Context, goal, dir, cli string, ask Ask, refs ...string) (_ CodeJob, failed error) {
	if cli == "" {
		cli = r.usual()
	}
	goal = strings.TrimSpace(goal)
	if goal == "" || dir == "" {
		return CodeJob{}, fmt.Errorf("%w: it needs a goal and a dir", ErrBadRequest)
	}
	// A missing tool is told apart from a bad folder by exec.ErrNotFound, so the owner can be told which it is.
	if !slices.Contains(Names(), cli) {
		return CodeJob{}, fmt.Errorf("%w: %w: it needs one of these coding tools installed: %s", ErrBadRequest, exec.ErrNotFound, strings.Join(Names(), ", "))
	}
	if err := checkLimits(ctx, cli); err != nil {
		return CodeJob{}, fmt.Errorf("%w: %w: %w", ErrBadRequest, ErrTool, err)
	}
	dir, err := r.Dir(ctx, dir)
	if err != nil {
		return CodeJob{}, err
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
	j := &CodeJob{ID: id, Goal: goal, CLI: cli, Repo: repo, Copy: filepath.Join(r.jobDir(id), "copy"), Branch: branches + id, Base: base, State: Queued, Next: goal, StartedAt: time.Now(), Review: len(refs) > 0, Ask: ask}
	if changes != "" {
		j.Last = dirtyNote
	}
	if err := os.MkdirAll(r.jobDir(id), 0o700); err != nil {
		return CodeJob{}, err
	}
	defer func() {
		if failed != nil {
			os.RemoveAll(r.jobDir(id))
		}
	}()
	steps := [][]string{{"clone", "--local", "--dissociate", "--quiet", repo, j.Copy}}
	for _, ref := range refs {
		steps = [][]string{{"-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false", "clone", "--dissociate", "--quiet", repo, j.Copy},
			{"-C", j.Copy, "fetch", "--quiet", "--no-tags", "--update-shallow", "origin", ref + ":refs/heads/pr"}}
	}
	if !j.Review {
		// The branches of earlier jobs come along, so a job that tries again can go on from one after origin is gone. The owner may have one of them checked out, which the copy then has checked out too.
		steps = append(steps, []string{"-C", j.Copy, "fetch", "--quiet", "--no-tags", "--update-head-ok", "origin", "refs/heads/" + branches + "*:refs/heads/" + branches + "*"})
	}
	for _, args := range append(steps, []string{"-C", j.Copy, "remote", "remove", "origin"}, []string{"-C", j.Copy, "switch", "--quiet", "-C", j.Branch}) {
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
	config, err := os.ReadFile(filepath.Join(j.Copy, ".git", "config"))
	if err != nil {
		return CodeJob{}, err
	}
	if err := os.WriteFile(filepath.Join(r.jobDir(id), gitConfig), config, 0o600); err != nil {
		return CodeJob{}, err
	}
	r.mu.Lock()
	if err = r.save(j); err == nil {
		r.jobs[id] = j
	}
	out := *j
	r.mu.Unlock()
	if err != nil {
		return CodeJob{}, err
	}
	r.emit(out, true)
	r.pump()
	return r.Get(ctx, id)
}

// usual is the first installed tool of those in Usual and then of all, or "" when none is installed.
func (r *Runner) usual() string {
	installed := Installed()
	for _, name := range append(r.Usual(), Names()...) {
		if slices.Contains(installed, name) {
			return name
		}
	}
	return ""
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
		return j, fmt.Errorf("%s is not a code job", id)
	}
	return j, json.Unmarshal(row.Checkpoint, &j)
}

// Answer queues a stuck job again with the owner's answer. Input: the id, the answer, and the question it was written for, or "" when the caller does not know it.
func (r *Runner) Answer(id, text, question string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("the answer is empty")
	}
	err := r.change(id, func(j *CodeJob) error {
		if j.State != Stuck {
			return fmt.Errorf("%s is %s, not waiting for an answer", id, j.State)
		}
		if question != "" && question != j.Question {
			return actjob.ErrQuestionChanged
		}
		j.State, j.Next, j.Question = Queued, text, ""
		return nil
	})
	if err == nil {
		r.pump()
	}
	return err
}

// Stop ends a job, kills every process it started and brings its commits back.
func (r *Runner) Stop(id string) error {
	var stopped *CodeJob
	err := r.change(id, func(j *CodeJob) error {
		if j.State != Queued && j.State != Running && j.State != Stuck {
			return fmt.Errorf("%s has already ended", id)
		}
		j.State, j.Question = Stopped, ""
		r.kill(id)
		stopped = j
		return nil
	})
	if err != nil {
		return err
	}
	r.bringBack(stopped)
	return r.change(id, func(*CodeJob) error { return nil })
}

// change applies fn to a live job under the lock, then saves and announces it.
func (r *Runner) change(id string, fn func(*CodeJob) error) error {
	r.mu.Lock()
	j := r.jobs[id]
	if j == nil {
		r.mu.Unlock()
		return fmt.Errorf("there is no unfinished job %s", id)
	}
	if err := fn(j); err != nil {
		r.mu.Unlock()
		return err
	}
	err := r.save(j)
	out := *j
	r.mu.Unlock()
	r.emit(out, true)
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
		r.emit(j, true)
	}
	return closed
}

// launch starts one run of a job's CLI; the caller holds the lock.
func (r *Runner) launch(j *CodeJob) {
	j.State = Running
	cmd, err := command(r.jobDir(j.ID), j)
	if err != nil {
		r.wg.Go(func() { r.finish(j, result{}, err, "") })
		return
	}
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
	t := tools[j.CLI]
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
	began := time.Now()
	if err == nil {
		followed := make(chan struct{})
		go func() {
			defer close(followed)
			res = follow(stdout, func(session, line string) { r.progress(j, session, line) })
		}()
		err = cmd.Wait()
		sink.Close()
		<-followed
		release()
	}
	sweep(r.jobDir(j.ID))
	r.count(j, res.used, time.Since(began))
	if t.result != nil {
		res = t.result(r.jobDir(j.ID))
	}
	r.finish(j, res, err, util.LogHead(stderr.String()))
	r.pump()
}

// count files the tokens a run reported, and nothing when it reported none.
func (r *Runner) count(j *CodeJob, u used, took time.Duration) {
	if u.in+u.out == 0 {
		return
	}
	use := spend.Use{Purpose: spend.CodingJob, Provider: j.CLI, Model: u.model, In: u.in, Cached: u.cached, Out: u.out, Took: took}
	if j.Review {
		use.Purpose = spend.Requests
	}
	if tools[j.CLI].adds {
		r.mu.Lock()
		before := j.Counted
		j.Counted = [3]int{u.in, u.cached, u.out}
		r.mu.Unlock()
		use.In, use.Cached, use.Out = max(u.in-before[0], 0), max(u.cached-before[1], 0), max(u.out-before[2], 0)
	}
	spend.Record(use)
}

// progress records the session id and the latest progress line of a run, and announces the line unless one was announced moments ago.
func (r *Runner) progress(j *CodeJob, session, line string) {
	r.mu.Lock()
	if session != "" && session != j.SessionID {
		j.SessionID, j.Counted = session, [3]int{}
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
		r.emit(out, false)
	}
}

// finish moves a job whose process has ended to stuck, done or failed. A stopped job and a closing daemon keep the state they have.
func (r *Runner) finish(j *CodeJob, res result, runErr error, stderr string) {
	r.mu.Lock()
	live := !r.closed && j.State == Running
	r.mu.Unlock()
	if live && res.Status != "question" {
		r.bringBack(j)
	}
	r.mu.Lock()
	delete(r.procs, j.ID)
	if r.closed || j.State != Running {
		r.mu.Unlock()
		return
	}
	j.PID, j.Next, j.EndedAt = 0, "", time.Now()
	switch {
	case res.Status == "question":
		j.State, j.Question = Stuck, res.Text
	case res.Status == "done" && j.Arrived:
		j.State, j.Say, j.Report = Done, res.Text, string(res.Review)
	case res.Status == "done":
		j.State, j.Say = Failed, res.Text
	default:
		slog.Warn("code job: a run ended without a result", "job", j.ID, "error", runErr, "said", util.LogHead(res.Text), "stderr", stderr)
		// What the tool said last can go over into the raw answer of its server.
		said, _, _ := strings.Cut(res.Text, "{")
		j.State, j.Err = Failed, util.OneLine("The coding tool stopped before it was done. "+said+" "+j.Err)
	}
	r.save(j)
	out := *j
	r.mu.Unlock()
	r.emit(out, true)
}

// bringBack fetches an ended job's branch unless it has arrived, and records the outcome in the job.
func (r *Runner) bringBack(j *CodeJob) {
	r.fetching.Lock()
	defer r.fetching.Unlock()
	r.mu.Lock()
	j.Arrived = j.Arrived || j.Review
	arrived := j.Arrived
	r.mu.Unlock()
	if j.Review {
		if err := os.RemoveAll(r.jobDir(j.ID)); err != nil {
			slog.Warn("code job: could not remove a review's copy", "job", j.ID, "error", err)
		}
	}
	if arrived {
		return
	}
	commits, err := fetch(j)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		j.Commits, j.Arrived = commits, true
		return
	}
	slog.Warn("code job: could not bring the branch back", "job", j.ID, "error", err)
	if !strings.Contains(j.Err, notBack) {
		j.Err = strings.TrimSpace(j.Err + " " + notBack)
	}
}

// branches begins the name of every branch a job leaves in the owner's repository.
const branches = "june/"

// uploadPack is the only git program that opens a job's copy. The job can write that repository's config, so nothing there may make git fetch, which could run a command of the job's choosing.
const uploadPack = "GIT_ALLOW_PROTOCOL=none GIT_NO_LAZY_FETCH=1 git-upload-pack"

// fetch adds what a job's copy has checked out to the owner's repository as the job's branch, without touching their files. Output: the number of commits the job made; without any there is no branch.
func fetch(j *CodeJob) (int, error) {
	if err := restoreGit(j.Copy); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	ref := "refs/heads/" + j.Branch
	if _, err := git(ctx, j.Repo, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--upload-pack", uploadPack, j.Copy, "HEAD:"+ref); err != nil {
		return 0, err
	}
	out, err := git(ctx, j.Repo, "rev-list", "--count", j.Base+".."+ref)
	if err != nil {
		return 0, err
	}
	if out == "0" {
		_, err = git(ctx, j.Repo, "update-ref", "-d", ref)
	}
	n, _ := strconv.Atoi(out)
	return n, err
}

// gitConfig is the copy's .git/config as Start left it, kept in the job's folder, where the job cannot write.
const gitConfig = "gitconfig"

// restoreGit takes back what git obeys or runs in a job's copy, since the CLI and June run git there outside the sandbox. Input: the copy. Output: an error when its .git leads elsewhere, which would bring another project's files into the owner's repository.
func restoreGit(clone string) error {
	config, err := os.ReadFile(filepath.Join(filepath.Dir(clone), gitConfig))
	if err != nil {
		return err
	}
	gitDir := filepath.Join(clone, ".git")
	if info, err := os.Lstat(gitDir); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is no longer a folder", gitDir)
	}
	for _, name := range []string{"config", "config.worktree", "hooks", "info", "modules", "commondir"} {
		if err := os.RemoveAll(filepath.Join(gitDir, name)); err != nil {
			return err
		}
	}
	err = filepath.WalkDir(gitDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s leads outside the job's copy", path)
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, name := range []string{"alternates", "http-alternates"} {
		if err := os.RemoveAll(filepath.Join(gitDir, "objects", "info", name)); err != nil {
			return err
		}
	}
	// git status also runs inside a repository nested in the copy, by that one's own config.
	err = filepath.WalkDir(clone, func(path string, d os.DirEntry, err error) error {
		if err != nil || !strings.EqualFold(d.Name(), ".git") {
			return err
		}
		if path != gitDir {
			err = os.RemoveAll(path)
		}
		if err == nil && d.IsDir() {
			return filepath.SkipDir
		}
		return err
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(gitDir, "config"), config, 0o600)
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
