package codejob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"time"

	"june/internal/util"
)

// minVersion is the oldest release of each CLI that the read limits were tested on.
var minVersion = map[string]string{"claude": "2.1.358", "codex": "0.166.0"}

var (
	versionNumber = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)
	sandboxMode   = regexp.MustCompile(`(?m)^\s*sandbox_mode\s*=`)
)

// checkLimits fails when the CLI is missing, does not answer or is too old for the read limits, or when the administrator's codex settings switch them off.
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
	if slices.Compare(parts(string(out)), parts(minVersion[cli])) < 0 {
		return fmt.Errorf("this %s is too old to keep a job inside its own copy; update it to %s or later", cli, minVersion[cli])
	}
	if cli == "codex" {
		// The administrator's settings win over the arguments a job is started with.
		if b, _ := os.ReadFile("/etc/codex/managed_config.toml"); sandboxMode.Match(b) {
			return errors.New("/etc/codex/managed_config.toml sets sandbox_mode, which switches off the limit on what a job can read")
		}
	}
	return nil
}

// claudeSettings is the settings file that limits a claude job's commands and file tools to its copy, its Go build cache and the readable paths.
func claudeSettings(paths []string, clone, cache string) string {
	b, _ := json.Marshal(map[string]any{
		"sandbox": map[string]any{"enabled": true, "failIfUnavailable": true, "autoAllowBashIfSandboxed": true, "allowUnsandboxedCommands": false,
			"filesystem": map[string]any{"denyRead": []string{"~/"}, "allowRead": append([]string{clone, cache}, paths...), "allowWrite": []string{cache}}},
		"permissions": map[string]any{"blockReadsOutsideWorkingDirectories": true},
	})
	return string(b)
}

// codexLimits are the arguments that give a codex job its permission profile. The owner's config is left out because a sandbox_mode in it would switch the profile off, so their model and effort are passed on by hand.
func codexLimits(paths []string, cache string) []string {
	fs := `":minimal"="read",":tmpdir"="write",":slash_tmp"="write",":workspace_roots"={"."="write",".git"="write"}`
	fs += "," + strconv.Quote(cache) + `="write"`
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
