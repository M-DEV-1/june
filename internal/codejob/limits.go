package codejob

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"june/internal/util"
)

// minVersion is the oldest release of each CLI that the read limits were tested on.
var minVersion = map[string]string{"claude": "2.1.358", "codex": "0.166.0"}

var (
	versionNumber = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)
	sandboxMode   = regexp.MustCompile(`(?m)^\s*sandbox_mode\s*=`)
)

// checkLimits fails when the CLI is too old for the read limits, or when a system-wide codex setting would switch them off.
func checkLimits(cli string) error {
	cmd := exec.Command(cli, "--version")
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
		for _, f := range []string{"/etc/codex/config.toml", "/etc/codex/managed_config.toml"} {
			if b, _ := os.ReadFile(f); sandboxMode.Match(b) {
				return fmt.Errorf("%s sets sandbox_mode, which switches off the limit on what a job can read", f)
			}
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
	config, _ := os.ReadFile(cmp.Or(os.Getenv("CODEX_HOME"), os.ExpandEnv("$HOME/.codex")) + "/config.toml")
	// Settings below the first table belong to that table.
	top, _, _ := strings.Cut("\n"+string(config), "\n[")
	for _, line := range strings.Split(top, "\n") {
		if key, _, _ := strings.Cut(line, "="); slices.Contains([]string{"model", "model_reasoning_effort"}, strings.TrimSpace(key)) {
			args = append(args, "-c", strings.TrimSpace(line))
		}
	}
	return args
}
