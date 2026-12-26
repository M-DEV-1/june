package codejob

import (
	"slices"
	"strings"
	"testing"
)

// What a review may do rests on these arguments and settings; that claude and codex hold to them was tried with the real tools.
func TestAReviewIsGivenOnlyWhatReads(t *testing.T) {
	args, files := claudeArgs(run{dir: "d", clone: "c", cache: "g", review: true, prompt: "look"})
	after := func(flag string) string { return args[slices.Index(args, flag)+1] }
	if after("--permission-mode") != "default" || after("--permission-prompts") != "none" || after("--tools") != "Read,Grep,Glob,Bash" ||
		after("--allowedTools") != "Read,Grep,Glob,Bash(git diff:*),Bash(git log:*),Bash(git show:*)" || !slices.Contains(args, "Bash(*--output*)") || !slices.Contains(args, "--setting-sources=") {
		t.Errorf("claude arguments %q", args)
	}
	for _, want := range []string{`"blockReadsOutsideWorkingDirectories":true`, `"autoAllowBashIfSandboxed":false`, `"allowUnsandboxedCommands":false`, `"denyRead":["~/"]`} {
		if !strings.Contains(files["settings.json"], want) {
			t.Errorf("claude settings lack %s: %s", want, files["settings.json"])
		}
	}
	codex := strings.Join(codexLimits(nil, "g", true), " ")
	if !strings.Contains(codex, `":workspace_roots"={"."="read"}`) || strings.Contains(codex, `="write"`) || !strings.Contains(codex, "network={enabled=false}") {
		t.Errorf("codex limits %s", codex)
	}
}
