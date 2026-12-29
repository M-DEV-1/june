package work

import (
	"cmp"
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
	"strings"
	"time"

	"june/internal/util"
)

// claudeGoOn returns the arguments that continue a Claude Code session without a terminal, with the rules in allow added for that one turn. The session gets the owner's own settings, except that skipping every permission check is off, and what would need their yes is refused and listed in the result it prints.
func claudeGoOn(allow []string) []string {
	permissions := map[string]any{"disableBypassPermissionsMode": "disable"}
	if len(allow) > 0 {
		permissions["allow"] = allow
	}
	settings, _ := json.Marshal(map[string]any{"permissions": permissions})
	return []string{"-p", "--output-format", "json", "--settings", string(settings), "--resume"}
}

// goOnWait is how long a continued session has to write the owner's words into its file. It is a variable so a test need not wait that long.
var goOnWait = 30 * time.Second

// quietFor is how long a continued turn may run with nothing new in the session's file before June takes it for hung. One long build writes nothing until it ends.
const quietFor = 3 * time.Hour

// ownTurn is the process openAs names for a turn June continued, which has no window to show.
const ownTurn = -1

// claudeTrusts returns whether the owner has accepted a folder in Claude Code, which keeps that in config by folder. As there, a folder counts with the ones above it up to its repository's top, and a worktree with its repository.
func claudeTrusts(config string) func(dir string) bool {
	return func(dir string) bool {
		var kept struct {
			Projects map[string]struct {
				Accepted bool `json:"hasTrustDialogAccepted"`
			}
		}
		b, _ := os.ReadFile(config)
		_ = json.Unmarshal(b, &kept)
		dir, err := filepath.EvalSymlinks(dir)
		for err == nil && !kept.Projects[dir].Accepted {
			if info, statErr := os.Stat(filepath.Join(dir, ".git")); statErr == nil {
				repo := worktreeOf(dir)
				return !info.IsDir() && repo != "" && kept.Projects[repo].Accepted
			}
			if dir == filepath.Dir(dir) {
				return false
			}
			dir = filepath.Dir(dir)
		}
		return err == nil
	}
}

// worktreeOf returns the repository dir is a git worktree of, or "" unless that repository names dir as its worktree too.
func worktreeOf(dir string) string {
	own, _ := os.ReadFile(filepath.Join(dir, ".git"))
	at := strings.TrimSpace(strings.TrimPrefix(string(own), "gitdir: "))
	back, _ := os.ReadFile(filepath.Join(at, "gitdir"))
	repo, inRepo := strings.CutSuffix(filepath.Dir(at), filepath.Join("/", ".git", "worktrees"))
	if !inRepo || strings.TrimSpace(string(back)) != filepath.Join(dir, ".git") {
		return ""
	}
	return repo
}

// canGoOn reports whether June can continue an ended session of this tool that worked in dir. Which sessions have ended is known on Linux only.
func (r reader) canGoOn(dir string) bool {
	info, err := os.Stat(dir)
	if runtime.GOOS != "linux" || r.goOn == nil || err != nil || !info.IsDir() || !r.trusts(dir) {
		return false
	}
	_, err = exec.LookPath(r.tool)
	return err == nil
}

// ownersEnv is the environment June was started with, without a pane's names and without what would make Claude Code use another account or endpoint, or take itself for a part of another session. The folder of its settings stays, since June reads the sessions there.
func ownersEnv() []string {
	return slices.DeleteFunc(noPane(util.StartupEnviron()), func(v string) bool {
		return strings.HasPrefix(v, "ANTHROPIC_") || strings.HasPrefix(v, "CLAUDE") && !strings.HasPrefix(v, "CLAUDE_CONFIG_DIR=")
	})
}

// denial is one thing a tool wanted to do that needs the owner's yes, as Claude Code lists it. Its description is left out, since the model writes it and the owner must see what they allow.
type denial struct {
	Tool  string `json:"tool_name"`
	Input struct {
		Command string `json:"command"`
		File    string `json:"file_path"`
		URL     string `json:"url"`
		Unboxed bool   `json:"dangerouslyDisableSandbox"`
	} `json:"tool_input"`
}

// says is the denial in the tool's own words: the command, or the tool with its file or address.
func (d denial) says() string {
	return cmp.Or(d.Input.Command, strings.TrimSpace(d.Tool+" "+cmp.Or(d.Input.File, d.Input.URL)))
}

// allowRunes and allowLines are the longest command the owner can allow from June: what a card shows whole, with nothing behind a fold (see ASKED_MOST in app/src/box.ts).
const (
	allowRunes = 160
	allowLines = 4
)

// claudeRule returns the Claude Code rule that allows what was refused and nothing else, or "" when there is none. In a rule a * stands for any text, an address can only be allowed with its whole site and a file for any change to it, and what a card cannot show whole and as it is cannot be allowed.
func claudeRule(d denial) string {
	what := d.Input.Command
	// Letters of other scripts can look like these or turn the line around.
	unseen := func(r rune) bool { return r != '\n' && (r < ' ' || r > '~') }
	if d.Tool != "Bash" || d.Input.Unboxed || what == "" || what != strings.TrimSpace(what) || len([]rune(what)) > allowRunes || strings.Count(what, "\n") >= allowLines || strings.Contains(what, "  ") || strings.Contains(what, " \n") || strings.Contains(what, "*") || strings.ContainsFunc(what, unseen) {
		return ""
	}
	return "Bash(" + strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(what) + ")"
}

// wanted returns what the turn was refused, each once, in the words the owner reads, and the rules that allow it. It is all of it when each can be allowed, and otherwise the first alone, without a rule when that one cannot be. again means the turn was refused what the owner had already allowed it.
func (t turn) wanted(rule func(denial) string) (says, rules []string, again bool) {
	for _, d := range t.Denied {
		if slices.Contains(says, d.says()) {
			continue
		}
		says, rules = append(says, d.says()), append(rules, rule(d))
	}
	// All of it stands on one card, so it must fit there together too.
	if all := strings.Join(says, "\n"); slices.Contains(rules, "") || len([]rune(all)) > allowRunes || strings.Count(all, "\n") >= allowLines {
		says, rules = says[:1], slices.DeleteFunc(rules[:1], func(r string) bool { return r == "" })
	}
	again = slices.ContainsFunc(rules, func(r string) bool { return slices.Contains(t.Allowed, r) })
	if again {
		rules = nil
	}
	return says, rules, again
}

// turn is what the file of a turn June continued says. June writes the process, when it started, its scope if it has one, what the owner allowed it, Given once the session held the owner's words, and Hung when she stopped it because it no longer moved, and the tool prints its result at the end. The file outlives June, so she knows of the turn after a restart.
type turn struct {
	Pid   int    `json:"pid"`
	Start string `json:"start"`
	Scope string `json:"scope"`
	Given bool   `json:"given"`
	Hung  bool   `json:"hung"`
	// Allowed is the rules the owner's yes gave this turn.
	Allowed []string `json:"allowed"`

	Type   string   `json:"type"`
	Failed bool     `json:"is_error"`
	Result string   `json:"result"`
	Denied []denial `json:"permission_denials"`
	// wrote is when the file was last written.
	wrote time.Time
}

func (s *Service) turnFile(uuid string) string {
	return filepath.Join(filepath.Dir(s.path), "turns", uuid+".json")
}

// lastTurn returns the last turn June continued in the session, and false when there is none.
func (s *Service) lastTurn(uuid string) (t turn, ok bool) {
	info, err := os.Stat(s.turnFile(uuid))
	if err != nil {
		return t, false
	}
	b, _ := os.ReadFile(s.turnFile(uuid))
	for line := range strings.Lines(string(b)) {
		// A line that is no JSON or a field of an unexpected shape is skipped and the rest is still used.
		_ = json.Unmarshal([]byte(line), &t)
	}
	t.wrote = info.ModTime()
	return t, true
}

// note adds a line of June's to a turn's file.
func note(file io.Writer, what map[string]any) {
	b, _ := json.Marshal(what)
	_, _ = fmt.Fprintf(file, "\n%s\n", b)
}

// tend stops each continued turn whose session has not moved for quietFor, also one that an earlier June started. The session's item then says so. It removes the file of a turn that has ended once its session went on without June or the list no longer looks back that far.
func (s *Service) tend(now time.Time) {
	files, _ := filepath.Glob(s.turnFile("*"))
	for _, file := range files {
		uuid := strings.TrimSuffix(filepath.Base(file), ".json")
		path, _, _ := s.find("session:" + uuid)
		// The lock is held from the look to the removal, so a turn that starts now keeps its file.
		s.mu.Lock()
		t, _ := s.lastTurn(uuid)
		if !s.going[uuid] && !t.running() && (t.passed(s.cache.Files[path]) || t.wrote.Before(cutoff(now, DefaultDays))) {
			os.Remove(file)
		}
		s.mu.Unlock()
		// A session whose file is not known cannot be told to be hung.
		info, err := os.Stat(path)
		if err != nil || !t.running() {
			continue
		}
		moved := slices.MaxFunc([]time.Time{t.wrote, info.ModTime()}, time.Time.Compare)
		if now.Sub(moved) <= quietFor {
			continue
		}
		slog.Warn("a session June continued has not moved for too long and is stopped", "quiet", now.Sub(moved))
		if out, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0); err == nil {
			note(out, map[string]any{"hung": true})
			out.Close()
		}
		if t.Scope != "" {
			_ = util.KillScope(t.Scope)
		}
		_ = util.KillProcessGroup(&exec.Cmd{Process: &os.Process{Pid: t.Pid}})
	}
}

// passed reports whether the session went on without June after the turn.
func (t turn) passed(f session) bool {
	return (t.Type == "result" || !f.Open) && f.Last.After(t.wrote.Add(time.Second))
}

// running reports whether the turn's process is still there.
func (t turn) running() bool {
	_, start, ok := stat(t.Pid)
	return ok && start == t.Start
}

// openAs returns the process that has the session open now, as holder does, or ownTurn from the moment June continues it until that has ended.
func (s *Service) openAs(live map[string]int, r reader, uuid, dir string) int {
	s.mu.Lock()
	going := s.going[uuid]
	s.mu.Unlock()
	if t, _ := s.lastTurn(uuid); going || t.running() {
		return ownTurn
	}
	return holder(live, r.tool, uuid, dir)
}

// continued returns a session's item as the last turn June continued left it: at work while that turn runs, and waiting for the owner when it stopped or was refused a yes, until the session goes on without June. The caller holds the lock.
func (s *Service) continued(it Item, f session, r reader, uuid string, now time.Time) Item {
	t, ok := s.lastTurn(uuid)
	if !ok || it.State == Done {
		return it
	}
	if s.going[uuid] || t.running() {
		it.State, it.Question, it.Running = InProgress, "", true
		return it
	}
	finished := t.Type == "result"
	if t.passed(f) || running(r.live)[uuid] > 0 {
		return it
	}
	var says []string
	switch {
	case t.Hung:
		says = append(says, "It stopped answering, so June stopped it.")
	case !finished || t.Failed:
		says = append(says, "It stopped before it was finished.")
		if s.Why != nil && t.Result != "" {
			says = append(says, s.Why(errors.New(t.Result)))
		}
	case len(t.Denied) > 0:
		what, rules, again := t.wanted(r.rule)
		lead := "It wants to do this, and needs your yes:"
		switch {
		case again:
			lead = "It was still refused this after your yes, so it has to be allowed in the session itself:"
		case len(rules) == 0:
			lead = "It wants to do this, which has to be allowed in the session itself:"
		case !slices.ContainsFunc(t.Denied, func(d denial) bool { return d.Input.Command == "" }):
			lead = "It wants to run this, and needs your yes:"
		}
		it.State, it.Running, it.said, it.Allow = NeedsYou, false, f.Reply, len(rules) > 0
		it.Question = lead + "\n" + strings.Join(what, "\n")
		return settle(it, now)
	default:
		return it
	}
	if t.Given {
		says = append(says, "It did get your answer.")
	} else {
		says = append(says, "June cannot tell whether it got your answer.")
	}
	// After a turn that was cut off, the question June has read is the one already answered.
	if !t.Given && !f.Open {
		says = append(says, f.Question)
	}
	it.State, it.Running, it.said = NeedsYou, false, f.Reply
	it.Question = strings.Join(slices.DeleteFunc(says, func(say string) bool { return say == "" }), " ")
	return settle(it, now)
}

// took reports whether the session file at path holds the owner's words as a turn added after June last read it.
func took(path string, was session, words string) (found bool) {
	info, err := os.Stat(path)
	if err != nil || info.Size() < was.Offset {
		return false
	}
	_, _ = read(path, info.Size(), was, func(_ *session, line []byte) {
		var r record
		_ = json.Unmarshal(line, &r)
		found = found || r.Type == "user" && !r.IsMeta && !r.Sidechain && strings.TrimSpace(text(r.Message.Content)) == words
	})
	return found
}

// goOn continues an ended session with the owner's words, by its tool's own command in the session's folder, and leaves it running, outside June's own systemd unit where it can. Input: the session's reader, file, id and folder, the words, and the rules the owner allows for this turn alone. Output: nil once the session's file holds the words; ErrSay when the tool ended without them; any other error when June had to stop it and cannot tell.
func (s *Service) goOn(r reader, path, uuid, dir, words string, allow []string) error {
	if !r.canGoOn(dir) {
		return refused{why: "June cannot continue that session: its tool or folder is gone, or you have not trusted the folder in that tool."}
	}
	s.mu.Lock()
	was := s.cache.Files[path]
	if s.going == nil {
		s.going = map[string]bool{}
	}
	s.going[uuid] = true
	s.mu.Unlock()
	over := func() {
		s.mu.Lock()
		delete(s.going, uuid)
		s.mu.Unlock()
	}
	file := s.turnFile(uuid)
	_ = os.MkdirAll(filepath.Dir(file), 0o700)
	out, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		over()
		slog.Warn("a session could not be continued", "error", err)
		return refused{why: "June could not keep track of that session, so she sent nothing."}
	}
	defer out.Close()
	// What the tool complains of goes to a file of its own without a name, so it can outlive June and is never read as the turn's result.
	complaints, err := os.CreateTemp("", "june-turn-")
	if err != nil {
		os.Remove(file)
		over()
		slog.Warn("a session could not be continued", "error", err)
		return refused{why: "June could not keep track of that session, so she sent nothing."}
	}
	os.Remove(complaints.Name())
	command := func() *exec.Cmd {
		cmd := exec.Command(r.tool, append(r.goOn(allow), uuid)...)
		cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, ownersEnv(), strings.NewReader(words), out, complaints
		return cmd
	}
	scope := fmt.Sprintf("june-turn-%s-%d", uuid, time.Now().UnixNano())
	cmd := command()
	if err := util.StartInScope(cmd, scope); err != nil {
		slog.Warn("a session is continued inside June's own unit, where it may end with her", "error", err)
		scope, cmd = "", command()
		util.Detach(cmd)
		if err := cmd.Start(); err != nil {
			os.Remove(file)
			complaints.Close()
			over()
			slog.Warn("a session could not be continued", "error", err)
			return refused{why: "June could not start that session's tool, so she sent nothing."}
		}
	}
	_, start, _ := stat(cmd.Process.Pid)
	note(out, map[string]any{"pid": cmd.Process.Pid, "start": start, "scope": scope, "allowed": allow})
	ended := make(chan struct{})
	go func() {
		if err := cmd.Wait(); err != nil {
			said := make([]byte, 2000)
			n, _ := complaints.ReadAt(said, 0)
			slog.Warn("a session June continued ended with an error", "error", err, "said", string(said[:n]))
		}
		complaints.Close()
		over()
		close(ended)
	}()
	gone := false
	for end := time.Now().Add(goOnWait); !gone && time.Now().Before(end); time.Sleep(boxEvery) {
		select {
		case <-ended:
			gone = true
		default:
		}
		if took(path, was, words) {
			note(out, map[string]any{"given": true})
			return nil
		}
	}
	if scope != "" {
		_ = util.KillScope(scope)
	}
	if !gone {
		_ = util.KillProcessGroup(cmd)
		<-ended
		note(out, map[string]any{"given": took(path, was, words)})
		return errors.New("June stopped that session because it did not start in time, and cannot tell whether your words arrived")
	}
	why := "That session's tool stopped before it took your words."
	if t, _ := s.lastTurn(uuid); s.Why != nil && t.Result != "" {
		why = strings.TrimSpace(why + " " + s.Why(errors.New(t.Result)))
	}
	os.Remove(file)
	return refused{why: why}
}
