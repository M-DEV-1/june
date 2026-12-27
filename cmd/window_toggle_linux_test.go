package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The shortcut's script, as the installer writes it, signals June's window and no other program that has got its number, also one that names june-window in what it was started with.
func TestToggleSignalsOnlyJunesWindow(t *testing.T) {
	installer, err := os.ReadFile("../packaging/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, script, _ := strings.Cut(string(installer), "june-window-toggle\" <<'EOF'\n")
	script, _, found := strings.Cut(script, "\nEOF\n")
	if !found {
		t.Fatal("the installer writes no june-window-toggle")
	}
	shell, err := os.ReadFile("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "june-window")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, signalled := range map[string]bool{"june-window": true, "other": false} {
		program := filepath.Join(dir, name)
		if err := os.WriteFile(program, shell, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(program, "-c", "read line; exit 0", "june-window")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "window.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
			t.Fatal(err)
		}
		toggle := exec.Command("/bin/sh", "-c", script)
		toggle.Env = append(os.Environ(), "JUNE_DATA_DIR="+dir)
		if err := toggle.Run(); err != nil {
			t.Fatal(err)
		}
		stdin.Close()
		_ = cmd.Wait()
		if got := cmd.ProcessState.Sys().(syscall.WaitStatus).Signaled(); got != signalled {
			t.Errorf("%s: signalled = %v, want %v", name, got, signalled)
		}
	}
}
