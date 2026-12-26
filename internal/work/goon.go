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

// claudeGoOn continues a Claude Code session without a terminal. The session gets the owner's own settings, except that skipping every permission check is off, and what would need their yes is refused and listed in the result it prints.
var claudeGoOn = []string{"-p", "--output-format", "json", "--settings", `{"permissions":{"disableBypassPermissionsMode":"disable"}}`, "--resume"}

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

// turn is what the file of a turn June continued says. June writes the process, when it started, its scope if it has one, Given once the session held the owner's words, and Hung when she stopped it because it no longer moved, and the tool prints its result at the end. The file outlives June, so she knows of the turn after a restart.
type turn struct {
	Pid   int    `json:"pid"`
	Start string `json:"start"`
	Scope string `json:"scope"`
	Given bool   `json:"given"`
	Hung  bool   `json:"hung"`

	Type   string `json:"type"`
	Failed bool   `json:"is_error"`
	Result string `json:"result"`
	Denied []struct {
		Tool  string `json:"tool_name"`
		Input struct {
			Description string `json:"description"`
			Command     string `json:"command"`
			File        string `json:"file_path"`
		} `json:"tool_input"`
	} `json:"permission_denials"`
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

// wanted names what the tool wanted a yes for and was refused, each once.
func (t turn) wanted() string {
	var all []string
	for _, d := range t.Denied {
		what := util.OneLine(cmp.Or(d.Input.Description, d.Input.Command, d.Input.File))
		if what = strings.TrimSuffix(d.Tool+": "+util.Runes(what, labelRunes), ": "); !slices.Contains(all, what) {
			all = append(all, what)
		}
	}
	return util.Runes(strings.Join(all, "; "), askTailRunes)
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
		says = append(says, "It needs your yes for this and did not do it: "+t.wanted()+".")
	default:
		return it
	}
	if t.Given {
		says = append(says, "It did get your answer.")
	} else {
		says = append(says, "June cannot tell whether it got your answer.")
	}
	// After a turn that was cut off, the question June has read is the one already answered.
	if finished && !t.Failed || !t.Given && !f.Open {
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

// goOn continues an ended session with the owner's words, by its tool's own command in the session's folder, and leaves it running, outside June's own systemd unit where it can. Input: the session's reader, file, id and folder, and the words. Output: nil once the session's file holds the words; ErrSay when the tool ended without them; any other error when June had to stop it and cannot tell.
func (s *Service) goOn(r reader, path, uuid, dir, words string) error {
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
	command := func() *exec.Cmd {
		cmd := exec.Command(r.tool, append(slices.Clone(r.goOn), uuid)...)
		cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, ownersEnv(), strings.NewReader(words), out, out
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
			over()
			slog.Warn("a session could not be continued", "error", err)
			return refused{why: "June could not start that session's tool, so she sent nothing."}
		}
	}
	_, start, _ := stat(cmd.Process.Pid)
	note(out, map[string]any{"pid": cmd.Process.Pid, "start": start, "scope": scope})
	ended := make(chan struct{})
	go func() {
		if err := cmd.Wait(); err != nil {
			slog.Warn("a session June continued ended with an error", "error", err)
		}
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
