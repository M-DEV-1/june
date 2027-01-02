package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"june/internal/util"
)

var (
	// ErrOpen means the session is open where June could not bring a window forward, in a terminal or in a turn of her own, so no second copy was started.
	ErrOpen = errors.New("that session is already open")
	// ErrNoSession means the id names no session June has read from disk.
	ErrNoSession = errors.New("no such session")
)

// terminal returns the desktop's own terminal program and the argument after which it takes a command, as the desktop's settings name them. It is a variable so a test can name a stand-in program.
var terminal = func(ctx context.Context) ([]string, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("opening a terminal is not built for this system")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var found []string
	for _, key := range []string{"exec", "exec-arg"} {
		out, err := exec.CommandContext(ctx, "gsettings", "get", "org.gnome.desktop.default-applications.terminal", key).Output()
		if err != nil {
			return nil, err
		}
		if value := strings.Trim(strings.TrimSpace(string(out)), "'"); value != "" {
			found = append(found, value)
		}
	}
	if len(found) == 0 {
		return nil, errors.New("the desktop names no terminal")
	}
	return found, nil
}

// procRoot is where the running processes are read from. It is a variable so a test can point it at made-up files.
var procRoot = "/proc"

// stat returns the parent and the start time of process pid as the system gives them, and false when there is no such process.
func stat(pid int) (parent int, start string, ok bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	// The name before the last bracket can hold spaces, and the fields counted from 3 follow it.
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if err != nil || len(f) < 20 {
		return 0, "", false
	}
	parent, _ = strconv.Atoi(f[1])
	return parent, f[19], true
}

// running reads the files a tool keeps in liveDir, one for each session that is running, and returns each session's process. The file names it exactly: its process still has the start time the file gives. Only pid, sessionId and procStart are read from such a file. It is nil when the tool keeps none.
func running(liveDir string) map[string]int {
	files, _ := filepath.Glob(filepath.Join(liveDir, "*.json"))
	if liveDir == "" || len(files) == 0 {
		return nil
	}
	pids := map[string]int{}
	for _, file := range files {
		var live struct {
			Pid       int    `json:"pid"`
			SessionID string `json:"sessionId"`
			ProcStart string `json:"procStart"`
		}
		b, _ := os.ReadFile(file)
		if json.Unmarshal(b, &live) != nil {
			continue
		}
		if _, start, ok := stat(live.Pid); ok && start == live.ProcStart {
			pids[live.SessionID] = live.Pid
		}
	}
	return pids
}

// holder returns the process that has the session open now, or 0. Input: the processes running returned for its tool, the tool, the session's id and its folder. Without the first it is a process of the tool's name whose folder is dir.
// ponytail: without such files two sessions of one tool in one folder are not told apart, and only Linux is read.
func holder(live map[string]int, tool, uuid, dir string) int {
	if live != nil {
		return live[uuid]
	}
	procs, _ := filepath.Glob(filepath.Join(procRoot, "[0-9]*", "cwd"))
	for _, cwd := range procs {
		if at, err := os.Readlink(cwd); err != nil || dir == "" || at != dir {
			continue
		}
		line, _ := os.ReadFile(filepath.Join(filepath.Dir(cwd), "cmdline"))
		for _, arg := range bytes.SplitN(line, []byte{0}, 3)[:min(2, bytes.Count(line, []byte{0}))] {
			if pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(cwd))); filepath.Base(string(arg)) == tool {
				return pid
			}
		}
	}
	return 0
}

// find returns the file, the tool's own id and the folder of the session an item stands for, or "" three times when June has read no such session.
func (s *Service) find(item string) (path, uuid, dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for path, f := range s.cache.Files {
		uuid := sessionID.FindString(strings.TrimSuffix(filepath.Base(path), ".jsonl"))
		if uuid != "" && s.readerOf(path).add != nil && f.Dir != "" && "session:"+uuid == item {
			return path, uuid, f.Dir
		}
	}
	return "", "", ""
}

// startWait is how long a terminal that was started is watched for a bad exit before the session counts as opened.
const startWait = time.Second

// seenWait is how long a session started in a terminal is waited for, to bring its window forward. It is a variable so a test need not wait that long.
var seenWait = 5 * time.Second

// Recent is what June shows of a session when it cannot bring its window forward. Input: the item's id. Output: one line that says where the session is, or that June has nothing saved of it, and its last turns as plain text, "" when there are none.
func (s *Service) Recent(id string) (says, turns string) {
	path, uuid, dir := s.find(id)
	if path == "" {
		return "June has no saved turns of this session.", ""
	}
	r := s.readerOf(path)
	switch pid := s.openAs(running(r.live), r, uuid, dir); {
	case pid == ownTurn:
		says = "June is running a turn of it now, in " + dir + "."
	case pid == 0:
		says = "It is not running now. Its folder is " + dir + "."
	default:
		where := "a terminal"
		if p, ok := claimed(pid); ok {
			where = "a " + strings.ToLower(p.idVar[:strings.IndexByte(p.idVar, '_')]) + " pane"
		}
		says = "It is running in " + where + " in " + dir + "."
	}
	if turns = lastTurns(path, "You:", r.tool+":"); turns == "" {
		says += " June has no saved turns of it."
	}
	return says, turns
}

// Open brings the session in front of the owner and, once it is there, puts its question off until the session moves again. A session that is open in a terminal is shown there (see show), and when it cannot be the answer is ErrOpen with the folder it is open in. Any other session has its own tool started on it in the desktop's terminal, in the session's folder. The id, the tool and the folder are the ones June read from the session file, and each reaches the terminal as its own argument.
func (s *Service) Open(ctx context.Context, id string) error {
	path, uuid, dir := s.find(id)
	if path == "" {
		return ErrNoSession
	}
	r := s.readerOf(path)
	args := []string{r.tool, r.resume, uuid}
	if pid := s.openAs(running(r.live), r, uuid, dir); pid != 0 {
		if s.show(ctx, pid) {
			return s.SetMark(ctx, id, MarkHidden)
		}
		return fmt.Errorf("%w, in %s", ErrOpen, dir)
	}
	term, err := terminal(ctx)
	if err != nil {
		return err
	}
	if args[0], err = exec.LookPath(args[0]); err != nil {
		return err
	}
	cmd := exec.Command(term[0], append(term[1:], args...)...)
	cmd.Dir, cmd.Env = dir, util.StartupEnviron()
	if err := cmd.Start(); err != nil {
		return err
	}
	// A terminal that cannot start the tool ends at once with an error, and then nothing was opened.
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			return fmt.Errorf("the terminal closed at once: %w", err)
		}
	case <-time.After(startWait):
	}
	// The desktop can leave a window that June's daemon opened behind the others, so it is raised once the session runs in it.
	for end := time.Now().Add(seenWait); r.live != "" && time.Now().Before(end); time.Sleep(boxEvery) {
		if pid := running(r.live)[uuid]; pid > 0 {
			s.show(ctx, pid)
			break
		}
	}
	return s.SetMark(ctx, id, MarkHidden)
}
