//go:build !windows

package codejob

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadableOpensToolsButNoLogins(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(p string) string { return filepath.Join(home, p) }
	files := []string{".local/go/bin/go", ".cargo/bin/rustup", "code/other/.git/HEAD", "code/other/bin/tool", "code/other/secret", "Desktop/script", ".config/plugin/bin/run", "go/pkg/mod/m"}
	for _, p := range private {
		files = append(files, p+"/login")
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(at(f)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at(f), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{".local/bin/go": ".local/go/bin/go", ".local/bin/tool": "code/other/bin/tool", ".local/bin/script": "Desktop/script", ".local/bin/run": ".config/plugin/bin/run", ".local/bin/key": ".ssh", ".cargo/bin/cargo": ".cargo/bin/rustup"} {
		os.MkdirAll(filepath.Dir(at(link)), 0o700)
		if err := os.Symlink(at(target), at(link)); err != nil {
			t.Fatal(err)
		}
	}
	// PATH also names places that must be refused outright.
	path := ""
	for _, p := range []string{".local/bin", ".cargo/bin", ".local", ".local/share", ".claude", "", "code/other"} {
		path += at(p) + string(os.PathListSeparator)
	}
	got := readable(home, path)
	want := []string{at(".cargo/bin"), at(".cargo/bin/rustup"), at(".local/bin"), at(".local/go"), at("Desktop/script"), at("code/other/bin/tool"), at("go/pkg/mod")}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("readable:\n%v\nwant:\n%v", got, want)
	}
	for _, p := range append(private, "code/other/secret") {
		for _, open := range got {
			if within(at(p), open) {
				t.Errorf("%s is readable through %s", p, open)
			}
		}
	}
}

func TestOldCLIIsRefused(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for version, ok := range map[string]bool{"2.1.357": false, "2.0.999": false, "": false, tools["claude"].min: true, "2.1.1000": true, "3.0.0": true} {
		if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho '"+version+" (Claude Code)'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := checkLimits(t.Context(), "claude"); (err == nil) != ok {
			t.Errorf("version %q: %v", version, err)
		}
	}
}
