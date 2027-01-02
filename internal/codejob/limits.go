package codejob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"time"

	"june/internal/util"
)

var (
	versionNumber = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)
	sandboxMode   = regexp.MustCompile(`(?m)^\s*sandbox_mode\s*=`)
)

// checkLimits fails when the tool is missing, does not answer, is too old for its limits or fails its own check.
func checkLimits(ctx context.Context, cli string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "--version")
	cmd.WaitDelay = time.Second
	util.HideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("could not run %s --version: %w", cli, err)
	}
	parts := func(v string) (n []int) {
		for _, s := range versionNumber.FindStringSubmatch(v) {
			i, _ := strconv.Atoi(s)
			n = append(n, i)
		}
		if n != nil {
			n = n[1:]
		}
		return n
	}
	if slices.Compare(parts(string(out)), parts(tools[cli].min)) < 0 {
		return fmt.Errorf("this %s is too old to keep a job inside its own copy; update it to %s or later", cli, tools[cli].min)
	}
	if check := tools[cli].check; check != nil {
		return check()
	}
	return nil
}

// ErrNoSandbox means this computer does not let the claude command start the sandbox that keeps a job inside its own copy, so no job can run on it.
var ErrNoSandbox = errors.New("this computer blocks the sandbox a job is kept in")

// claudeCheck starts the sandbox the claude command uses on Linux once with nothing in it, since that command only finds out after a job has begun. Without bwrap on June's path nothing is known, and that command decides for itself. Ubuntu blocks it until an AppArmor profile allows it: https://code.claude.com/docs/en/sandbox-troubleshooting
func claudeCheck() error {
	if runtime.GOOS != "linux" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "bwrap", "--ro-bind", "/", "/", "--unshare-net", "true").CombinedOutput(); err != nil && !errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%w: %w: %s", ErrNoSandbox, err, util.OneLine(string(out)))
	}
	return nil
}

// Ready says why no job can start on a tool now, or nil. Input: a tool from Names, or "" for the owner's usual one.
func (r *Runner) Ready(ctx context.Context, cli string) error {
	if cli == "" {
		cli = r.usual()
	}
	return checkLimits(ctx, cli)
}

// codexCheck refuses administrator settings that switch the read limits off, since those win over the arguments a job is started with.
func codexCheck() error {
	if b, _ := os.ReadFile("/etc/codex/managed_config.toml"); sandboxMode.Match(b) {
		return errors.New("/etc/codex/managed_config.toml sets sandbox_mode, which switches off the limit on what a job can read")
	}
	return nil
}

// claudeSettings is the settings file that limits a claude job's commands and file tools to its copy, its Go build cache and the readable paths.
func claudeSettings(paths []string, clone, cache string, review bool) string {
	// A review's copy is read-only to its commands, since git can be made to write whatever the permission rules say.
	deny := []string{}
	if review {
		deny = []string{clone}
	}
	b, _ := json.Marshal(map[string]any{
		"sandbox": map[string]any{"enabled": true, "failIfUnavailable": true, "autoAllowBashIfSandboxed": !review, "allowUnsandboxedCommands": false,
			"filesystem": map[string]any{"denyRead": []string{"~/"}, "allowRead": append([]string{clone, cache}, paths...), "allowWrite": []string{cache}, "denyWrite": deny}},
		"permissions": map[string]any{"blockReadsOutsideWorkingDirectories": true},
	})
	return string(b)
}

// codexLimits are the arguments that give a codex job its permission profile. The owner's config is left out because a sandbox_mode in it would switch the profile off, so their model and effort are passed on by hand.
func codexLimits(paths []string, cache string, review bool) []string {
	fs := `":minimal"="read",":tmpdir"="write",":slash_tmp"="write",":workspace_roots"={"."="write",".git"="write"}`
	fs += "," + strconv.Quote(cache) + `="write"`
	// A review writes nowhere. Codex has no list of allowed commands, so it can still run programs that only read.
	if review {
		fs = `":minimal"="read",":workspace_roots"={"."="read"}`
	}
	for _, p := range paths {
		fs += "," + strconv.Quote(p) + `="read"`
	}
	args := []string{"--ignore-user-config", "--ignore-rules", "--strict-config", "-c", `default_permissions="june"`, "-c", "permissions.june={filesystem={" + fs + "},network={enabled=false}}", "-c", `approval_policy="never"`}
	for _, key := range []string{"model", "model_reasoning_effort"} {
		if value := util.CodexSetting(util.CodexHome(), key); value != "" {
			args = append(args, "-c", key+"="+strconv.Quote(value))
		}
	}
	return args
}
