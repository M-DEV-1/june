package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"june/internal/config"
	"june/internal/util"
)

// The daemon owns the desktop window's lifetime, so a user starts and stops one thing rather than two. The login entry launches the daemon (see autostart.go), the daemon launches the window, and quitting the daemon takes the window with it.

// windowHealthy is how long the window must stay up before a later crash is treated as a fresh problem rather than one more failure in a run of them.
const windowHealthy = 30 * time.Second

// windowStopGrace is how long a window is given to close itself after being asked, before it is killed.
const windowStopGrace = 3 * time.Second

// errNoWindow says the desktop window binary could not be found, which is normal on a machine running only the daemon.
var errNoWindow = errors.New("no desktop window binary found")

// exeSuffix is the ending the OS gives a program's file name: ".exe" on Windows, nothing elsewhere.
var exeSuffix = func() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}()

// windowBinary finds the desktop window to run. Input: none; it reads JUNE_WINDOW, the daemon's own location, and the current working directory. Output: the path to run, the full list of candidates it checked (so a caller with nothing to run can tell the user exactly where it looked), and errNoWindow when there is none. It looks at JUNE_WINDOW first so a developer can point at any build, then beside the daemon binary as an installed copy would sit, then at the two paths a checkout builds into, then at those same two paths under the working directory — `go build -o june . && ./june` from the repo root leaves the daemon binary sitting next to nothing, but app/src-tauri/target still hangs off the checkout's own working directory.
func windowBinary() (string, []string, error) {
	var candidates []string
	seen := map[string]bool{}
	add := func(path string) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		candidates = append(candidates, path)
	}
	if set := os.Getenv("JUNE_WINDOW"); set != "" {
		add(set)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		add(filepath.Join(dir, "june-window"+exeSuffix))
		add(filepath.Join(dir, "app", "src-tauri", "target", "release", "june"+exeSuffix))
		add(filepath.Join(dir, "app", "src-tauri", "target", "debug", "june"+exeSuffix))
	}
	if cwd, err := os.Getwd(); err == nil {
		add(filepath.Join(cwd, "app", "src-tauri", "target", "release", "june"+exeSuffix))
		add(filepath.Join(cwd, "app", "src-tauri", "target", "debug", "june"+exeSuffix))
		if matches, err := filepath.Glob(filepath.Join(cwd, "dist", "*", "june-window"+exeSuffix)); err == nil {
			for _, m := range matches {
				add(m)
			}
		}
	}
	for _, path := range candidates {
		info, err := os.Stat(path)
		// Windows has no execute bit, so there any file will do.
		if err != nil || info.IsDir() || (runtime.GOOS != "windows" && info.Mode()&0o111 == 0) {
			continue
		}
		// The daemon binary is named "june" too, so a candidate resolving back to this very process would fork the daemon endlessly.
		if same, err := sameFile(path); err == nil && same {
			continue
		}
		return path, candidates, nil
	}
	return "", candidates, errNoWindow
}

// sameFile reports whether path is this running program. Input: a candidate path. Output: true when it is the daemon's own binary, so it is never launched as the window.
func sameFile(path string) (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	a, err := os.Stat(exe)
	if err != nil {
		return false, err
	}
	b, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return os.SameFile(a, b), nil
}

// startWindow launches the window binary with the daemon's own environment. Input: the context that ends the window's life and the path to run. Output: the started command, or an error when it could not be started.
func startWindow(ctx context.Context, path string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, path)
	cmd.Dir = filepath.Dir(path)
	// The window is told which process is running it, so quitting from its tray can stop the daemon too and "Quit" means quitting June rather than leaving a headless daemon with no way back.
	cmd.Env = append(os.Environ(), fmt.Sprintf("JUNE_SUPERVISOR_PID=%d", os.Getpid()))
	// The window is asked to close rather than killed outright, so it can hide its windows and release the microphone before it goes. Windows cannot deliver an interrupt to another process, so there the failed signal goes straight to the kill.
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = windowStopGrace
	// Whatever the window prints, above all the overlay's "event stream" lines, goes to window.log beside june.log; without this it went to /dev/null and a drawing that never appeared left nothing to read.
	if f, err := windowLog(config.DataDir()); err == nil {
		cmd.Stdout = f
		cmd.Stderr = f
		defer f.Close()
	} else {
		slog.Warn("window log not opened, output dropped", "err", err)
	}
	// A window that outlives a daemon that crashed or was killed holds the show-window hotkey and draws a second bar beside the next daemon's.
	util.DieWithDaemon(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	util.KillWithDaemon(cmd)
	return cmd, nil
}

// windowLog opens the file the window's own output is appended to. Input: the directory the log lives in. Output: the open file, created 0600 like june.log because the window prints whatever the page logs, or an error when it could not be opened.
func windowLog(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "window.log")
	// ponytail: the size is checked only when a window starts, so one long-running window can pass the cap until its next start.
	if info, err := os.Stat(path); err == nil && info.Size() > maxWindowLogBytes {
		if err := os.Rename(path, path+".1"); err != nil {
			slog.Warn("window log not rolled aside", "err", err)
		}
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
}

// maxWindowLogBytes is how large window.log may be at a window start before it replaces window.log.1.
const maxWindowLogBytes = 10 << 20

// superviseWindow keeps the desktop window running for as long as the daemon does, restarting it when it exits on its own. Input: the context that ends when the daemon stops, the binary to run, and the function that starts it (a parameter so a test can stand in for a real process). Output: none; it returns when the context ends or the restart policy gives up.
func superviseWindow(ctx context.Context, path string, start func(context.Context, string) (*exec.Cmd, error)) {
	// The parent-death signal follows the thread that started the window, so this goroutine keeps its thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	failures := 0
	for {
		began := time.Now()
		cmd, err := start(ctx, path)
		if err != nil {
			slog.Error("could not start the desktop window", "path", path, "error", err)
			return
		}
		slog.Info("desktop window started", "path", path, "pid", cmd.Process.Pid)

		waitErr := cmd.Wait()
		forgetWindowPid(config.DataDir(), cmd.Process.Pid)
		if ctx.Err() != nil {
			slog.Info("desktop window stopped with the daemon")
			return
		}
		ranFor := time.Since(began)
		// A window that stayed up and then died is a fresh problem, not one more in a run of them, so the count starts again.
		if ranFor >= windowHealthy {
			failures = 0
		}
		failures++

		wait, giveUp := shouldRestartWindow(failures, ranFor, waitErr == nil)
		if giveUp {
			slog.Info("the desktop window closed itself, leaving it stopped", "path", path, "ran_for", ranFor.Round(time.Millisecond))
			return
		}
		// "exit status 1" on its own says nothing, and this fired 28 times in a week. What the window actually printed is in window.log, and in every one of those cases it was the same Rust panic: tao could not initialise GTK because the process had no X11 authorisation. The reason travels with the restart line now, so the next person reading june.log does not have to know window.log exists.
		slog.Warn("the desktop window exited, starting it again", "ran_for", ranFor.Round(time.Millisecond), "wait", wait, "failures", failures, "error", waitErr, "said", lastWindowWords(config.DataDir()))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
}

// forgetWindowPid removes window.pid, which the desktop's shortcut signals, once the window it names has ended however it ended. Input: June's data directory and the ended window's process id. A file that names another window is left.
func forgetWindowPid(dir string, pid int) {
	path := filepath.Join(dir, "window.pid")
	if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) == strconv.Itoa(pid) {
		_ = os.Remove(path)
	}
}

// windowRetryMin is the pause before the first restart after a crash, short enough that a one-off crash is invisible to the user.
const windowRetryMin = time.Second

// windowRetryMax is the longest pause between restart attempts. A window that cannot start yet may start later, after a rebuild or once a library it needs arrives, so trying for ever at one attempt a minute costs nothing and is better than a window that is silently gone until the daemon is restarted.
const windowRetryMax = time.Minute

// shouldRestartWindow decides what to do after the desktop window has exited on its own.
// Input: failures is how many times in a row it has exited without first staying up for windowHealthy; ranFor is how long it lasted this time; cleanExit is true when it finished with no error, which is what quitting from the tray does.
// Output: wait is how long to pause before starting it again; giveUp is true to stop trying altogether.
func shouldRestartWindow(failures int, ranFor time.Duration, cleanExit bool) (wait time.Duration, giveUp bool) {
	// Quitting from the tray is the user closing the window on purpose, and starting it again would make that menu item do nothing.
	if cleanExit {
		return 0, true
	}
	// A crash is never given up on, because the tray icon and the ring overlay go with the window and the only sign of their absence is a log line nobody reads. The pause doubles so a window failing at once does not spin, and stops at a minute so a window that recovers is picked up soon after.
	wait = windowRetryMin << (failures - 1)
	if wait > windowRetryMax || wait <= 0 {
		wait = windowRetryMax
	}
	return wait, false
}

// runWindow starts supervising the desktop window unless there is none to run or the user has turned it off. Input: the context that ends when the daemon stops, and whether the user wants a window at all. Output: none; it runs on its own goroutine and logs why it did nothing when it does nothing.
func runWindow(ctx context.Context, want bool) {
	if !want {
		slog.Info("the desktop window is turned off in the config, running the daemon alone")
		return
	}
	path, _, err := windowBinary()
	if err != nil {
		slog.Info("no desktop window to run, running the daemon alone", "hint", "build it in app/ or point JUNE_WINDOW at it")
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	windowStop = func() {
		cancel()
		// The window is asked to close and killed after windowStopGrace (see startWindow), so this only runs out when even the kill did not end it.
		select {
		case <-done:
		case <-time.After(windowStopGrace + 2*time.Second):
			slog.Warn("the desktop window did not stop in time, leaving it")
		}
	}
	go func() {
		defer close(done)
		superviseWindow(ctx, path, startWindow)
	}()
}

// windowStop ends the supervised window and waits for it to exit; nil while there is no window, and again once it has been stopped.
// It needs no lock: every runDaemonSupervisor sets it through startDaemonServices, which calls runWindow before returning, and reads it through the shutdown that function returns, later on that same goroutine. The tray's own goroutine only signals the quit and never touches it.
var windowStop func()

// stopWindow ends the desktop window and waits for it to exit. Input: none. Output: none; it does nothing when there is no window or it has already been stopped. The daemon's shutdown calls it, first for a quit and after the slow steps for a restart (see startDaemonServices).
// The window does not end with the daemon's context, which a restart cancels at once while the window stays up, and the Quit menu item does not cancel the root one either: only runRoot's deferred cancel does, as the process is already exiting, and the process could be gone before the kill that cancel sets off had run. Nothing else ended the window then, so a Quit left it running, holding the hotkey.
func stopWindow() {
	if windowStop != nil {
		windowStop()
		windowStop = nil
	}
}

// windowLogTail is how much of the end of window.log is read looking for the reason a run died. A panic and its message land well inside this; reading more would pull in the overlay's ordinary event-stream chatter.
const windowLogTail = 4096

// lastWindowWords returns the most useful line the window printed before it exited, for the restart log line. Input: the data directory window.log sits in. Output: the last line that looks like a failure, else the last non-empty line, else "" when the file cannot be read.
func lastWindowWords(dir string) string {
	f, err := os.Open(filepath.Join(dir, "window.log"))
	if err != nil {
		return ""
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return ""
	}
	start := max(size-windowLogTail, 0)
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return ""
	}
	lines := strings.Split(string(buf), "\n")
	last := ""
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		last = line
		// A panic names the cause; the lines after it are the backtrace and say less.
		if strings.Contains(line, "panicked at") || strings.Contains(line, "Failed to initialize") || strings.Contains(line, "Authorization required") {
			return line
		}
	}
	return last
}
