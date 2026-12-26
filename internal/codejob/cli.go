package codejob

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"june/internal/util"
)

const (
	brief = "You work in a private clone of the repository on your own branch. Read and follow the CLAUDE.md or AGENTS.md at its top, if there is one. Edit, test and commit there only, and commit your work before you finish. You cannot push, send, delete anything outside the clone, or pay for anything. If the work needs one of those, or you need a decision, reply with status \"question\" and the question as text. Otherwise reply with status \"done\" and a short account of what you did."
	// schema is the shape of both CLIs' final reply.
	schema = `{"type":"object","properties":{"status":{"type":"string","enum":["done","question"]},"text":{"type":"string"}},"required":["status","text"],"additionalProperties":false}`
)

// result is what one run ended with: status "done", "question", or "" when it gave neither.
type result struct {
	Status string `json:"status"`
	Text   string `json:"text"`
}

// run is what a tool's arguments are built from: the job's folder, its copy, its build cache, what it may read under home, June's instructions with the owner's rules for that tool, the session to resume or "", and what to say.
type run struct {
	dir, clone, cache, brief, session, prompt string
	paths                                     []string
}

// tool is everything June knows about one coding tool. Its args must keep it inside its copy.
type tool struct {
	// min is the oldest version its limits were tested on.
	min string
	// args starts a session, or resumes r.session when that is set, and names the side files to write into the job's folder first.
	args func(r run) (args []string, files map[string]string)
	// result reads the file the tool leaves its result in, and check refuses a machine whose settings switch its limits off. Both may be nil.
	result func(dir string) result
	check  func() error
	// rules is the owner's personal instructions under home, or "" when the tool reads them by itself.
	rules string
}

// tools is every coding tool a job can run on, by its command.
var tools = map[string]tool{
	"claude": {min: "2.1.358", args: claudeArgs, rules: ".claude/CLAUDE.md"},
	"codex":  {min: "0.166.0", args: codexArgs, result: codexResult, check: codexCheck},
}

// Names lists the coding tools June knows, in alphabetical order.
func Names() []string { return slices.Sorted(maps.Keys(tools)) }

// Installed lists the coding tools found on PATH.
func Installed() []string {
	return slices.DeleteFunc(Names(), func(name string) bool { _, err := exec.LookPath(name); return err != nil })
}

// command builds the tool's command for the job's next run, not yet started.
func command(dir string, j *CodeJob) (*exec.Cmd, error) {
	t, ok := tools[j.CLI]
	if !ok {
		return nil, fmt.Errorf("June no longer knows the coding tool %q", j.CLI)
	}
	if err := restoreGit(j.Copy); err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	// The job builds into a cache of its own, so it cannot change the owner's and does not read what they built.
	r := run{dir: dir, clone: j.Copy, cache: filepath.Join(dir, "gocache"), brief: brief, session: j.SessionID, prompt: j.Next, paths: readable(home, os.Getenv("PATH"))}
	if err := os.MkdirAll(r.cache, 0o700); err != nil {
		return nil, err
	}
	if t.rules != "" {
		personal, _ := os.ReadFile(filepath.Join(home, t.rules))
		r.brief += "\n\n" + string(personal)
	}
	args, files := t.args(r)
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(j.CLI, args...)
	cmd.Dir = j.Copy
	// The owner's global git config is out of the job's reach, so git is told not to look for it.
	cmd.Env = append(os.Environ(), jobEnv+"="+dir, "GIT_CONFIG_GLOBAL="+os.DevNull, "GOCACHE="+r.cache)
	util.OwnProcessGroup(cmd)
	return cmd, util.CheckCommandLine(cmd)
}

func claudeArgs(r run) ([]string, map[string]string) {
	args := []string{"-p"}
	if r.session != "" {
		args = append(args, "--resume", r.session)
	}
	return append(args, "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits", "--permission-prompts", "none", "--strict-mcp-config", "--setting-sources=",
		"--disallowedTools", "WebFetch", "WebSearch", "--settings", filepath.Join(r.dir, "settings.json"), "--json-schema", schema,
		"--append-system-prompt-file", filepath.Join(r.dir, "brief.txt"), "--", r.prompt), map[string]string{"settings.json": claudeSettings(r.paths, r.clone, r.cache), "brief.txt": r.brief}
}

func codexArgs(r run) ([]string, map[string]string) {
	last := filepath.Join(r.dir, "last.json")
	os.Remove(last)
	args, say := []string{"exec"}, []string{"--", r.brief + "\n\nGoal: " + r.prompt}
	if r.session != "" {
		args, say = append(args, "resume"), []string{"--", r.session, r.prompt}
	}
	args = append(append(args, "--json"), codexLimits(r.paths, r.cache)...)
	return append(append(args, "--output-schema", filepath.Join(r.dir, "schema.json"), "-o", last), say...), map[string]string{"schema.json": schema}
}

// follow reads the JSON lines of claude or codex to the end, reporting the session id and a progress line as they appear. Output: claude's final result; codex's is read from its file.
func follow(out io.Reader, progress func(session, line string)) result {
	var res result
	in := bufio.NewReader(out)
	for {
		raw, err := in.ReadBytes('\n')
		var ev struct {
			Type      string `json:"type"`
			SessionID string `json:"session_id"`
			ThreadID  string `json:"thread_id"`
			Result    string `json:"result"`
			Output    result `json:"structured_output"`
			Message   struct {
				Content []struct {
					Type  string `json:"type"`
					Text  string `json:"text"`
					Name  string `json:"name"`
					Input struct {
						Command string `json:"command"`
						Path    string `json:"file_path"`
					} `json:"input"`
				} `json:"content"`
			} `json:"message"`
			Item struct {
				Text    string `json:"text"`
				Command string `json:"command"`
			} `json:"item"`
		}
		if json.Unmarshal(raw, &ev) == nil {
			line := ev.Item.Command + ev.Item.Text
			if ev.Type == "assistant" {
				for _, c := range ev.Message.Content {
					line = strings.TrimSpace(c.Text)
					if c.Type == "tool_use" {
						line = c.Name + " " + c.Input.Command + c.Input.Path
					}
				}
			}
			if ev.Type == "result" {
				if res = ev.Output; res.Status == "" {
					res.Text = ev.Result
				}
			}
			session := ev.ThreadID
			if ev.Type == "system" {
				session = ev.SessionID
			}
			progress(session, util.UTF8Bytes(line, 200))
		}
		if err != nil {
			return res
		}
	}
}

// codexResult reads the last message codex wrote for this run.
func codexResult(dir string) result {
	var res result
	b, err := os.ReadFile(filepath.Join(dir, "last.json"))
	if err == nil && json.Unmarshal(b, &res) != nil {
		res.Text = string(b)
	}
	return res
}
