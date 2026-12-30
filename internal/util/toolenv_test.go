package util

import (
	"slices"
	"strings"
	"testing"
)

func TestToolEnvironKeepsOnlyTheToolsOwnSecrets(t *testing.T) {
	old := startupEnviron
	defer func() { startupEnviron = old }()
	plain := []string{"CODEX_HOME=/c", "CLAUDE_CONFIG_DIR=/d", "HTTPS_PROXY=x", "SSL_CERT_FILE=x", "LC_ALL=C", "XDG_CACHE_HOME=x", "SSH_AUTH_SOCK=x", "MAX_THINKING_TOKENS=1"}
	secrets := []string{"GEMINI_API_KEY=x", "EXA_API_KEY=x", "JUNE_MODEL_SERVER_KEY=x", "GH_TOKEN=x", "DB_PASSWORD=x", "my_secret=x"}
	own := map[string]string{"claude": "ANTHROPIC_API_KEY=x", "codex": "OPENAI_API_KEY=x", "grok": "XAI_API_KEY=x"}
	startupEnviron = slices.Concat(plain, secrets)
	for _, v := range own {
		startupEnviron = append(startupEnviron, v)
	}
	// June loads these from her env files after she starts.
	loaded := []string{"AWS_SECRET_ACCESS_KEY=x", "CODEX_API_KEY=x", "GROK_TOKEN=x"}
	for _, v := range slices.Concat(startupEnviron, loaded) {
		name, value, _ := strings.Cut(v, "=")
		t.Setenv(name, value)
	}
	for tool, mine := range own {
		got := ToolEnviron("/usr/bin/" + tool)
		for _, v := range plain {
			if !slices.Contains(got, v) {
				t.Errorf("%s lost %s", tool, v)
			}
		}
		for _, v := range slices.Concat(startupEnviron[len(plain):], loaded) {
			if slices.Contains(got, v) != (v == mine) {
				t.Errorf("%s: wrong about %s", tool, v)
			}
		}
	}
}
