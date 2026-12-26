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
)

var (
	// ErrOpen means the session is open in a terminal whose window June could not bring forward, so no second copy was started.
	ErrOpen = errors.New("that session is already open in a terminal")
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

// holder returns the process that has the session open now, or 0. A tool that keeps a file for each running session in liveDir names it exactly: the file's session id is uuid and its process still has the start time the file gives. Only pid, sessionId and procStart are read from such a file. For any other tool it is a process of that name whose folder is dir.
// ponytail: without such files two sessions of one tool in one folder are not told apart, and only Linux is read.
func holder(liveDir, tool, uuid, dir string) int {
	if files, err := filepath.Glob(filepath.Join(liveDir, "*.json")); liveDir != "" && err == nil && len(files) > 0 {
		for _, file := range files {
			var live struct {
				Pid       int    `json:"pid"`
				SessionID string `json:"sessionId"`
				ProcStart string `json:"procStart"`
			}
			b, _ := os.ReadFile(file)
			if json.Unmarshal(b, &live) != nil || live.SessionID != uuid {
				continue
			}
			if _, start, ok := stat(live.Pid); ok && start == live.ProcStart {
				return live.Pid
			}
		}
		return 0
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

// startWait is how long a terminal that was started is watched for a bad exit before the session counts as opened.
const startWait = time.Second

// Open brings the session in front of the owner and puts its question off until the session moves again. A session that is open in a terminal has that terminal's window raised, found by walking up from the session's process to one that owns a window, and when no window is found the answer is ErrOpen with the folder it is open in. Any other session has its own tool started on it in the desktop's terminal, in the session's folder. The id, the tool and the folder are the ones June read from the session file, and each reaches the terminal as its own argument.
func (s *Service) Open(ctx context.Context, id string) error {
	var args []string
	dir, liveDir := "", ""
	s.mu.Lock()
	for path, f := range s.cache.Files {
		uuid := sessionID.FindString(strings.TrimSuffix(filepath.Base(path), ".jsonl"))
		if r := s.readerOf(path); uuid != "" && r.add != nil && f.Dir != "" && "session:"+uuid == id {
			args, dir, liveDir = []string{r.tool, r.resume, uuid}, f.Dir, r.live
		}
	}
	s.mu.Unlock()
	if args == nil {
		return ErrNoSession
	}
	if pid := holder(liveDir, args[0], args[2], dir); pid > 0 {
		if err := s.Mark(ctx, id, MarkHidden); err != nil {
			return err
		}
		for ok := s.Raise != nil; ok && pid > 1; pid, _, ok = stat(pid) {
			if raised, _ := s.Raise(ctx, uint32(pid)); raised {
				return nil
			}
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
	cmd.Dir = dir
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
	return s.Mark(ctx, id, MarkHidden)
}
