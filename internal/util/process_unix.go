//go:build !windows

package util

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// OwnProcessGroup makes cmd start in a process group of its own, so KillProcessGroup reaches every process it starts as well as cmd itself.
func OwnProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// StartProcessGroup starts cmd. The process group OwnProcessGroup gave it is all KillProcessGroup needs here, so there is nothing to let go of afterwards. Output: a release func that does nothing, and the start error.
func StartProcessGroup(cmd *exec.Cmd) (release func(), err error) {
	return func() {}, cmd.Start()
}

// KillProcessGroup kills a started cmd and everything in its process group. Input: a cmd set up with OwnProcessGroup and already started. Output: the kill error, if any.
func KillProcessGroup(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// Detach makes cmd start in a session of its own, so it outlives the daemon and is not stopped with the daemon's terminal or process group.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// HideConsole does nothing outside Windows, where a started program never opens a console window of its own.
func HideConsole(cmd *exec.Cmd) {}

// KillWithDaemon does nothing outside Windows: on Linux a child started with ChildProcAttr or DieWithDaemon gets a parent-death signal instead.
func KillWithDaemon(cmd *exec.Cmd) {}

// scopeStartWait bounds how long StartInScope waits for systemd-run to make the scope and become the program. Making a scope is one call to the user's service manager, well under a second.
const scopeStartWait = 5 * time.Second

// StartInScope starts cmd detached in a systemd scope of its own (systemd-run --user --scope), so it is not stopped with the unit June runs in. Input: the command, and a name for the scope or "" for one systemd picks. Output: nil once cmd's process is the program itself, or why it could not be started there: no systemd-run, no user service manager to make the scope, or one that did not answer in time. After an error cmd is used up.
// systemd-run makes the scope and then becomes the program in the same process, or exits with an error when it cannot make it, so which of the two happened is told by the program that process is running.
func StartInScope(cmd *exec.Cmd, name string) error {
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return err
	}
	runExe, err := filepath.EvalSymlinks(run)
	if err != nil {
		return err
	}
	args := []string{run, "--user", "--scope", "--collect", "--quiet"}
	if name != "" {
		args = append(args, "--unit="+name+".scope")
	}
	cmd.Args = append(append(args, "--", cmd.Path), cmd.Args[1:]...)
	cmd.Path = run
	Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	exeLink := filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid), "exe")
	deadline := time.Now().Add(scopeStartWait)
	for {
		if target, err := os.Readlink(exeLink); err == nil && target != runExe {
			return nil
		}
		if !ProcessRunning(cmd.Process.Pid) {
			return fmt.Errorf("systemd-run could not make a scope: %v", cmd.Wait())
		}
		if !time.Now().Before(deadline) {
			cmd.Process.Kill()
			cmd.Wait()
			return fmt.Errorf("systemd-run did not start the program within %s", scopeStartWait)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// KillScope kills every process in the scope StartInScope made under name.
func KillScope(name string) error {
	return exec.Command("systemctl", "--user", "kill", "--signal=KILL", name+".scope").Run()
}

// ProcessRunning reports whether pid names a live process, a zombie counting as exited.
func ProcessRunning(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return false
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return true
	}
	// The state is the first field after the command name, which is in parentheses and may itself hold spaces or parentheses.
	s := string(stat)
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	return len(fields) == 0 || fields[0] != "Z"
}
