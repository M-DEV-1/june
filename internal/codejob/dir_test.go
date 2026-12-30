package codejob

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDir(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	repo := func(path ...string) string {
		dir := filepath.Join(append([]string{home}, path...)...)
		if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		return dir
	}
	lamp, one, two := repo("Work", "Lamp"), repo("a", "kite"), repo("b", "kite")
	r := &Runner{dir: filepath.Join(home, "jobs"), Projects: func() []string { return []string{lamp, one, two} }}
	for _, dir := range []string{lamp, "~/Work/Lamp", "~/work/lamp", "work/LAMP", "Work/Lamp", "lamp", "LAMP"} {
		if got, err := r.Dir(t.Context(), dir); err != nil || got != lamp {
			t.Errorf("Dir(%q) = %q, %v", dir, got, err)
		}
	}
	for _, dir := range []string{".", "./", "..", "~", "kite", "nothere", "work", filepath.Join(home, "Work")} {
		got, err := r.Dir(t.Context(), dir)
		if !errors.Is(err, ErrBadRequest) || !strings.Contains(err.Error(), "kite") {
			t.Errorf("Dir(%q) = %q, %v", dir, got, err)
		}
	}
	// The working folder is a repository here, and "." still does not mean it.
	wd, _ := os.Getwd()
	if got, err := r.Dir(t.Context(), "."); err == nil || got == wd {
		t.Errorf(`Dir(".") = %q`, got)
	}
	// June's own copies are never found by name, and a home folder that is a repository does not stand for what is in it.
	repo("jobs", "copy")
	repo()
	for _, dir := range []string{"jobs/copy", "~", "work"} {
		if got, err := r.Dir(t.Context(), dir); err == nil {
			t.Errorf("Dir(%q) = %q", dir, got)
		}
	}
}
