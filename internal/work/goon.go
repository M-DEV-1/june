package work

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"june/internal/util"
)

// claudeGoOn continues a Claude Code session without a terminal. The session gets the owner's own settings, except that skipping every permission check is off, and what would need their yes is refused.
var claudeGoOn = []string{"-p", "--settings", `{"permissions":{"disableBypassPermissionsMode":"disable"}}`, "--resume"}

// goOnWait is how long a continued session has to write the owner's words into its file. It is a variable so a test need not wait that long.
var goOnWait = 30 * time.Second

// canGoOn reports whether June can continue an ended session of this tool that worked in dir.
func (r reader) canGoOn(dir string) bool {
	info, err := os.Stat(dir)
	if r.goOn == nil || err != nil || !info.IsDir() {
		return false
	}
	_, err = exec.LookPath(r.tool)
	return err == nil
}

// goOn continues an ended session with the owner's words, by its tool's own command in the session's folder, and leaves it running. Input: the session's reader, file, id and folder, and the words. Output: nil once the session's file holds a turn that came after the start, and otherwise an ErrSay, with the tool stopped.
func (s *Service) goOn(r reader, path, uuid, dir, text string) error {
	if !r.canGoOn(dir) {
		return refused{why: "That session has ended and June cannot continue it: its tool or its folder is not there."}
	}
	s.mu.Lock()
	was := s.cache.Files[path]
	s.mu.Unlock()
	cmd := exec.Command(r.tool, append(append([]string{}, r.goOn...), uuid)...)
	var out bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, noPane(util.StartupEnviron()), strings.NewReader(text), &out, &out
	// A program the session leaves running must not keep its end from being seen.
	cmd.WaitDelay = time.Second
	util.Detach(cmd)
	if err := cmd.Start(); err != nil {
		slog.Warn("a session could not be continued", "error", err)
		return refused{why: "June could not start that session's tool, so she sent nothing."}
	}
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		if err != nil {
			slog.Warn("a session June continued ended with an error", "error", err)
		}
		ended <- err
	}()
	// taken reports whether the file holds a turn newer than the ones June had read.
	taken := func() bool {
		info, err := os.Stat(path)
		if err != nil {
			return false
		}
		now, err := read(path, info.Size(), was, r.add)
		return err == nil && now.Last.After(was.Last)
	}
	for end := time.Now().Add(goOnWait); time.Now().Before(end); time.Sleep(boxEvery) {
		if taken() {
			return nil
		}
		select {
		case <-ended:
			if taken() {
				return nil
			}
			why := "That session's tool stopped before it took your words."
			if s.Why != nil {
				why = strings.TrimSpace(why + " " + s.Why(errors.New(out.String())))
			}
			return refused{why: why}
		default:
		}
	}
	_ = util.KillProcessGroup(cmd)
	<-ended
	if taken() {
		return nil
	}
	return refused{why: "That session did not start in time, so June stopped it and sent nothing."}
}
