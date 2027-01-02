// Package work builds the list of what needs the user, what is in progress, what is done and what has not started, from session files and the store.
package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"june/internal/actjob"
	"june/internal/codejob"
	"june/internal/db"
	"june/internal/memory"
	"june/internal/pulls"
	"june/internal/util"
)

// State is which list an item is in.
type State string

const (
	NeedsYou   State = "needs_you"
	InProgress State = "in_progress"
	Done       State = "done"
	NotStarted State = "not_started"
	SetAside   State = "set_aside"
)

// The marks a user can put on an item, besides "" which clears it. MarkHidden sets it aside.
const (
	MarkDone   = "done"
	MarkHidden = "hidden"
)

// jobStopped is what the owner reads about a job that failed for a reason nothing names.
const jobStopped = "This job stopped before it was finished."

// stopped says in one plain sentence why a job failed: the sentence Why names for its error, as for a failed step, and jobStopped when Why is not wired or knows none.
func (s *Service) stopped(raw string) string {
	if s.Why != nil && raw != "" {
		if say := s.Why(errors.New(raw)); say != "" {
			return say
		}
	}
	return jobStopped
}

// DefaultDays is how far back the list looks when the caller names no number.
const DefaultDays = 7

const (
	runningFor = 10 * time.Minute
	// askedFor is how long a question in the owner's own session counts as needing them.
	askedFor  = 8 * time.Hour
	activeFor = 2 * 24 * time.Hour
	prRecheck = 10 * time.Minute
	prTimeout = 20 * time.Second
	// watchEvery is how often the session files are looked at. The list is announced when one has changed, and every announceEvery looks for what changes with time.
	watchEvery    = 10 * time.Second
	announceEvery = 3
	saveEvery     = 200
	// savedFor is how long the cache file is left alone after a write. What was read since is read again after a restart.
	savedFor      = time.Minute
	cacheFileName = "work-sessions.json"
	chatsAsked    = 3
	// chatSource marks a question about a chat that may be private, which is never shown to the brain.
	chatSource = "chat"
)

// Item is one line of the list. Asks means one of June's jobs is waiting for an answer to Question, which can be sent from here. Tool is the coding tool it runs in, and Resume the shell command that reopens a session.
type Item struct {
	ID       string `json:"id"`
	State    State  `json:"state"`
	Title    string `json:"title"`
	Question string `json:"question"`
	// Review is what June found on a pull request that waits for the owner, for an item of source "review".
	Review *pulls.Record `json:"review,omitempty"`
	// Draft is the whole stored reply of a ready draft, which a press on send gives back.
	Draft string `json:"draft"`
	// Message is all a waiting session said since the owner's last words, and Answered means it is the reply to their typed words, with the earlier question still to be judged or still open.
	Message  string `json:"message,omitempty"`
	Answered bool   `json:"answered,omitempty"`
	Asks     bool   `json:"asks"`
	// Say means the owner's words can be given to the session from here (see Service.Say).
	Say bool `json:"say"`
	// SayLater means they cannot yet, since the session is still open somewhere June cannot type into, but can once it has ended.
	SayLater bool `json:"say_later"`
	// Allow means Question is something the session was refused, which a press can allow it for one turn (see Service.Allow).
	Allow   bool      `json:"allow"`
	Running bool      `json:"running"`
	Source  string    `json:"source"`
	Link    string    `json:"link"`
	Dir     string    `json:"dir"`
	Branch  string    `json:"branch"`
	PR      string    `json:"pr"`
	Tool    string    `json:"tool"`
	Resume  string    `json:"resume"`
	LastAt  time.Time `json:"last_at"`

	// pull is the state of the pull request, as gh names it.
	pull string
	// key is what presses on it are counted by besides its source, and mark the mark it carries.
	key, mark string
	// due is when it has to be done, if June has read that from its words.
	due due
	// back is what an Answered item was brought back for.
	back held
	// said is the end of the session's last reply, which the page's writer reads for an item that waits for the owner.
	said string
	// past is a waiting session's exchanges before that reply, and second the other model that could look at it, "" when there is none or too little to look at.
	// asked is the owner's last words to it.
	past          []exchange
	asked, second string
	// more is the raw words behind an item's question, shown behind the fold, and say what a finished job of June's reported it did.
	more, say string
	// goal is all that a job of June's was told to do, of which the title is the first line.
	goal string
	// ended is when a finished job of June's stopped, and left whether a failed one brought commits back on its branch.
	ended time.Time
	left  bool
	// failed means the item is a job that ended in an error.
	failed bool
}

// Headline is the count in each state and the first item the page says needs the owner, which the bar's pill shows.
type Headline struct {
	NeedsYou   int   `json:"needs_you"`
	InProgress int   `json:"in_progress"`
	Done       int   `json:"done"`
	NotStarted int   `json:"not_started"`
	SetAside   int   `json:"set_aside"`
	Ask        *Item `json:"ask"`
}

// String says the counts in words, for people and for the brain.
func (h Headline) String() string {
	return fmt.Sprintf("%d need you, %d in progress, %d done, %d not started", h.NeedsYou, h.InProgress, h.Done, h.NotStarted)
}

// front names in the headline the first item page says needs the owner, so the pill and the list show the same one.
func (l *List) front(page *Page) {
	if i := slices.IndexFunc(l.Items, func(it Item) bool { return len(page.Needs) > 0 && it.ID == page.Needs[0] }); i >= 0 {
		l.Headline.Ask = &l.Items[i]
	}
}

// List is the headline, every item, newest first, and the page about them.
type List struct {
	Headline Headline `json:"headline"`
	Items    []Item   `json:"items"`
	Page     *Page    `json:"page"`
	// Day is today's stretches in which the owner was seen at work and those of the last earlier day with any, within a week.
	Day []Day `json:"day"`
	// Writing means June is writing the next page now.
	Writing bool `json:"writing"`
}

type pull struct {
	State   string    `json:"state"`
	Checked time.Time `json:"checked"`
}

func (p pull) final() bool { return p.State == "MERGED" || p.State == "CLOSED" }

// cache is what the service keeps in its file. Page is the last page written, Written the facts behind it, and Dues what June read about when each item is due.
type cache struct {
	Files   map[string]session `json:"files"`
	PRs     map[string]pull    `json:"prs"`
	Page    *Page              `json:"page"`
	Written map[string]fact    `json:"written"`
	Dues    map[string]due     `json:"dues"`
	// Rules names the instruction the page was written with.
	Rules uint32 `json:"rules"`
	// Ready holds what June made for an item when its step was pressed, until the item is done or gone.
	Ready map[string]Ready `json:"ready"`
	// Tried holds, by item, the step June took by herself and failed at, so she does not take it again.
	Tried map[string]tried `json:"tried"`
	// GoalSeq is the highest number a goal's id has had, so an id is never given twice.
	GoalSeq int `json:"goal_seq"`
	// Held holds, by session id, the owner's typed words from a card and the decision that may still wait behind them.
	Held map[string]held `json:"held,omitempty"`
}

// Service holds the session cache and builds the list.
type Service struct {
	// Asker asks June a question the owner did not type, with private values hidden, and returns her answer; nil when steps cannot be run.
	Asker func(ctx context.Context, question string) (string, error)
	// Ahead reports whether June may take text steps by herself after a page is written; nil means she may not. AskerAhead asks for those, so their cost is counted apart; nil uses Asker. Recording reports whether a call is being recorded, when she takes none.
	Ahead      func() bool
	AskerAhead func(ctx context.Context, question string) (string, error)
	Recording  func() bool
	// preparing lets one run of prepare work at a time; ahead holds, by item, the label of the step June is taking by herself, and pressed who is to be told how such a step ended after the owner pressed it meanwhile.
	preparing sync.Mutex
	ahead     map[string]string
	pressed   map[string][]func(Ready, error)
	// Why names the reason a step failed in one plain sentence for the owner, or "" when it knows none; nil leaves every failure unnamed.
	Why func(error) string
	// Second names the model of another company than the tool's own that can look at a stuck session, "" when none is signed in, and returns how to ask it; nil offers none.
	Second func(tool string) (name string, ask func(ctx context.Context, prompt string) (string, error))
	// StartJob starts a coding job with a goal in a project folder, as POST /code does; nil when jobs are off.
	StartJob func(ctx context.Context, goal, dir string) error
	// stepping holds the items whose step is being taken now, and stepFailed why an item's step last failed.
	stepping   map[string]bool
	stepFailed map[string]string
	// Changed is called with the new headline when it differs from the last one, with ping true when a job has a new question or has ended.
	Changed func(h Headline, ping bool)
	// Listening reports whether a window is reading events.
	Listening func() bool

	// Raise brings the window of process pid to the front and reports whether it had one. Open uses it for a session that is open in a terminal.
	Raise func(ctx context.Context, pid uint32) (bool, error)

	// Shown reports whether has holds for the text the window in front shows now, and whether June is blind to it because reading it failed; nil reads none. glanced holds, by item, what a look at it found (see glance), one of which runs at a time.
	Shown    func(ctx context.Context, has func(text string) bool) (shown, blind bool)
	glanced  map[string]glanced
	glancing sync.Mutex

	// Paused reports whether June may start nothing of her own, and so writes no page.
	Paused func() bool

	// Press is told what the owner did with an item, and Less reports whether June should leave something out; nil records nothing and leaves nothing out. Less is called with the lock held, so it must not call back into the service.
	Press func(kind, key, press string)
	Less  func(kind, key string) bool
	// marking lets one mark be recorded at a time, so a double press counts once.
	marking sync.Mutex

	// Reviews returns the pull requests June reviewed that the owner has not dealt with; nil when she reviews none.
	Reviews func() []pulls.Record
	// LookUp is told the addresses of the reviewed pull requests that still wait, to drop those merged or closed; nil looks up none.
	LookUp func(urls []string)

	// Waiting returns the computer-use jobs that have a question for the user.
	Waiting func() []actjob.Job

	// Brain answers one prompt with the model that writes the page. Without it there is no page.
	Brain func(ctx context.Context, prompt string) (string, error)

	store   *db.Store
	readers []reader
	path    string
	gh      string

	scanning, asking, publishing, writing, saying sync.Mutex

	// ready is set once the first scan has finished.
	ready atomic.Bool

	mu    sync.Mutex
	cache cache
	// prompts holds what each multiplexer server last said about its sessions, by its socket.
	prompts map[string]prompts
	// going holds the ids of the sessions June is continuing now.
	going map[string]bool
	// savedAt is when the cache was last written.
	savedAt time.Time

	// seen holds the facts behind the last page the owner was given, and failed those that gave none when tried. drafting is set while the brain writes. All are written under mu, and tried only by the holder of writing.
	seen, failed map[string]fact
	tried        time.Time
	drafting     bool

	// running is the context of Run, set before ready.
	running context.Context

	last      string
	lastAsks  int
	lastEnded int
}

// New builds a service over Claude Code's session folder projects, keeping its offsets and facts in a private file in dataDir.
func New(store *db.Store, projects, dataDir string) *Service {
	s := &Service{store: store, readers: []reader{claudeReader(projects)}, path: filepath.Join(dataDir, cacheFileName), gh: "gh"}
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, &s.cache)
	}
	if s.cache.Files == nil || s.cache.PRs == nil {
		s.cache = cache{Files: map[string]session{}, PRs: map[string]pull{}}
	}
	return s
}

// ReadCodex adds the sessions of a Codex home folder to the list. Call it before Run.
func (s *Service) ReadCodex(home string) {
	s.readers = append(s.readers, codexReader(home))
}

// Tools names the coding tool of each session the owner had in the last year, newest first. June's own jobs are not their choice, so they do not count.
func (s *Service) Tools(ctx context.Context) (tools []string) {
	list, _ := s.build(ctx, 365)
	for _, it := range list.Items {
		if it.Source == "session" {
			tools = append(tools, it.Tool)
		}
	}
	return tools
}

// sessionID is the id at the end of a session file's name.
var sessionID = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// readerOf returns the reader whose files path is among, or an empty one.
func (s *Service) readerOf(path string) reader {
	for _, r := range s.readers {
		if ok, _ := filepath.Match(r.glob, path); ok {
			return r
		}
	}
	return reader{}
}

// Run does the first scan at low priority, then rescans when a session file changes while a window is listening.
func (s *Service) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		lowPriority()
		s.Scan(ctx)
	}()
	<-done
	s.publish(ctx)
	s.running = ctx
	s.ready.Store(true)
	if s.Listening != nil && s.Listening() {
		go s.write()
	}
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for looks := 1; ; looks++ {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.Listening == nil || !s.Listening() {
				continue
			}
			changed := s.Scan(ctx)
			go s.glance(ctx)
			if changed || looks%announceEvery == 0 {
				s.publish(ctx)
			}
		}
	}
}

func (s *Service) files() map[string]fs.FileInfo {
	var paths []string
	for _, r := range s.readers {
		found, _ := filepath.Glob(r.glob)
		paths = append(paths, found...)
	}
	out := make(map[string]fs.FileInfo, len(paths))
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil {
			out[p] = info
		}
	}
	return out
}

// Dirs returns the folders the sessions ran in, the latest used first.
func (s *Service) Dirs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	files := slices.SortedFunc(maps.Values(s.cache.Files), func(a, b session) int { return b.Last.Compare(a.Last) })
	var dirs []string
	for _, f := range files {
		if f.Dir != "" && !slices.Contains(dirs, f.Dir) {
			dirs = append(dirs, f.Dir)
		}
	}
	return dirs
}

// Scan reads what was added to the session files, sees to the turns June continued (see tend), and reports whether a session changed. It does nothing while another scan is running.
func (s *Service) Scan(ctx context.Context) bool {
	if !s.scanning.TryLock() {
		return false
	}
	defer s.scanning.Unlock()
	files := s.files()
	changed := 0
	for path, info := range files {
		if ctx.Err() != nil {
			break
		}
		s.mu.Lock()
		old := s.cache.Files[path]
		// A question read before the exchange was kept is read again from the start, once, since the read fills it in.
		if old.Question != "" && old.Reply == "" {
			old = session{}
		}
		s.mu.Unlock()
		if info.Size() == old.Offset {
			continue
		}
		add := s.readerOf(path).add
		if add == nil {
			continue
		}
		next, err := read(path, info.Size(), old, add)
		if err != nil || next.Offset == old.Offset {
			continue
		}
		s.mu.Lock()
		s.cache.Files[path] = next
		s.mu.Unlock()
		if changed++; changed%saveEvery == 0 {
			s.save()
		}
	}
	s.mu.Lock()
	for path := range s.cache.Files {
		if _, ok := files[path]; !ok {
			delete(s.cache.Files, path)
			changed++
		}
	}
	due := time.Since(s.savedAt) > savedFor
	s.mu.Unlock()
	s.tend(time.Now())
	if changed > 0 && due {
		s.save()
	}
	return changed > 0
}

func (s *Service) save() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.savedAt = time.Now()
	b, err := json.Marshal(s.cache)
	if err != nil {
		return
	}
	if os.WriteFile(s.path+".tmp", b, 0o600) == nil {
		_ = os.Rename(s.path+".tmp", s.path)
	}
}

// Mark applies the user's mark to an item and records the press: Done is "took", and Not now "later" when June had something ready or to offer for it. Taking a Not now back is "back", and a mark the item already carries is not recorded again.
func (s *Service) Mark(ctx context.Context, id, mark string) error {
	s.marking.Lock()
	defer s.marking.Unlock()
	it := s.item(ctx, id)
	if err := s.SetMark(ctx, id, mark); err != nil {
		return err
	}
	switch {
	case it.mark == mark:
	case mark == MarkDone:
		s.record(it, "took")
	case mark == MarkHidden && s.helped(id):
		s.record(it, "later")
	case mark == "" && it.mark == MarkHidden && s.helped(id):
		s.record(it, "back")
	}
	return nil
}

// helped reports whether June has a text ready for the item or offers a step on it.
func (s *Service) helped(item string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cache.Ready[item].Text != "" || s.cache.Page != nil && slices.ContainsFunc(s.cache.Page.Parts, func(p Part) bool { return p.Item == item && p.Offer != nil })
}

// item returns the item with an id as it is listed now, for a press on it to be recorded, and an empty one when nothing records presses, it is not listed, or its kind has no key to count by.
func (s *Service) item(ctx context.Context, id string) Item {
	if source, _, _ := strings.Cut(id, ":"); s.Press != nil && slices.Contains([]string{"session", "job"}, source) {
		list, _ := s.build(ctx, DefaultDays)
		if i := slices.IndexFunc(list.Items, func(it Item) bool { return it.ID == id }); i >= 0 {
			return list.Items[i]
		}
	}
	return Item{}
}

// record tells Press about a press on an item, and keeps a text prepared for it from counting as ignored later.
func (s *Service) record(it Item, press string) {
	if s.Press == nil || it.ID == "" {
		return
	}
	s.mu.Lock()
	if r, ok := s.cache.Ready[it.ID]; ok {
		r.Counted = true
		s.cache.Ready[it.ID] = r
	}
	s.mu.Unlock()
	s.Press(it.Source, it.key, press)
}

// SetMark applies a mark and announces the new headline, without counting it as a press. A task or a promise is finished or reopened in the store itself, so every page agrees; any other mark is kept beside the item.
func (s *Service) SetMark(ctx context.Context, id, mark string) error {
	if mark != MarkHidden {
		var n int64
		var err error
		if _, scanErr := fmt.Sscanf(id, "task:%d", &n); scanErr == nil {
			err, mark = s.store.SetUserTaskDone(ctx, n, mark == MarkDone), ""
		} else if _, scanErr := fmt.Sscanf(id, "owed:%d", &n); scanErr == nil {
			status := memory.StatusOpen
			if mark == MarkDone {
				status = memory.StatusDone
			}
			err, mark = s.store.SetActionStatus(ctx, n, status), ""
		}
		if err != nil {
			return err
		}
	}
	if err := s.store.SetWorkMark(ctx, id, mark); err != nil {
		return err
	}
	s.publish(ctx)
	return nil
}

// Refresh reads any new session data and announces the headline if it changed, for callers whose own change the list should show. Until the first scan has finished it leaves the reading to that scan.
func (s *Service) Refresh(ctx context.Context) {
	if s.ready.Load() {
		s.Scan(ctx)
	}
	s.publish(ctx)
}

func (s *Service) publish(ctx context.Context) {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	list, err := s.build(ctx, DefaultDays)
	if err != nil {
		return
	}
	s.mu.Lock()
	stale := s.stale(list.Items, time.Now())
	list.front(arrange(s.cache.Page, s.cache.Written, list.Items, time.Now()))
	// A step that began, failed or is ready is news as well as another headline.
	b, _ := json.Marshal([]any{list.Headline, s.stepping, s.stepFailed, s.cache.Ready})
	s.mu.Unlock()
	if s.Listening != nil && s.Listening() && stale {
		go s.write()
	}
	jobs, err := s.store.JobsByBrain(ctx, codejob.Names()...)
	if err != nil {
		return
	}
	asks, ended := 0, 0
	for _, j := range jobs {
		if j.State == "stuck" {
			asks++
		}
		if j.State == "done" || j.State == "stopped" || j.State == "failed" {
			ended++
		}
	}
	ping := s.ready.Load() && (asks > s.lastAsks || ended > s.lastEnded)
	same := string(b) == s.last
	s.last, s.lastAsks, s.lastEnded = string(b), asks, ended
	if !same && s.Changed != nil {
		s.Changed(list.Headline, ping)
	}
}

// List returns the items of the last days days, and starts a background check of any pull request state that is out of date.
func (s *Service) List(ctx context.Context, days int) (List, error) {
	list, err := s.build(ctx, days)
	if err == nil {
		s.sayable(ctx, list.Items)
		list.Page, list.Writing = s.served(list.Items, days == DefaultDays)
		list.front(list.Page)
		if s.store != nil {
			now := time.Now()
			moments, _ := s.store.EpisodeMoments(ctx, now.AddDate(0, 0, -dayBack), now)
			list.Day = seenDays(moments, list.Page.Goals, now)
		}
		go s.checkPRs(context.WithoutCancel(ctx), days)
	}
	return list, err
}

// checkPRs asks gh for the state of each recent session's pull request that is not merged or closed. A failure leaves the state as it was.
func (s *Service) checkPRs(ctx context.Context, days int) {
	if !s.asking.TryLock() {
		return
	}
	defer s.asking.Unlock()
	now := time.Now()
	var due []string
	s.mu.Lock()
	for _, f := range s.cache.Files {
		p := s.cache.PRs[f.PR]
		if strings.HasPrefix(f.PR, "https://") && f.Human && !f.headless() && f.Last.After(cutoff(now, days)) && !p.final() && now.Sub(p.Checked) > prRecheck && !slices.Contains(due, f.PR) {
			due = append(due, f.PR)
		}
	}
	s.mu.Unlock()
	for _, url := range due {
		tctx, cancel := context.WithTimeout(ctx, prTimeout)
		out, err := exec.CommandContext(tctx, s.gh, "pr", "view", url, "--json", "state").Output()
		cancel()
		s.mu.Lock()
		p := s.cache.PRs[url]
		p.Checked = now
		var got struct{ State string }
		if err == nil && json.Unmarshal(out, &got) == nil {
			p.State = got.State
		}
		s.cache.PRs[url] = p
		s.mu.Unlock()
	}
	if len(due) > 0 {
		s.save()
		s.publish(ctx)
	}
}

func cutoff(now time.Time, days int) time.Time { return now.Add(-time.Duration(days) * 24 * time.Hour) }

// sessionItem applies the state rules to one session, and reports false when it is not listed.
func sessionItem(f session, pr pull, now time.Time) (Item, bool) {
	it := Item{Title: f.title(), Source: "session", Dir: f.Dir, Branch: f.Branch, PR: f.PR, Link: f.PR, LastAt: f.Last, pull: pr.State}
	switch {
	case !f.Human || f.headless():
		return it, false
	case pr.final():
		it.State = Done
	case !f.Open && f.Question != "":
		it.State, it.Question, it.said = NeedsYou, f.Question, f.Reply
	case f.Open && now.Sub(f.Last) < runningFor:
		it.State, it.Running = InProgress, true
	default:
		it.State = InProgress
	}
	return settle(it, now), true
}

// settle sets aside a question or unfinished work of any kind that has had no activity for activeFor. A June job waiting for an answer keeps its place, because it cannot go on without one.
func settle(it Item, now time.Time) Item {
	if (it.State == NeedsYou || it.State == InProgress) && !it.Asks && !it.Running && now.Sub(it.LastAt) >= activeFor {
		it.State = SetAside
	}
	return it
}

// Waits returns the items that need the owner, in the order of the page's needs, for June to know what their words may be about. Reading them does not count as the owner looking at the page.
func (s *Service) Waits(ctx context.Context) []Item {
	list, err := s.build(ctx, DefaultDays)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	page := arrange(s.cache.Page, s.cache.Written, list.Items, time.Now())
	s.mu.Unlock()
	var waits []Item
	for _, id := range page.Needs {
		if i := slices.IndexFunc(list.Items, func(it Item) bool { return it.ID == id }); i >= 0 {
			waits = append(waits, list.Items[i])
		}
	}
	return waits
}

// Said reads the end of the session behind a work item from its file, for June to explain it when the owner asks; nothing is changed. Input: the item's id. Output: the item's question, project, branch and pull request, then its last turns (see lastTurns), or "" when the item is not a session that waits for the owner or its file cannot be read.
func (s *Service) Said(item string) string {
	id, ok := strings.CutPrefix(item, "session:")
	if !ok || id == "" {
		return ""
	}
	s.mu.Lock()
	var path string
	var it Item
	for p, f := range s.cache.Files {
		if name := strings.TrimSuffix(filepath.Base(p), ".jsonl"); name == id || sessionID.FindString(name) == id {
			// Only a session that waits for the owner is read out, as the work list shows it.
			if found, ok := sessionItem(f, s.cache.PRs[f.PR], time.Now()); ok {
				if it = s.continued(found, f, s.readerOf(p), id, time.Now()); it.State == NeedsYou {
					path = p
				}
			}
			break
		}
	}
	s.mu.Unlock()
	if path == "" {
		return ""
	}
	about := []string{"Its question: " + it.Question, "Project: " + filepath.Base(it.Dir)}
	if it.Branch != "" {
		about = append(about, "Branch: "+it.Branch)
	}
	if it.PR != "" {
		about = append(about, "Pull request: "+it.PR)
	}
	return strings.Join(about, "\n") + "\n\nHow the session ended:\n" + lastTurns(path, "They wrote:", "The tool replied:")
}

func (s *Service) build(ctx context.Context, days int) (List, error) {
	now := time.Now()
	since := cutoff(now, days)
	var items []Item

	s.mu.Lock()
	for path, f := range s.cache.Files {
		if it, ok := sessionItem(f, s.cache.PRs[f.PR], now); ok && f.Last.After(since) {
			id, r := strings.TrimSuffix(filepath.Base(path), ".jsonl"), s.readerOf(path)
			if r.add == nil {
				continue
			}
			// The command is pasted into a shell, so a name that does not end in a session id gets none.
			if uuid := sessionID.FindString(id); uuid != "" {
				id, it.Resume = uuid, strings.Join([]string{r.tool, r.resume, uuid}, " ")
				if f.Dir != "" {
					it.Resume = "cd -- '" + strings.ReplaceAll(f.Dir, "'", `'\''`) + "' && " + it.Resume
				}
			}
			it = s.continued(it, f, r, id, now)
			it.ID, it.Tool, it.Message = "session:"+id, r.tool, it.said
			if it.State == NeedsYou {
				it.past, it.asked = f.Past, f.Asked
			}
			items = append(items, it)
		}
	}
	s.mu.Unlock()

	jobs, err := s.store.JobsByBrain(ctx, codejob.Names()...)
	if err != nil {
		return List{}, err
	}
	for _, j := range jobs {
		var c struct {
			Repo, Branch, Question, Err, Say string
			Commits                          int
			Arrived                          bool
			Ended                            time.Time `json:"ended_at"`
			Review                           bool
		}
		_ = json.Unmarshal(j.Checkpoint, &c)
		// A review June runs for a request is shown as that request.
		if c.Review {
			continue
		}
		it := Item{ID: "job:" + j.ID, Title: util.FirstLine(j.Goal), goal: j.Goal, Source: "job", Tool: j.Brain, Dir: c.Repo, Branch: c.Branch, LastAt: j.Started}
		switch j.State {
		case "stuck":
			it.State, it.Question, it.Asks = NeedsYou, c.Question, true
		case "failed":
			if j.Started.Before(since) {
				continue
			}
			// The job's own error can be raw text, so the owner reads the kind of failure when it is known and that it stopped otherwise, with the raw words kept for the fold.
			it.State, it.failed, it.Question, it.more = NeedsYou, true, s.stopped(c.Err), util.OneLine(util.Runes(c.Err, askTailRunes))
			// Only an attempt whose commits came back into the repository left something to go on from.
			it.left = c.Arrived && c.Commits > 0
			it = settle(it, now)
		case "running":
			it.State, it.Running = InProgress, true
		case "queued":
			it.State = NotStarted
		case "done":
			if j.Started.Before(since) {
				continue
			}
			it.State, it.say, it.ended = Done, strings.TrimSpace(c.Say), c.Ended
			// A job that ended before end times were kept is shown by when it started.
			if it.ended.IsZero() {
				it.ended = j.Started
			}
		default:
			continue
		}
		items = append(items, it)
	}

	if s.Waiting != nil {
		for _, j := range s.Waiting() {
			items = append(items, Item{ID: "job:" + j.ID, State: NeedsYou, Title: j.Goal, Question: j.Question, Asks: true, Source: "job", LastAt: j.StartedAt})
		}
	}

	if s.Reviews != nil {
		for _, r := range s.Reviews() {
			if r.Unfinished != "" {
				r.Verdict.Why += " A newer try did not finish: " + r.Unfinished
			}
			items = append(items, Item{ID: fmt.Sprintf("review:%d", r.ID), State: NeedsYou, Title: r.Title, Question: fmt.Sprintf("%s #%d: %s", r.Repo, r.Number, r.Verdict.Why), Source: "review", Link: r.URL, PR: r.URL, LastAt: r.At, Review: &r})
		}
	}

	drafts, err := s.store.Drafts(ctx, "updated_at > ? OR state = ?", since.UTC(), db.ChatAsked)
	if err != nil {
		return List{}, err
	}
	asked := 0
	for _, d := range drafts {
		it := Item{ID: fmt.Sprintf("draft:%d", d.ID), Title: d.Want, Source: "draft", LastAt: d.Updated}
		switch d.State {
		case db.DraftReady:
			it.State, it.Question, it.Draft = NeedsYou, strings.TrimSpace(d.Want+" "+d.Note), d.Reply
		case db.DraftQueued, db.DraftSending:
			it.State, it.Running = InProgress, true
		case db.DraftSent:
			it.State = Done
		case db.ChatAsked:
			if asked++; asked > chatsAsked {
				continue
			}
			it.ID, it.State, it.Source = fmt.Sprintf("chat:%d", d.ID), NeedsYou, chatSource
			it.Title, it.Question = d.Chat+" in "+d.Place, "Should I look after messages from this chat?"
		default:
			continue
		}
		items = append(items, settle(it, now))
	}

	tasks, err := s.store.UserTasks(ctx)
	if err != nil {
		return List{}, err
	}
	for _, t := range tasks {
		it := Item{ID: fmt.Sprintf("task:%d", t.ID), State: NotStarted, Title: t.Title, Source: "task", LastAt: t.Created}
		if t.Done {
			if t.Updated.Before(since) {
				continue
			}
			it.State, it.LastAt = Done, t.Updated
		}
		items = append(items, it)
	}

	owed, err := s.store.ActionItemsByOwner(ctx, memory.OwnerMe)
	if err != nil {
		return List{}, err
	}
	for _, a := range owed {
		if a.Status == memory.StatusOpen {
			items = append(items, Item{ID: fmt.Sprintf("owed:%d", a.NoteID), State: NotStarted, Title: a.Text, Source: "meeting", LastAt: a.Created})
		}
	}

	marks, err := s.store.WorkMarks(ctx)
	if err != nil {
		return List{}, err
	}
	list := List{Items: []Item{}}
	slices.SortFunc(items, func(a, b Item) int { return b.LastAt.Compare(a.LastAt) })
	h := &list.Headline
	count := map[State]*int{NeedsYou: &h.NeedsYou, InProgress: &h.InProgress, Done: &h.Done, NotStarted: &h.NotStarted, SetAside: &h.SetAside}
	s.mu.Lock()
	dues := s.cache.Dues
	s.mu.Unlock()
	var waiting []string
	for _, it := range items {
		if d := dues[it.ID]; d.Title == it.Title {
			it.due = d
		}
		mark := marks[it.ID]
		// Work that went on after it was marked belongs in the list again.
		if it.LastAt.After(mark.At) {
			mark.Mark = ""
		}
		it.mark = mark.Mark
		if it.Source == "session" || it.Source == "job" {
			it.key = it.Dir
		}
		// A finished job the owner pressed Done or Not now on has said what it did.
		if mark.Mark != "" {
			it.say = ""
		}
		switch mark.Mark {
		case MarkHidden:
			if it.State != Done && !it.Running {
				it.State = SetAside
			}
		case MarkDone:
			it.State, it.Question, it.Asks, it.Running = Done, "", false, false
		}
		*count[it.State]++
		list.Items = append(list.Items, it)
		if it.Source == "review" && it.mark != MarkHidden {
			waiting = append(waiting, it.PR)
		}
	}
	if s.LookUp != nil {
		s.LookUp(waiting)
	}
	return list, nil
}
