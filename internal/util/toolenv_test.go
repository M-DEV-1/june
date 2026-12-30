package util

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestToolEnvironKeepsOnlyTheToolsOwnSecrets(t *testing.T) {
	plain := []string{"CODEX_HOME=/c", "CLAUDE_CONFIG_DIR=/d", "SSL_CERT_FILE=x", "LC_ALL=C", "XDG_CACHE_HOME=x", "SSH_AUTH_SOCK=x", "MAX_THINKING_TOKENS=1", "XAUTHORITY=x", "HTTPS_PROXY=http://u:p@h", "GPG_TTY=x", "XDG_SESSION_ID=1", "PWD=/w", "OLDPWD=/o", "REPO_URL=https://u@h/r"}
	secrets := []string{"GEMINI_API_KEY=x", "EXA_API_KEY=x", "JUNE_MODEL_SERVER_KEY=x", "GH_TOKEN=x", "DB_PASSWORD=x", "my_secret=x", "GITHUB_PAT=x", "DATABASE_URL=x", "MYSQL_PWD=x", "DB_PASS=x", "SENTRY_DSN=x", "SLACK_WEBHOOK_URL=x", "SESSION_COOKIE=x", "BASIC_AUTH=x", "TWILIO_AUTH=x", "PGPASSWORD=x", "CACHE_URL=redis://u:p@h"}
	// Each tool's sign-in, wherever June got it from.
	own := map[string]string{"claude": "AWS_BEARER_TOKEN_BEDROCK=x", "codex": "OPENAI_API_KEY_2=x", "grok": "XAI_API_KEY=x"}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[model_providers.x]\nenv_key = \"MY_ROUTER_KEY\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all := slices.Concat(plain[1:], secrets, []string{"MY_ROUTER_KEY=x", "OTHER_ROUTER_KEY=x"})
	for _, v := range own {
		all = append(all, v)
	}
	for _, v := range all {
		name, value, _ := strings.Cut(v, "=")
		t.Setenv(name, value)
	}
	for tool, mine := range own {
		got := ToolEnviron("/usr/bin/" + tool)
		for _, v := range all {
			want := slices.Contains(plain, v) || v == mine || tool == "codex" && v == "MY_ROUTER_KEY=x"
			if slices.Contains(got, v) != want {
				t.Errorf("%s: %s passed = %v", tool, v, !want)
			}
		}
	}
}
