package work

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"june/internal/util"
)

const (
	classifyBytes = 64 << 10
	askTailRunes  = 300
	titleRunes    = 80
)

// session is what is known about one session file after reading it up to Offset.
type session struct {
	Offset   int64  `json:"offset"`
	Entry    string `json:"entry,omitempty"`
	Human    bool   `json:"human,omitempty"`
	Open     bool   `json:"open,omitempty"`
	Question string `json:"question,omitempty"`
	// Asked and Reply are the end of the owner's last message and of the last reply to it.
	Asked   string    `json:"asked,omitempty"`
	Reply   string    `json:"reply,omitempty"`
	Custom  string    `json:"custom,omitempty"`
	AITitle string    `json:"ai_title,omitempty"`
	Prompt  string    `json:"prompt,omitempty"`
	Dir     string    `json:"dir,omitempty"`
	Branch  string    `json:"branch,omitempty"`
	PR      string    `json:"pr,omitempty"`
	Last    time.Time `json:"last"`
}

type record struct {
	Type       string    `json:"type"`
	Subtype    string    `json:"subtype"`
	Entrypoint string    `json:"entrypoint"`
	Timestamp  time.Time `json:"timestamp"`
	Cwd        string    `json:"cwd"`
	GitBranch  string    `json:"gitBranch"`
	IsMeta     bool      `json:"isMeta"`
	Sidechain  bool      `json:"isSidechain"`
	AITitle    string    `json:"aiTitle"`
	Custom     string    `json:"customTitle"`
	PRURL      string    `json:"prUrl"`
	Origin     struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message struct {
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

// headless reports a session that a program started, which is never shown.
func (s *session) headless() bool {
	return strings.HasPrefix(s.Entry, "sdk") || s.Entry == "exec" || strings.HasPrefix(s.Entry, "{")
}

// reader finds one tool's session files and reads them: the tool's command, a glob for the files, whose names end in the session's id, the arguments that reopen one, and what a line adds to a session.
type reader struct {
	tool, glob, resume string
	add                func(s *session, line []byte)
	// live is the folder where the tool keeps one file for each session that is running, or "" when it keeps none.
	live string
	// goOn returns the arguments that continue a session, whose id follows them, without a terminal and with the words read from stdin, with the rules in allow for that turn alone. It is nil when June does not continue this tool's sessions.
	goOn func(allow []string) []string
	// trusts reports whether the owner has accepted a folder in the tool, for a tool with goOn.
	trusts func(dir string) bool
	// rule returns the tool's rule that allows one refused thing and nothing else, or "", for a tool with goOn.
	rule func(denial) string
}

func (s *session) title() string {
	for _, t := range []string{s.Custom, s.AITitle} {
		if t != "" {
			return t
		}
	}
	return s.Prompt
}

// text returns a message's text, whether its content is a string or a list of blocks.
func text(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []struct{ Type, Text string }
	_ = json.Unmarshal(content, &blocks)
	var out []string
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, b.Text)
		}
	}
	return strings.Join(out, "\n")
}

// question returns the last sentence ending in "?" within the end of a reply, or "" when there is none.
func question(reply string) string {
	r := []rune(strings.TrimSpace(reply))
	r = r[max(0, len(r)-askTailRunes):]
	for i := len(r) - 1; i >= 0; i-- {
		if r[i] != '?' || (i+1 < len(r) && !unicode.IsSpace(r[i+1])) {
			continue
		}
		start := i
		for start > 0 && r[start-1] != '\n' && !(unicode.IsSpace(r[start-1]) && start > 1 && strings.ContainsRune(".!?", r[start-2])) {
			start--
		}
		return strings.TrimSpace(string(r[start : i+1]))
	}
	return ""
}

// saidRunes is how much of a message's end is kept for June to say what a session is about, about 450 tokens.
const saidRunes = 1800

// tail returns the end of a message with its lines kept, at most saidRunes long.
func tail(t string) string {
	r := []rune(strings.TrimSpace(t))
	return strings.TrimSpace(string(r[max(0, len(r)-saidRunes):]))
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
			s.Question, s.Reply = question(t), tail(t)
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
		if r.Origin.Kind == "human" {
			s.Human, s.Question, s.Asked, s.Reply = true, "", tail(t), ""
			if s.Prompt == "" {
				s.Prompt = util.Runes(strings.Join(strings.Fields(t), " "), titleRunes)
			}
		}
	}
}

// addCodex reads one record of Codex's. A session that a program or another agent started has a source of "exec" or an object.
func addCodex(s *session, line []byte) {
	var r struct {
		Type      string
		Timestamp time.Time
		Payload   struct {
			Type, Cwd string
			Source    json.RawMessage
			Git       struct{ Branch string }
			Last      string `json:"last_agent_message"`
			Item      struct {
				Type    string
				Content []struct{ Text string }
			}
		}
	}
	_ = json.Unmarshal(line, &r)
	p := r.Payload
	switch {
	case r.Type == "session_meta" && s.Entry == "":
		s.Entry, s.Dir, s.Branch = strings.Trim(string(p.Source), `"`), p.Cwd, p.Git.Branch
	case r.Type != "event_msg":
	case p.Type == "task_started":
		s.Open, s.Last = true, r.Timestamp
	case p.Type == "task_complete" || p.Type == "turn_aborted":
		s.Open, s.Last, s.Question, s.Reply = false, r.Timestamp, question(p.Last), tail(p.Last)
	case p.Item.Type == "UserMessage" && len(p.Item.Content) > 0:
		s.Human, s.Question, s.Asked, s.Reply = true, "", tail(p.Item.Content[0].Text), ""
		if s.Prompt == "" {
			s.Prompt = util.Runes(strings.Join(strings.Fields(p.Item.Content[0].Text), " "), titleRunes)
		}
	}
}

// read returns old brought up to date with the file, reading only the bytes added since, or the whole file when it got shorter.
func read(path string, size int64, old session, add func(*session, []byte)) (session, error) {
	s := old
	if size < s.Offset {
		s = session{}
	}
	f, err := os.Open(path)
	if err != nil {
		return old, err
	}
	defer f.Close()
	if _, err := f.Seek(s.Offset, io.SeekStart); err != nil {
		return old, err
	}
	in := bufio.NewReaderSize(f, classifyBytes)
	var line []byte
	for {
		if s.headless() {
			s.Offset = size
			return s, nil
		}
		part, err := in.ReadSlice('\n')
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			// An unfinished last line is left for the next read.
			return s, nil
		}
		if err != nil {
			return old, err
		}
		s.Offset += int64(len(line))
		add(&s, bytes.TrimSpace(line))
		line = line[:0]
	}
}
