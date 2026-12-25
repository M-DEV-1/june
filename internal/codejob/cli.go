package codejob

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

// command writes the job's side files and builds the CLI command for its next run, not yet started.
func command(dir string, j *CodeJob) (*exec.Cmd, error) {
	if err := checkLimits(j.CLI); err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	paths := readable(home, os.Getenv("PATH"))
	// The job builds into a cache of its own, so it cannot change the owner's and does not read what they built.
	cache := filepath.Join(dir, "gocache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return nil, err
	}
	// Leaving the owner's settings out also leaves out their personal instructions, so those go in with the brief.
	personal, _ := os.ReadFile(filepath.Join(home, ".claude", "CLAUDE.md"))
	rules := "\n\n" + string(personal)
	for name, body := range map[string]string{"settings.json": claudeSettings(paths, j.Copy, cache), "brief.txt": brief + rules, "schema.json": schema} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			return nil, err
		}
	}
	var args []string
	if j.CLI == "codex" {
		os.Remove(filepath.Join(dir, "last.json"))
		args = []string{"exec"}
		prompt := j.Next
		if j.SessionID != "" {
			args = append(args, "resume")
		} else {
			prompt = brief + "\n\nGoal: " + j.Next
		}
		args = append(append(args, "--json"), codexLimits(paths, cache)...)
		args = append(args, "--output-schema", filepath.Join(dir, "schema.json"), "-o", filepath.Join(dir, "last.json"))
		if j.SessionID != "" {
			args = append(args, "--", j.SessionID, prompt)
		} else {
			args = append(args, "--", prompt)
		}
	} else {
		session := []string{"--resume", j.SessionID}
		if j.SessionID == "" {
			session = []string{"--session-id", newUUID()}
		}
		args = append([]string{"-p"}, session...)
		args = append(args, "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits", "--permission-prompts", "none", "--strict-mcp-config", "--setting-sources=",
			"--disallowedTools", "WebFetch", "WebSearch", "--settings", filepath.Join(dir, "settings.json"), "--json-schema", schema,
			"--append-system-prompt-file", filepath.Join(dir, "brief.txt"), "--", j.Next)
	}
	cmd := exec.Command(j.CLI, args...)
	cmd.Dir = j.Copy
	// The owner's global git config is out of the job's reach, so git is told not to look for it.
	cmd.Env = append(os.Environ(), jobEnv+"="+dir, "GIT_CONFIG_GLOBAL="+os.DevNull, "GOCACHE="+cache)
	util.OwnProcessGroup(cmd)
	return cmd, util.CheckCommandLine(cmd)
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// follow reads a CLI's JSON lines to the end, reporting the session id and a progress line as they appear. Output: claude's final result; codex's is read from its file.
func follow(out io.Reader, cli string, progress func(session, line string)) result {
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
			if cli == "claude" && ev.Type == "system" {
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
