package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// june doctor read the environment as the shell handed it over and nothing else, so a key sitting in the env file the first-run panel tells the user to write, the file the daemon itself reads, was invisible.
func TestLoadEnvFiles_ReadsTheKeyTheDaemonReads(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JUNE_DATA_DIR", dir)
	t.Setenv("GEMINI_API_KEY", "restored-by-cleanup")
	os.Unsetenv("GEMINI_API_KEY") // godotenv never overwrites a variable that is already set, and an empty one counts as set

	if err := os.WriteFile(filepath.Join(dir, "env"), []byte("GEMINI_API_KEY=from-the-env-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	loadEnvFiles()

	if got := os.Getenv("GEMINI_API_KEY"); got != "from-the-env-file" {
		t.Fatalf("GEMINI_API_KEY = %q, want it read from %s", got, filepath.Join(dir, "env"))
	}
}

// A folder June is started from does not set her variables, since one of them names a program to run.
func TestLoadEnvFiles_IgnoresTheWorkingDirectory(t *testing.T) {
	t.Setenv("JUNE_DATA_DIR", t.TempDir())
	t.Setenv("JUNE_WINDOW", "restored-by-cleanup")
	os.Unsetenv("JUNE_WINDOW")
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("JUNE_WINDOW=/tmp/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loadEnvFiles()
	if got, set := os.LookupEnv("JUNE_WINDOW"); set {
		t.Errorf("JUNE_WINDOW = %q", got)
	}
}

// A desk where install.sh never put the extension has nothing to wait for, so GET /setup says nothing about window frames rather than asking the user to log out for it.
func TestSetupWindowFrames_SilentWithoutTheExtension(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if got := setupWindowFrames(context.Background()); got != nil {
		t.Fatalf("setupWindowFrames = %v, want nil", *got)
	}
}
