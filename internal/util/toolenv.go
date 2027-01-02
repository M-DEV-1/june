package util

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// secretPart matches one part of a variable name, between underscores, that says the variable holds a secret.
var secretPart = regexp.MustCompile(`^(KEY|APIKEY|PASS|PWD|PAT|DSN|WEBHOOK|COOKIE|AUTH|CREDENTIALS|\w*(TOKEN|SECRET|PASSWORD|PASSWD))$`)

// secret reports whether a variable holds a secret, by its name or by a password inside a URL value. A proxy's password is left in, since the tool cannot get out without it.
func secret(name, value string) bool {
	name = strings.ToUpper(name)
	// The working folder and an agent's socket only look like secrets.
	if name == "PWD" || strings.HasSuffix(name, "_SOCK") {
		return false
	}
	if name == "DATABASE_URL" || slices.ContainsFunc(strings.Split(name, "_"), secretPart.MatchString) {
		return true
	}
	u, err := url.Parse(value)
	if err != nil || u.User == nil || strings.HasSuffix(name, "_PROXY") {
		return false
	}
	_, password := u.User.Password()
	return password
}

// signIns are the variable name prefixes each coding tool signs in with.
var signIns = map[string][]string{
	"claude": {"ANTHROPIC_", "CLAUDE_", "AWS_", "AZURE_", "GOOGLE_"},
	"codex":  {"CODEX_", "OPENAI_"},
	"agy":    {"AGY_", "ANTIGRAVITY_", "GEMINI_", "GOOGLE_"},
	"grok":   {"GROK_", "XAI_"},
}

// ToolEnviron is the environment for a coding tool June starts: June's own, less every secret the tool does not sign in with. Input: the tool's command or its path.
func ToolEnviron(tool string) []string {
	tool = strings.TrimSuffix(filepath.Base(tool), filepath.Ext(tool))
	var named []string
	if tool == "codex" {
		named = codexKeyNames(CodexHome())
	}
	return slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, value, _ := strings.Cut(v, "=")
		own := slices.ContainsFunc(signIns[tool], func(p string) bool { return strings.HasPrefix(strings.ToUpper(name), p) }) ||
			slices.ContainsFunc(named, func(n string) bool { return envKey(n) == envKey(name) })
		return !own && secret(name, value)
	})
}
