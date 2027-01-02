package work

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"june/internal/util"
)

// claudeReader returns the reader of Claude Code's sessions, whose folder is projects.
func claudeReader(projects string) reader {
	claudeDir := filepath.Dir(projects)
	config := claudeDir + ".json"
	if os.Getenv("CLAUDE_CONFIG_DIR") != "" {
		config = filepath.Join(claudeDir, ".claude.json")
	}
	return reader{"claude", filepath.Join(projects, "*", "*.jsonl"), "--resume", addClaude, filepath.Join(claudeDir, "sessions"), claudeContinue, claudeTrusts(config), claudeRule}
}

// claudeContinue returns the arguments that continue a Claude Code session without a terminal, with the rules in allow added for that one turn. The session gets the owner's own settings, except that skipping every permission check is off, and what would need their yes is refused and listed in the result it prints.
func claudeContinue(allow []string) []string {
	permissions := map[string]any{"disableBypassPermissionsMode": "disable"}
	if len(allow) > 0 {
		permissions["allow"] = allow
	}
	settings, _ := json.Marshal(map[string]any{"permissions": permissions})
	return []string{"-p", "--output-format", "json", "--settings", string(settings), "--resume"}
}

// claudeTrusts returns whether the owner has accepted a folder in Claude Code, which keeps that in config by folder. As there, a folder counts with the ones above it up to its repository's top, and a worktree with its repository.
func claudeTrusts(config string) func(dir string) bool {
	return func(dir string) bool {
		var kept struct {
			Projects map[string]struct {
				Accepted bool `json:"hasTrustDialogAccepted"`
			}
		}
		b, _ := os.ReadFile(config)
		_ = json.Unmarshal(b, &kept)
		dir, err := filepath.EvalSymlinks(dir)
		for err == nil && !kept.Projects[dir].Accepted {
			if info, statErr := os.Stat(filepath.Join(dir, ".git")); statErr == nil {
				repo := worktreeOf(dir)
				return !info.IsDir() && repo != "" && kept.Projects[repo].Accepted
			}
			if dir == filepath.Dir(dir) {
				return false
			}
			dir = filepath.Dir(dir)
		}
		return err == nil
	}
}

// worktreeOf returns the repository dir is a git worktree of, or "" unless that repository names dir as its worktree too.
func worktreeOf(dir string) string {
	own, _ := os.ReadFile(filepath.Join(dir, ".git"))
	at := strings.TrimSpace(strings.TrimPrefix(string(own), "gitdir: "))
	back, _ := os.ReadFile(filepath.Join(at, "gitdir"))
	repo, inRepo := strings.CutSuffix(filepath.Dir(at), filepath.Join("/", ".git", "worktrees"))
	if !inRepo || strings.TrimSpace(string(back)) != filepath.Join(dir, ".git") {
		return ""
	}
	return repo
}

// ownersEnv is the environment June was started with, without a pane's names and without what would make Claude Code use another account or endpoint, or take itself for a part of another session. The folder of its settings stays, since June reads the sessions there.
func ownersEnv() []string {
	return slices.DeleteFunc(noPane(util.StartupEnviron()), func(v string) bool {
		return strings.HasPrefix(v, "ANTHROPIC_") || strings.HasPrefix(v, "CLAUDE") && !strings.HasPrefix(v, "CLAUDE_CONFIG_DIR=")
	})
}

// denial is one thing a tool wanted to do that needs the owner's yes, as Claude Code lists it. Its description is left out, since the model writes it and the owner must see what they allow.
type denial struct {
	Tool  string `json:"tool_name"`
	Input struct {
		Command string `json:"command"`
		File    string `json:"file_path"`
		URL     string `json:"url"`
		Unboxed bool   `json:"dangerouslyDisableSandbox"`
	} `json:"tool_input"`
}

// says is the denial in the tool's own words: the command, or the tool with its file or address.
func (d denial) says() string {
	return cmp.Or(d.Input.Command, strings.TrimSpace(d.Tool+" "+cmp.Or(d.Input.File, d.Input.URL)))
}

// claudeRule returns the Claude Code rule that allows what was refused and nothing else, or "" when there is none. In a rule a * stands for any text, an address can only be allowed with its whole site and a file for any change to it, and what a card cannot show whole and as it is cannot be allowed.
func claudeRule(d denial) string {
	what := d.Input.Command
	// Letters of other scripts can look like these or turn the line around.
	unseen := func(r rune) bool { return r != '\n' && (r < ' ' || r > '~') }
	if d.Tool != "Bash" || d.Input.Unboxed || what == "" || what != strings.TrimSpace(what) || len([]rune(what)) > allowRunes || strings.Count(what, "\n") >= allowLines || strings.Contains(what, "  ") || strings.Contains(what, " \n") || strings.Contains(what, "*") || strings.ContainsFunc(what, unseen) {
		return ""
	}
	return "Bash(" + strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(what) + ")"
}

// addClaude reads one record of Claude Code's.
func addClaude(s *session, line []byte) {
	var r record
	// A field of an unexpected shape is skipped and the rest of the record is still used.
	_ = json.Unmarshal(line, &r)
	if s.Entry == "" {
		s.Entry = r.Entrypoint
	}
	if r.Cwd != "" {
		s.Dir = r.Cwd
	}
	if r.GitBranch != "" {
		s.Branch = r.GitBranch
	}
	if r.Sidechain {
		return
	}
	// Only turns count as activity, since closing a session also writes records.
	if (r.Type == "user" || r.Type == "assistant") && r.Timestamp.After(s.Last) {
		s.Last = r.Timestamp
	}
	switch r.Type {
	case "ai-title":
		s.AITitle = r.AITitle
	case "custom-title":
		s.Custom = r.Custom
	case "pr-link":
		s.PR = r.PRURL
	case "system":
		if r.Subtype == "turn_duration" {
			s.Open = false
		}
	case "assistant":
		switch r.Message.StopReason {
		case "end_turn", "stop_sequence", "max_tokens", "refusal":
			s.Open = false
		default:
			s.Open = true
		}
		if t := text(r.Message.Content); t != "" {
			// Reply is everything said in this turn, since what a closing question refers to is often in an earlier message of the turn.
			s.Question, s.Reply = question(t), util.LastRunes(strings.TrimSpace(s.Reply+"\n\n"+t), replyRunes)
		}
	case "user":
		if r.IsMeta {
			return
		}
		t := text(r.Message.Content)
		for _, local := range []string{"<command-name>", "<local-command", "<bash-"} {
			if strings.HasPrefix(t, local) {
				return
			}
		}
		if strings.HasPrefix(t, "[Request interrupted") {
			s.Open, s.Question = false, ""
			return
		}
		s.Open = true
		// Words from anyone begin a turn, and the reply is that turn's alone. A tool's result has none.
		if t != "" {
			s.turn(r.Origin.Kind == "human")
			s.Question, s.Reply = "", ""
		}
		if r.Origin.Kind == "human" {
			s.Human, s.Asked = true, tail(t)
			if s.Prompt == "" {
				s.Prompt = util.Runes(strings.Join(strings.Fields(t), " "), titleRunes)
			}
		}
	}
}

// took reports whether the session file at path holds the owner's words as a turn added after June last read it.
func took(path string, was session, words string) (found bool) {
	info, err := os.Stat(path)
	if err != nil || info.Size() < was.Offset {
		return false
	}
	_, _ = read(path, info.Size(), was, func(_ *session, line []byte) {
		var r record
		_ = json.Unmarshal(line, &r)
		found = found || r.Type == "user" && !r.IsMeta && !r.Sidechain && strings.TrimSpace(text(r.Message.Content)) == words
	})
	return found
}
