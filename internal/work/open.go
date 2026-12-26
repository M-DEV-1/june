package work

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	// ErrOpen means the session's tool is already running in its folder, so no second copy was started.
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

// inUse reports whether a program called tool is running in dir now, which is how an open terminal with that session looks from outside. It is a variable so a test can answer for it.
// ponytail: any session of the same tool in the same folder counts, and only Linux is read; ask the tool for its live sessions if it ever lists them.
var inUse = func(tool, dir string) bool {
	procs, _ := filepath.Glob("/proc/[0-9]*/cwd")
	for _, cwd := range procs {
		if at, err := os.Readlink(cwd); err != nil || dir == "" || at != dir {
			continue
		}
		line, _ := os.ReadFile(filepath.Join(filepath.Dir(cwd), "cmdline"))
		for _, arg := range bytes.SplitN(line, []byte{0}, 3)[:min(2, bytes.Count(line, []byte{0}))] {
			if filepath.Base(string(arg)) == tool {
				return true
			}
		}
	}
	return false
}

// Open starts the session's own tool on it in the desktop's terminal, in the session's folder, and puts its question off until the session moves again. The id, the tool and the folder are the ones June read from the session file, and each reaches the terminal as its own argument.
func (s *Service) Open(ctx context.Context, id string) error {
	var args []string
	dir := ""
	s.mu.Lock()
	for path, f := range s.cache.Files {
		uuid := sessionID.FindString(strings.TrimSuffix(filepath.Base(path), ".jsonl"))
		if r := s.readerOf(path); uuid != "" && r.add != nil && "session:"+uuid == id {
			args, dir = []string{r.tool, r.resume, uuid}, f.Dir
		}
	}
	s.mu.Unlock()
	if args == nil {
		return ErrNoSession
	}
	if inUse(args[0], dir) {
		return ErrOpen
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
	go func() { _ = cmd.Wait() }()
	return s.Mark(ctx, id, MarkHidden)
}
