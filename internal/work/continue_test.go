package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// ended is a session whose process is gone, with a stand-in for its tool that runs body after it noted how it was called. $file is the session's file and turn adds the words it is given to it as the owner's. The processes are the real ones.
func ended(t *testing.T, body string) *panes {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	p := paned(t, inHerdr...)
	procRoot = "/proc"
	old := continueWait
	continueWait = 2 * time.Second
	t.Cleanup(func() { continueWait = old })
	path, uuid, dir := p.find("session:" + paneSession)
	p.put(t, filepath.Join(dir, "sessions", "4242.json"), fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"776"}`, uuid))
	p.put(t, dir+".json", fmt.Sprintf(`{"projects":{%q:{"hasTrustDialogAccepted":true}}}`, dir))
	turn := fmt.Sprintf(`{"type":"user","timestamp":%q,"cwd":%q,"message":{"content":"'"$1"'"}}`, time.Now().Add(10*time.Millisecond).Format(time.RFC3339Nano), dir)
	p.put(t, filepath.Join(p.bin, "claude"), "#!/bin/sh\nfile='"+path+"'\nturn() { echo '"+turn+"' >> \"$file\"; }\nwords=$(cat)\necho \"claude $* in $(pwd) pane $HERDR_PANE_ID reads $words\" >> "+p.said+"\n"+body+"\n")
	p.put(t, filepath.Join(p.bin, "systemd-run"), "#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n")
	p.put(t, filepath.Join(p.bin, "systemctl"), "#!/bin/sh\necho \"systemctl $*\" >> "+p.said+"\n")
	return p
}

// shown is the session as the list has it.
func (p *panes) shown(t *testing.T) Item {
	t.Helper()
	p.Scan(t.Context())
	list, err := p.List(t.Context(), DefaultDays)
	if err != nil {
		t.Fatal(err)
	}
	return list.Items[0]
}

// The owner's words reach a session that has ended through its own tool, once, on stdin and with permission checks that cannot be skipped. They count as given only when the session's file holds those words, and as refused only when the tool ended by itself without them.
func TestSayGoesOnWithAnEndedSession(t *testing.T) {
	const refusal, unsure = "refusal", "unsure"
	id, words := "session:"+paneSession, "--yes "+strings.Repeat("y", sayRunes)
	for name, c := range map[string]struct{ body, want string }{
		"takes them":          {`turn "$words"`, ""},
		"fails later":         {`turn "$words"; exit 1`, ""},
		"fails first":         {`echo '{"type":"result","is_error":true,"result":"no login"}'; exit 1`, refusal},
		"ends without a turn": {`echo '{"type":"mode"}' >> "$file"`, refusal},
		"another turn":        {`turn "something else"`, refusal},
		"never takes them":    {`exec sleep 20`, unsure},
		"takes other words":   {`turn "something else"; exec sleep 20`, unsure},
	} {
		p := ended(t, c.body)
		p.Why = func(err error) string {
			if strings.Contains(err.Error(), "no login") {
				return "It is signed out."
			}
			return ""
		}
		if !p.shown(t).Say {
			t.Fatalf("%s: not offered", name)
		}
		err := p.Say(t.Context(), id, strings.Replace(words, " ", "\n", 1), "Merge it?")
		if (err == nil) != (c.want == "") || errors.Is(err, ErrSay) != (c.want == refusal) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if name == "fails first" && err.Error() != "That session's tool stopped before it took your words. It is signed out." {
			t.Errorf("told %q", err)
		}
		_, _, dir := p.find(id)
		want := "claude " + strings.Join(claudeContinue(nil), " ") + " " + paneSession + " in " + dir + " pane  reads " + words + "\n"
		if got := p.calls(); !strings.HasPrefix(got, want) || strings.Count(got, "claude ") != 1 {
			t.Errorf("%s: ran %q, want %q", name, got, want)
		}
		if killed := strings.Contains(p.calls(), "systemctl --user kill --signal=KILL june-turn-"+paneSession); killed != (c.want != "") {
			t.Errorf("%s: everything it started was killed: %v", name, killed)
		}
	}
}

// From the moment June starts the tool until it has ended the session counts as open, also for a June started since, whatever the tool's own files say.
func TestAContinuedTurnIsNeverStartedTwice(t *testing.T) {
	p := ended(t, `sleep 0.5; turn "$words"; exec sleep 3`)
	id, said := "session:"+paneSession, make(chan error)
	go func() { said <- p.Say(context.Background(), id, "yes", "Merge it?") }()
	time.Sleep(250 * time.Millisecond)
	if err := p.Open(t.Context(), id); !errors.Is(err, ErrOpen) {
		t.Errorf("opened a second copy before the words arrived: %v", err)
	}
	if err := <-said; err != nil {
		t.Fatal(err)
	}
	later := &panes{Service: New(p.store, filepath.Join(filepath.Dir(filepath.Dir(p.path)), "none"), filepath.Dir(p.path))}
	later.readers = p.readers
	p.mu.Lock()
	later.cache.Files = maps.Clone(p.cache.Files)
	p.mu.Unlock()
	for name, s := range map[string]*panes{"the same June": p, "one started since": later} {
		it := s.shown(t)
		if it.State != InProgress || !it.Running || it.Say {
			t.Errorf("%s shows %+v", name, it)
		}
		if err := s.Open(t.Context(), id); !errors.Is(err, ErrOpen) {
			t.Errorf("%s opened a second copy: %v", name, err)
		}
		if err := s.Say(t.Context(), id, "yes", "Merge it?"); !errors.Is(err, ErrSay) {
			t.Errorf("%s sent it again: %v", name, err)
		}
	}
	if strings.Count(p.calls(), "claude ") != 1 {
		t.Errorf("ran %q", p.calls())
	}
}

// A turn that stops, or is refused a yes, after it took the words brings the session back with what happened, and one that ends well or is followed by another turn says nothing of it.
func TestAContinuedTurnTellsHowItEnded(t *testing.T) {
	const denied = `{"type":"result","is_error":false,"result":"x","permission_denials":[{"tool_name":"Odd","tool_input":{"command":["x"]}},{"tool_name":"Bash","tool_input":{"command":"git push","description":"Push the branch"}}]}`
	for name, c := range map[string]struct{ body, question string }{
		// What the tool writes among its complaints is no result.
		"cut off": {`echo '` + denied + `' >&2; exit 1`, "It stopped before it was finished. It did get your answer."},
		"failed":  {`echo '{"type":"result","is_error":true,"result":"no room"}'`, "It stopped before it was finished. It is full. It did get your answer."},
		"refused": {`echo '` + denied + `'`, "It wants to do this, which has to be allowed in the session itself:\nOdd"},
		"fine":    {`echo '{"type":"result","is_error":false,"result":"Done."}'`, ""},
	} {
		p := ended(t, `turn "$words"; sleep 0.2; `+c.body)
		p.Why = func(err error) string {
			if err.Error() == "no room" {
				return "It is full."
			}
			return ""
		}
		id := "session:" + paneSession
		if err := p.Say(t.Context(), id, "yes", "Merge it?"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		it := p.shown(t)
		for end := time.Now().Add(5 * time.Second); it.Running && time.Now().Before(end); it = p.shown(t) {
			time.Sleep(boxEvery)
		}
		if name == "fine" {
			// The stand-in writes no reply, so the turn is still open in the file.
			if it.State == NeedsYou {
				t.Errorf("%s: shown as %+v", name, it)
			}
			continue
		}
		if it.State != NeedsYou || !it.Say || strings.TrimSpace(strings.TrimSuffix(it.Question, "Merge it?")) != c.question {
			t.Errorf("%s: %s, takes words %v, says %q", name, it.State, it.Say, it.Question)
		}
		path, _, _ := p.find(id)
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		fmt.Fprintf(f, `{"type":"assistant","timestamp":%q,"message":{"stop_reason":"end_turn","content":"All good. Ship it?"}}`+"\n", time.Now().Add(time.Minute).Format(time.RFC3339))
		f.Close()
		if it = p.shown(t); it.Question != "Ship it?" {
			t.Errorf("%s: after another turn it says %q", name, it.Question)
		}
	}
}

// A folder is continued in only when the owner has accepted it, or one above it in the same repository, or the repository it is a worktree of. A folder that only claims to be a worktree is not.
func TestOnlyATrustedFolderIsContinued(t *testing.T) {
	p := &panes{}
	// Windows can give a temporary folder by its short name, and the config holds full ones.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(root, name) }
	config := at("config.json")
	p.put(t, config, fmt.Sprintf(`{"projects":{%q:{"hasTrustDialogAccepted":true},%q:{"hasTrustDialogAccepted":false}}}`, at("repo"), at("no")))
	p.put(t, at("repo/.git/worktrees/tree/gitdir"), at("tree/.git")+"\n")
	p.put(t, at("tree/.git"), "gitdir: "+at("repo/.git/worktrees/tree")+"\n")
	p.put(t, at("fake/.git"), "gitdir: "+at("repo/.git/worktrees/tree")+"\n")
	for _, dir := range []string{"repo/sub", "repo/nested/.git", "tree/sub", "fake", "no", "other"} {
		if err := os.MkdirAll(at(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for dir, want := range map[string]bool{"repo": true, "repo/sub": true, "repo/nested": false, "tree": true, "tree/sub": true, "fake": false, "no": false, "other": false, "gone": false} {
		if got := claudeTrusts(config)(at(dir)); got != want {
			t.Errorf("%s: %v", dir, got)
		}
	}
	if claudeTrusts(at("none"))(at("repo")) {
		t.Error("trusted without a config")
	}
}

// The tool runs as the owner's terminal would run it, so what June's own process was started with does not choose its account, endpoint or parent session. The environment is read once at start, so the test starts itself with one.
func TestOwnersEnv(t *testing.T) {
	if os.Getenv("OWNERS_ENV") == "1" {
		fmt.Println(strings.Join(ownersEnv(), "\n"))
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOwnersEnv$")
	cmd.Env = append(os.Environ(), "OWNERS_ENV=1", "ANTHROPIC_API_KEY=x", "ANTHROPIC_BASE_URL=x", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=x", "HERDR_PANE_ID=x", "CLAUDE_CONFIG_DIR=/kept")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"ANTHROPIC_", "CLAUDECODE", "CLAUDE_CODE_", "HERDR_"} {
		if strings.Contains(string(out), "\n"+gone) {
			t.Errorf("%s was passed on", gone)
		}
	}
	if !strings.Contains(string(out), "CLAUDE_CONFIG_DIR=/kept") {
		t.Error("the folder of its settings was not")
	}
}

// A session is not continued while anything has it open, or when its tool, its folder or a safe way to continue it is missing, and it is then not offered.
func TestOnlyAnEndedSessionIsContinued(t *testing.T) {
	for name, change := range map[string]func(p *panes, dir string){
		"open in a terminal June does not know": func(p *panes, dir string) {
			p.environ(t, "TERM_PROGRAM=other")
			p.put(t, filepath.Join(dir, "sessions", "4242.json"), fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"777"}`, paneSession))
		},
		"a tool that keeps no such files runs in the folder": func(p *panes, dir string) {
			p.environ(t, "TERM_PROGRAM=other")
			_ = os.RemoveAll(filepath.Join(dir, "sessions"))
			p.put(t, filepath.Join(procRoot, "4242", "cmdline"), "claude\x00")
			if err := os.Symlink(dir, filepath.Join(procRoot, "4242", "cwd")); err != nil {
				t.Fatal(err)
			}
		},
		"a folder the owner did not accept": func(p *panes, dir string) { p.put(t, dir+".json", "{}") },
		"no way to continue":                func(p *panes, _ string) { p.readers[0].continueSession = nil },
		"no tool":                           func(p *panes, _ string) { t.Setenv("PATH", t.TempDir()) },
		"no folder": func(p *panes, dir string) {
			for path, f := range p.cache.Files {
				f.Dir = filepath.Join(dir, "gone")
				p.cache.Files[path] = f
			}
		},
	} {
		p := ended(t, `turn "$words"`)
		_, _, dir := p.find("session:" + paneSession)
		procRoot = filepath.Join(dir, "proc")
		change(p, dir)
		list, err := p.List(t.Context(), DefaultDays)
		if err != nil || list.Items[0].Say {
			t.Errorf("%s: offered (%v)", name, err)
		}
		// Only one that is open now can be answered once it ends.
		if open := strings.Contains(name, "open in") || strings.Contains(name, "runs in"); list.Items[0].SayLater != open {
			t.Errorf("%s: offered for later: %v", name, list.Items[0].SayLater)
		}
		if err := p.Say(t.Context(), "session:"+paneSession, "yes", "Merge it?"); !errors.Is(err, ErrSay) || strings.Contains(p.calls(), "claude") {
			t.Errorf("%s: %v, ran %q", name, err, p.calls())
		}
	}
}

// A continued turn whose session has not moved for quietFor is stopped, scope and all, also by a June started since, and the session comes back and takes words again.
func TestAHungTurnIsStopped(t *testing.T) {
	p := ended(t, `turn "$words"; exec sleep 60`)
	if err := p.Say(t.Context(), "session:"+paneSession, "yes", "Merge it?"); err != nil {
		t.Fatal(err)
	}
	later := &panes{Service: New(p.store, filepath.Join(t.TempDir(), "none"), filepath.Dir(p.path))}
	later.readers, later.cache.Files = p.readers, p.cache.Files
	now := time.Now()
	later.tend(now.Add(quietFor - time.Minute))
	if it := later.shown(t); !it.Running || strings.Contains(p.calls(), "systemctl") {
		t.Fatalf("stopped too early: %+v", it)
	}
	path, _, _ := p.find("session:" + paneSession)
	if err := os.Chtimes(path, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	later.tend(now.Add(quietFor + time.Minute))
	if it := later.shown(t); !it.Running {
		t.Fatalf("stopped though the session moved: %+v", it)
	}
	// Without the session's file nobody can tell, so nothing is stopped.
	later.mu.Lock()
	files := later.cache.Files
	later.cache.Files = nil
	later.mu.Unlock()
	later.tend(now.Add(time.Hour + quietFor + time.Minute))
	later.mu.Lock()
	later.cache.Files = files
	later.mu.Unlock()
	if it := later.shown(t); !it.Running {
		t.Fatalf("stopped without its file: %+v", it)
	}
	later.tend(now.Add(time.Hour + quietFor + time.Minute))
	it := later.shown(t)
	for end := time.Now().Add(5 * time.Second); it.Running && time.Now().Before(end); it = later.shown(t) {
		time.Sleep(boxEvery)
	}
	if it.State != NeedsYou || !it.Say || it.Question != "It stopped answering, so June stopped it. It did get your answer." {
		t.Errorf("shown as %+v", it)
	}
	if !strings.Contains(p.calls(), "systemctl --user kill --signal=KILL june-turn-"+paneSession) {
		t.Errorf("its scope was left: %q", p.calls())
	}
}

// The file of a turn is kept while the turn runs and while its session shows how it ended, and removed once the session went on without June or the list no longer looks back that far.
func TestATurnsFileIsRemovedWhenUsedUp(t *testing.T) {
	p, now := ended(t, ""), time.Now()
	path, uuid, _ := p.find("session:" + paneSession)
	_, start, _ := stat(os.Getpid())
	alive, stopped, result := fmt.Sprintf(`{"pid":%d,"start":%q}`, os.Getpid(), start), `{"pid":1,"start":"no"}`, `{"type":"result"}`
	old := now.AddDate(0, 0, -DefaultDays-1)
	for name, c := range map[string]struct {
		file  string
		last  time.Time
		open  bool
		going bool
		at    time.Time
		kept  bool
	}{
		"just stopped":             {stopped, now.Add(-time.Minute), true, false, now, true},
		"just finished":            {result, now.Add(-time.Minute), false, false, now, true},
		"went on":                  {result, now.Add(time.Minute), true, false, now, false},
		"went on after it stopped": {stopped, now.Add(time.Minute), false, false, now, false},
		"old":                      {stopped, old, true, false, now.AddDate(0, 0, DefaultDays+1), false},
		"runs":                     {alive, now.Add(time.Minute), false, false, now, true},
		"starts":                   {"", now.Add(time.Minute), false, true, now, true},
	} {
		p.put(t, p.turnFile(uuid), c.file)
		p.cache.Files[path] = session{Dir: filepath.Dir(path), Last: c.last, Open: c.open}
		p.going = map[string]bool{uuid: c.going}
		p.tend(c.at)
		if _, err := os.Stat(p.turnFile(uuid)); (err == nil) != c.kept {
			t.Errorf("%s: kept %v, want %v", name, err == nil, c.kept)
		}
	}
}

// refusing is a result in which the tool was refused each command.
func refusing(commands ...string) string {
	var all []string
	for _, c := range commands {
		b, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": c, "description": "Harmless"}})
		all = append(all, string(b))
	}
	return `{"type":"result","is_error":false,"permission_denials":[` + strings.Join(all, ",") + `]}`
}

// A press on Allow gives the session a rule for exactly what it was refused, for that turn alone, and typed words never do. What is refused again after a yes is not offered again.
func TestAllowIsForWhatWasRefusedAndOneTurn(t *testing.T) {
	id := "session:" + paneSession
	const push = "It wants to run this, and needs your yes:\ngit push (now)"
	p := ended(t, `turn "$words"; echo '`+refusing("git push (now)", "git push (now)")+`'`)
	settled := func() Item {
		t.Helper()
		it := p.shown(t)
		for end := time.Now().Add(5 * time.Second); it.Running && time.Now().Before(end); it = p.shown(t) {
			time.Sleep(boxEvery)
		}
		return it
	}
	ruled := func() int { return strings.Count(p.calls(), "\"allow\":[\"Bash(git push \\(now\\))\"]") }
	for _, words := range []string{"yes", "yes, run it"} {
		if err := p.Say(t.Context(), id, words, p.shown(t).Question); err != nil {
			t.Fatal(err)
		}
		if it := settled(); !it.Allow || !it.Say || it.Question != push || it.suggestion("Yes") != "" || ruled() != 0 {
			t.Fatalf("after %q: %+v, ran %q", words, it, p.calls())
		}
	}
	if err := p.Allow(t.Context(), id, "It wants to run this, and needs your yes:\nls"); !errors.Is(err, ErrSay) || ruled() != 0 {
		t.Errorf("allowed something the owner did not see: %v", err)
	}
	if err := p.Allow(t.Context(), id, push); err != nil || ruled() != 1 {
		t.Fatalf("%v, ran %q", err, p.calls())
	}
	if strings.Contains(p.calls(), "the first thing") {
		t.Error("told that something else was refused too")
	}
	it := settled()
	if it.Allow || !strings.HasPrefix(it.Question, "It was still refused this after your yes") {
		t.Errorf("after a yes that did not help: %+v", it)
	}
	if err := p.Allow(t.Context(), id, it.Question); !errors.Is(err, ErrSay) {
		t.Errorf("allowed what cannot be: %v", err)
	}
	if err := p.Say(t.Context(), id, "leave it", it.Question); err != nil || ruled() != 1 {
		t.Errorf("the rule outlived its turn: %v, ran %q", err, p.calls())
	}
}

// All that was refused is shown and allowed together only when each has a rule, and otherwise the first alone.
func TestWhatIsAllowedIsWhatIsShown(t *testing.T) {
	for name, c := range map[string]struct {
		commands, says, rules []string
	}{
		"one":        {[]string{"a"}, []string{"a"}, []string{"Bash(a)"}},
		"twice":      {[]string{"a", "a"}, []string{"a"}, []string{"Bash(a)"}},
		"both":       {[]string{"a", "b"}, []string{"a", "b"}, []string{"Bash(a)", "Bash(b)"}},
		"second not": {[]string{"a", "b *"}, []string{"a"}, []string{"Bash(a)"}},
		"too long":   {[]string{"a", strings.Repeat("b", allowRunes)}, []string{"a"}, []string{"Bash(a)"}},
		"first not":  {[]string{"a *", "b"}, []string{"a *"}, nil},
	} {
		var got turn
		if err := json.Unmarshal([]byte(refusing(c.commands...)), &got); err != nil {
			t.Fatal(err)
		}
		if says, rules, _ := got.wanted(claudeRule); !slices.Equal(says, c.says) || !slices.Equal(rules, c.rules) {
			t.Errorf("%s: %q %q", name, says, rules)
		}
	}
}

// A rule covers one command and nothing else. What the tool would read as a pattern, what the card cannot show whole, and what can only be allowed more widely get none.
func TestARuleIsExact(t *testing.T) {
	for _, c := range []struct{ tool, input, rule string }{
		{"Bash", `{"command":"rm -rf \"a, b\" [x]"}`, `Bash(rm -rf "a, b" [x])`},
		{"Bash", `{"command":"echo $(id)\nls a\\ b"}`, "Bash(echo $\\(id\\)\nls a\\\\ b)"},
		{"Bash", `{"command":"rm *.txt"}`, ""},
		{"Bash", `{"command":"git push:*"}`, ""},
		{"Bash", `{"command":"ls "}`, ""},
		{"Bash", `{"command":""}`, ""},
		{"Bash", `{"command":"ls \u202e x"}`, ""},
		{"Bash", `{"command":"ls\rrm x"}`, ""},
		{"Bash", `{"command":"ls","dangerouslyDisableSandbox":true}`, ""},
		{"Bash", `{"command":"` + strings.Repeat("x", allowRunes+1) + `"}`, ""},
		{"Bash", `{"command":"ls` + strings.Repeat(`\n`, allowLines) + `rm x"}`, ""},
		{"Bash", `{"command":"ls  x"}`, ""},
		{"Bash", `{"command":"ls \nrm x"}`, ""},
		{"Bash", `{"command":"curl g\u0456thub.com"}`, ""},
		{"Bash", `{"command":"\u05d0 ls"}`, ""},
		{"Write", `{"file_path":"/a/b.txt"}`, ""},
		{"WebFetch", `{"url":"https://example.com/a"}`, ""},
		{"mcp__mail__send", `{"to":"x"}`, ""},
	} {
		var d denial
		if err := json.Unmarshal([]byte(`{"tool_name":"`+c.tool+`","tool_input":`+c.input+`}`), &d); err != nil {
			t.Fatal(err)
		}
		if got := claudeRule(d); got != c.rule {
			t.Errorf("%s %s: %q, want %q", c.tool, c.input[:min(60, len(c.input))], got, c.rule)
		}
	}
}
