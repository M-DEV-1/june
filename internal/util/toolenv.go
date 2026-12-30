package util

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// secretName matches the name of a variable that holds a key, token or password.
var secretName = regexp.MustCompile(`(?i)(KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIALS)(_ID)?$`)

// signIns are the variable name prefixes each coding tool signs in with.
var signIns = map[string][]string{
	"claude": {"ANTHROPIC_", "CLAUDE_", "AWS_", "AZURE_", "GOOGLE_"},
	"codex":  {"CODEX_", "OPENAI_"},
	"agy":    {"AGY_", "ANTIGRAVITY_", "GEMINI_", "GOOGLE_"},
	"grok":   {"GROK_", "XAI_"},
}

// ToolEnviron is the environment for a coding tool June starts: June's own, less every secret but the ones the tool signs in with and June was started with, so a key from June's env files is never passed on. Input: the tool's command or its path.
func ToolEnviron(tool string) []string {
	own := signIns[strings.TrimSuffix(filepath.Base(tool), filepath.Ext(tool))]
	started := StartupEnvVars()
	return slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		if !secretName.MatchString(name) {
			return false
		}
		_, was := LookupEnvVar(started, name)
		return !was || !slices.ContainsFunc(own, func(p string) bool { return strings.HasPrefix(strings.ToUpper(name), p) })
	})
}
