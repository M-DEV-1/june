package util

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// CodexHome is the folder Codex keeps its settings and login in.
func CodexHome() string {
	home, _ := os.UserHomeDir()
	return cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
}

// CodexSetting reads a text setting from the top of the config.toml in dir. Output: its value, or "" when it is not set there.
func CodexSetting(dir, key string) string {
	raw, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
	// Settings below the first table belong to that table, such as a profile the owner is not on.
	top, _, _ := strings.Cut("\n"+string(raw), "\n[")
	m := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(key) + `\s*=\s*["']([^"']+)["']`).FindStringSubmatch(top)
	if m == nil {
		return ""
	}
	return m[1]
}
