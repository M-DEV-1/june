package codejob

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// private lists the places under home that can hold a login or June's own data; a job never reads them, nor a folder that contains one.
var private = []string{".ssh", ".aws", ".config", ".netrc", ".docker", ".claude", ".npmrc", ".codex/auth.json", ".cargo/credentials.toml", ".local/share/june", ".gnupg", ".mozilla", "snap", ".var", "Library/Keychains", "Library/Application Support"}

// caches lists the public package caches and toolchains a build reads.
var caches = []string{"go/pkg/mod", ".rustup/toolchains", ".rustup/settings.toml", ".cargo/registry", ".npm/_cacache", ".local/share/pnpm/store", ".cache/uv", ".codex/packages"}

func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// readable lists what a job may read under home, for both CLIs. Input: the home folder and the PATH value. Output: the PATH folders under home, the installations their links lead to, and the caches, those that exist.
func readable(home, path string) []string {
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	var out []string
	// add opens p unless it lies outside home, overlaps a private place, or is as wide as a dot folder, ~/.local/share or a project checkout.
	add := func(p string) bool {
		p, err := filepath.EvalSymlinks(p)
		if err != nil || p == home || !within(p, home) || p == filepath.Join(home, ".local", "share") || filepath.Dir(p) == home && strings.HasPrefix(filepath.Base(p), ".") {
			return false
		}
		for _, s := range private {
			if s = filepath.Join(home, s); within(p, s) || within(s, p) {
				return false
			}
		}
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return false
		}
		out = append(out, p)
		return true
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) || !add(dir) {
			continue
		}
		links, _ := os.ReadDir(dir)
		for _, l := range links {
			target, err := filepath.EvalSymlinks(filepath.Join(dir, l.Name()))
			if l.Type()&os.ModeSymlink == 0 || err != nil {
				continue
			}
			// A program in a bin folder belongs to the folder above it; any other one to its own folder, if that is deep enough to hold only its installation.
			root := filepath.Dir(target)
			if filepath.Base(root) == "bin" {
				root = filepath.Dir(root)
			} else if rel, _ := filepath.Rel(home, root); strings.Count(rel, string(filepath.Separator)) < 3 {
				root = target
			}
			if !add(root) {
				add(target)
			}
		}
	}
	for _, c := range caches {
		add(filepath.Join(home, c))
	}
	slices.Sort(out)
	return slices.Compact(out)
}
