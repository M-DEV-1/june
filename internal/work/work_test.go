package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"june/internal/actjob"
	"june/internal/db"
	"june/internal/db/dbtest"
	"june/internal/pulls"
)

func line(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b) + "\n"
}

func rec(kind, entry string, at time.Time, content any, extra map[string]any) string {
	m := map[string]any{"type": kind, "entrypoint": entry, "timestamp": at.UTC().Format(time.RFC3339Nano), "message": map[string]any{"content": content}}
	for k, v := range extra {
		if k == "stop" {
			m["message"].(map[string]any)["stop_reason"] = v
		} else {
			m[k] = v
		}
	}
	return line(m)
}

var human = map[string]any{"origin": map[string]any{"kind": "human"}}

// invented builds a session file of one human prompt and one final record.
func invented(entry, final, reply string, at time.Time) string {
	s := rec("user", entry, at, "invented prompt", human)
	switch final {
	case "finished":
		return s + rec("assistant", entry, at, []map[string]any{{"type": "text", "text": reply}}, map[string]any{"stop": "end_turn"})
	case "tool":
		return s + rec("assistant", entry, at, []map[string]any{{"type": "tool_use"}}, map[string]any{"stop": "tool_use"})
	}
	return s
}

func parse(t *testing.T, body string, old session) session {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := read(p, int64(len(body)), old, addClaude)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStates(t *testing.T) {
	now := time.Now()
	replies := map[string]bool{"Shall I go on?": true, "Is it right? Tell me.": true, "All finished.": false, "See /x?y=1 for it.": false, "Why?" + strings.Repeat(" word", 80): false}
	for _, entry := range []string{"cli", "claude-desktop", "sdk-cli", "sdk-py"} {
		for _, final := range []string{"prompt", "tool", "finished"} {
			for reply, asks := range replies {
				for _, age := range []time.Duration{time.Minute, time.Hour, 72 * time.Hour} {
					it, ok := sessionItem(parse(t, invented(entry, final, reply, now.Add(-age)), session{}), pull{}, now)
					var want State
					running := false
					switch {
					case strings.HasPrefix(entry, "sdk"):
					case age >= activeFor:
						want = SetAside
					case final == "finished" && asks:
						want = NeedsYou
					case final != "finished" && age < runningFor:
						want, running = InProgress, true
					default:
						want = InProgress
					}
					if ok != (want != "") || ok && (it.State != want || it.Running != running) {
						t.Fatalf("%s %s %q %v: got %v %q running=%v, want %q", entry, final, reply, age, ok, it.State, it.Running, want)
					}
				}
			}
		}
	}
}

// The records are those of a Codex 0.166 session.
func TestCodexSessions(t *testing.T) {
	for source, state := range map[string]State{"cli": NeedsYou, "exec": "", "{}": ""} {
		home, id := t.TempDir(), "01a2afac-16a6-70d2-b7af-2422b9d339ad"
		dir := filepath.Join(home, "sessions", "2026", "12", "26")
		os.MkdirAll(dir, 0o700)
		at := time.Now().UTC().Format(time.RFC3339Nano)
		body := fmt.Sprintf(`{"type":"session_meta","payload":{"cwd":"/a","source":%s}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"text":"Paint it"}]}}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"Blue?"}}
`, map[bool]string{true: source, false: `"` + source + `"`}[source == "{}"], at)
		os.WriteFile(filepath.Join(dir, "rollout-2026-12-26T05-37-02-"+id+".jsonl"), []byte(body), 0o600)
		s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
		s.ReadCodex(home)
		s.Scan(t.Context())
		l, _ := s.build(t.Context(), DefaultDays)
		if state == "" && len(l.Items) != 0 || state != "" && (len(l.Items) != 1 || l.Items[0].State != state || l.Items[0].Title != "Paint it" || l.Items[0].Resume != "cd -- '/a' && codex resume "+id || s.Tools(t.Context())[0] != "codex") {
			t.Errorf("%s: %+v", source, l.Items)
		}
	}
}

// A resume command holds nothing but a real session id and a quoted folder, and a job June ran does not change which tool the owner used last.
func TestResumeAndTools(t *testing.T) {
	dir, id := t.TempDir(), "01a2afac-16a6-70d2-b7af-2422b9d339ad"
	os.Mkdir(filepath.Join(dir, "p"), 0o700)
	body := invented("cli", "finished", "Go?", time.Now().Add(-time.Hour)) + line(map[string]any{"type": "user", "cwd": "-/it's"})
	for _, name := range []string{id, "$(touch pwned);echo aaaaaaaaaaaaaaaaaaaa"} {
		os.WriteFile(filepath.Join(dir, "p", name+".jsonl"), []byte(body), 0o600)
	}
	s := New(dbtest.Open(t), dir, t.TempDir())
	s.Scan(t.Context())
	s.store.SaveActJob(t.Context(), db.ActJobRow{ID: db.CodeJobPrefix + "x", Goal: "g", Brain: "codex", State: "done"})
	l, _ := s.build(t.Context(), DefaultDays)
	for _, it := range l.Items {
		if want := map[string]string{"session:" + id: `cd -- '-/it'\''s' && claude --resume ` + id}[it.ID]; it.Resume != want {
			t.Errorf("%s: resume %q, want %q", it.ID, it.Resume, want)
		}
	}
	if tools := s.Tools(t.Context()); len(l.Items) != 3 || !slices.Equal(tools, []string{"claude", "claude"}) {
		t.Errorf("%d items, tools %q", len(l.Items), tools)
	}
}

func TestAppendShortenAndLargeRecord(t *testing.T) {
	at := time.Now()
	head := invented("cli", "tool", "", at)
	tail := rec("assistant", "cli", at, []map[string]any{{"type": "text", "text": "Ready?"}}, map[string]any{"stop": "end_turn"}) +
		line(map[string]any{"type": "attachment", "blob": strings.Repeat("x", 4*classifyBytes)})
	whole := parse(t, head+tail, session{})
	for _, cut := range []int{len(head), len(head) + 10, len(head + tail)} {
		if got := parse(t, head+tail, parse(t, (head + tail)[:cut], session{})); !reflect.DeepEqual(got, whole) {
			t.Fatalf("cut at %d: %+v, want %+v", cut, got, whole)
		}
	}
	if whole.Question != "Ready?" || whole.Open || whole.Offset != int64(len(head+tail)) {
		t.Fatalf("large trailing record: %+v", whole)
	}
	if got := parse(t, head, whole); !reflect.DeepEqual(got, parse(t, head, session{})) {
		t.Fatalf("shortened file: %+v", got)
	}
}

func TestMarkOverridesAndClears(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := invented("cli", "finished", "Go?", time.Now()) + line(map[string]any{"type": "pr-link", "prUrl": "https://example.invalid/pull/1"})
	if err := os.WriteFile(filepath.Join(dir, "p", "a.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(dbtest.Open(t), dir, t.TempDir())
	s.gh = "false"
	s.Scan(ctx)
	for _, c := range []struct {
		mark string
		want Headline
	}{{"", Headline{NeedsYou: 1}}, {MarkDone, Headline{Done: 1}}, {MarkHidden, Headline{SetAside: 1}}, {"", Headline{NeedsYou: 1}}} {
		if err := s.Mark(ctx, "session:a", c.mark); err != nil {
			t.Fatal(err)
		}
		s.checkPRs(ctx, DefaultDays)
		l, err := s.build(ctx, DefaultDays)
		if err != nil {
			t.Fatal(err)
		}
		if l.Headline != c.want {
			t.Fatalf("mark %q: %+v, want %+v", c.mark, l.Headline, c.want)
		}
	}
	if New(s.store, dir, filepath.Dir(s.path)).Scan(ctx) {
		t.Fatal("a restart read the files again")
	}
}

func TestMarkEndsWhenWorkGoesOn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "p", "a.jsonl")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	s := New(dbtest.Open(t), dir, t.TempDir())
	for _, step := range []struct {
		body string
		mark string
		want State
	}{
		{invented("cli", "finished", "Go?", time.Now().Add(-time.Hour)), MarkDone, Done},
		{invented("cli", "finished", "Now?", time.Now().Add(time.Hour)), "", NeedsYou},
	} {
		if err := os.WriteFile(path, []byte(step.body), 0o600); err != nil {
			t.Fatal(err)
		}
		s.cache.Files = map[string]session{}
		s.Scan(ctx)
		if step.mark != "" {
			if err := s.Mark(ctx, "session:a", step.mark); err != nil {
				t.Fatal(err)
			}
		}
		l, err := s.build(ctx, DefaultDays)
		if err != nil || len(l.Items) != 1 || l.Items[0].State != step.want {
			t.Fatalf("%+v, error %v; want one item that is %s", l.Items, err, step.want)
		}
	}
}

func TestMarkingATaskFinishesIt(t *testing.T) {
	ctx := context.Background()
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	id, err := s.store.AddUserTask(ctx, "Water the plants", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, mark := range []string{MarkDone, ""} {
		if err := s.Mark(ctx, fmt.Sprintf("task:%d", id), mark); err != nil {
			t.Fatal(err)
		}
		tasks, err := s.store.UserTasks(ctx)
		if err != nil || tasks[0].Done != (mark == MarkDone) {
			t.Fatalf("mark %q left the task done=%v, error %v", mark, tasks[0].Done, err)
		}
	}
}

func TestJobsKeepTheirPlace(t *testing.T) {
	ctx := context.Background()
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	want := map[string]State{"queued": NotStarted, "running": InProgress, "stuck": NeedsYou, "failed": NeedsYou, "done": Done}
	for state := range want {
		if err := s.store.SaveActJob(ctx, db.ActJobRow{ID: db.CodeJobPrefix + state, Goal: state, Brain: "claude", State: state, Checkpoint: []byte(`{"question":"Which?","err":"no disk"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	// A review June runs for a request is not listed.
	if err := s.store.SaveActJob(ctx, db.ActJobRow{ID: db.CodeJobPrefix + "review", Goal: "review", Brain: "claude", State: "failed", Checkpoint: []byte(`{"review":true}`)}); err != nil {
		t.Fatal(err)
	}
	l, err := s.build(ctx, DefaultDays)
	if err != nil || len(l.Items) != len(want) {
		t.Fatalf("%d items, error %v; want %d", len(l.Items), err, len(want))
	}
	for _, it := range l.Items {
		if it.State != want[it.Title] || it.Asks != (it.Title == "stuck") {
			t.Errorf("a %s job is listed as %+v", it.Title, it)
		}
	}
	if l.front(arrange(nil, nil, l.Items, time.Now())); l.Headline.Ask == nil || l.Headline.Ask.Title != "stuck" {
		t.Errorf("the headline asks %+v", l.Headline.Ask)
	}
}

// A computer-use job that waits for an answer is listed with its question, under the id the window answers it by.
func TestWaitingJobsNeedYou(t *testing.T) {
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	s.Waiting = func() []actjob.Job {
		return []actjob.Job{{ID: "act-4", Goal: "book the hall", Question: "Which day?", StartedAt: time.Now()}}
	}
	list, err := s.List(t.Context(), DefaultDays)
	if err != nil {
		t.Fatal(err)
	}
	ask := list.Headline.Ask
	if ask == nil || ask.ID != "job:act-4" || ask.Question != "Which day?" || ask.State != NeedsYou {
		t.Fatalf("%+v", ask)
	}
}

// Only work that nobody can be waiting on is set aside, and only once it has been quiet for activeFor.
func TestSettle(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		it    Item
		quiet State
	}{
		{Item{State: NeedsYou}, SetAside},
		{Item{State: InProgress}, SetAside},
		{Item{State: NeedsYou, Asks: true}, NeedsYou},
		{Item{State: InProgress, Running: true}, InProgress},
		{Item{State: Done}, Done},
		{Item{State: NotStarted}, NotStarted},
	} {
		for age, want := range map[time.Duration]State{time.Hour: c.it.State, activeFor + time.Hour: c.quiet} {
			c.it.LastAt = now.Add(-age)
			if got := settle(c.it, now).State; got != want {
				t.Errorf("%+v after %v is %s, want %s", c.it, age, got, want)
			}
		}
	}
}

// Opening a session that is closed hands the terminal the tool, its resume word and the session id as separate arguments, in the session's folder. One that is open in a terminal has that terminal's window raised and nothing started. Either way the question is put off, and it stays when the terminal dies at once or the id is no session's.
func TestOpenBringsTheSessionForwardOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in terminal is a shell script")
	}
	root, bin, folder := t.TempDir(), t.TempDir(), t.TempDir()
	const uuid, other = "0a1b2c3d-0000-4000-8000-00000000000a", "0a1b2c3d-0000-4000-8000-00000000000b"
	said := filepath.Join(bin, "said")
	file := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file(filepath.Join(bin, "term"), "#!/bin/sh\npwd > "+said+".tmp\nprintf '%s\\n' \"$@\" >> "+said+".tmp\nmv "+said+".tmp "+said+"\n")
	file(filepath.Join(bin, "broken"), "#!/bin/sh\nexit 3\n")
	file(filepath.Join(bin, "claude"), "#!/bin/sh\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldTerminal, oldProc := terminal, procRoot
	term := "term"
	terminal = func(context.Context) ([]string, error) { return []string{filepath.Join(bin, term), "-e"}, nil }
	procRoot = filepath.Join(root, "proc")
	t.Cleanup(func() { terminal, procRoot = oldTerminal, oldProc })
	// Process 4242 is the session's tool, started at tick 777 by a shell that a terminal, 4100, started.
	proc := func(pid, parent int, start string) {
		file(filepath.Join(procRoot, strconv.Itoa(pid), "stat"), fmt.Sprintf("%d (cl aude) S %d %s%s", pid, parent, strings.Repeat("0 ", 17), start))
	}
	proc(4242, 4200, "777")
	proc(4200, 4100, "5")
	proc(4100, 1, "4")
	live := func(id, start string) {
		file(filepath.Join(root, "sessions", "4242.json"), fmt.Sprintf(`{"pid":4242,"sessionId":%q,"cwd":%q,"procStart":%q,"status":"idle"}`, id, folder, start))
	}
	s := New(dbtest.Open(t), filepath.Join(root, "projects"), t.TempDir())
	s.cache.Files = map[string]session{filepath.Join(root, "projects", "p", uuid+".jsonl"): {Human: true, Question: "Go on; rm -rf?", Dir: folder, Last: time.Now()}, filepath.Join(root, "projects", "p", other+".jsonl"): {Human: true, Question: "No folder?", Last: time.Now()}}
	var asked []uint32
	window := uint32(4100)
	s.Raise = func(_ context.Context, pid uint32) (bool, error) {
		asked = append(asked, pid)
		return pid == window, nil
	}
	state := func() State {
		t.Helper()
		l, err := s.List(t.Context(), DefaultDays)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(l.Items, func(it Item) bool { return it.ID == "session:"+uuid })
		if err := s.Mark(t.Context(), "session:"+uuid, ""); err != nil {
			t.Fatal(err)
		}
		return l.Items[i].State
	}
	for _, id := range []string{"session:" + uuid + "; touch x", "session:" + other} {
		if err := s.Open(t.Context(), id); !errors.Is(err, ErrNoSession) {
			t.Fatalf("%s is no session with a folder: %v", id, err)
		}
	}
	live(uuid, "777")
	if err := s.Open(t.Context(), "session:"+uuid); err != nil || !slices.Equal(asked, []uint32{4242, 4200, 4100}) || state() != SetAside {
		t.Fatalf("an open session: error %v, windows asked for %v", err, asked)
	}
	oldSeen := seenWait
	seenWait = 200 * time.Millisecond
	t.Cleanup(func() { seenWait = oldSeen })
	window = 0
	if err := s.Open(t.Context(), "session:"+uuid); !errors.Is(err, ErrOpen) || !strings.Contains(err.Error(), folder) || state() != NeedsYou {
		t.Fatalf("a session whose window could not be raised was taken off the list: %v", err)
	}
	if _, err := os.Stat(said); err == nil {
		t.Fatal("a second copy of an open session was started")
	}
	// The file of another session in the same folder, or of a process that has since ended and given its number away, is not this session.
	for _, stale := range [][2]string{{other, "777"}, {uuid, "776"}} {
		live(stale[0], stale[1])
		term = "broken"
		if err := s.Open(t.Context(), "session:"+uuid); err == nil || state() != NeedsYou {
			t.Fatalf("a terminal that dies at once: %v", err)
		}
		term = "term"
		os.Remove(said)
		if err := s.Open(t.Context(), "session:"+uuid); err != nil || state() != SetAside {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(said)
		if want := strings.Join([]string{folder, "-e", filepath.Join(bin, "claude"), "--resume", uuid, ""}, "\n"); string(got) != want {
			t.Errorf("the terminal got %q, want %q", got, want)
		}
	}
	// The window of a session June started is raised once the session runs in it.
	asked, window, seenWait = nil, 4100, 5*time.Second
	file(filepath.Join(root, "sessions", "4242.json"), "{}")
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(root, "sessions", "4242.json"), fmt.Appendf(nil, `{"pid":4242,"sessionId":%q,"procStart":"777"}`, uuid), 0o600)
	}()
	if err := s.Open(t.Context(), "session:"+uuid); err != nil || !slices.Contains(asked, 4100) {
		t.Errorf("a session June started: error %v, windows asked for %v", err, asked)
	}
}

func TestAReviewedPullRequestNeedsTheOwnerAndGetsNoStep(t *testing.T) {
	s := New(dbtest.Open(t), t.TempDir(), t.TempDir())
	s.Reviews = func() []pulls.Record {
		return []pulls.Record{{ID: 3, Repo: "acme/api", Number: 7, Title: "Faster tides", URL: "https://github.com/acme/api/pull/7", At: time.Now(), Verdict: pulls.Verdict{Verdict: pulls.Ready, Why: "It holds."}}}
	}
	list, err := s.build(t.Context(), DefaultDays)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("%+v, %v", list.Items, err)
	}
	it := list.Items[0]
	if it.ID != "review:3" || it.State != NeedsYou || it.Question != "acme/api #7: It holds." || it.Review == nil || step(StepAsk, "Look", "look", it) != nil {
		t.Errorf("item %+v", it)
	}
	// It is among what needs the owner before June has written about it.
	if page := arrange(nil, nil, list.Items, time.Now()); !slices.Equal(page.Needs, []string{"review:3"}) {
		t.Errorf("needs %q", page.Needs)
	}
}
