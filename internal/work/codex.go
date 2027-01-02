package work

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"june/internal/util"
)

// codexReader returns the reader of the sessions in a Codex home folder.
func codexReader(home string) reader {
	return reader{"codex", filepath.Join(home, "sessions", "*", "*", "*", "*.jsonl"), "resume", addCodex, "", nil, nil, nil}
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
		s.Open, s.Last, s.Question, s.Reply = false, r.Timestamp, question(p.Last), util.LastRunes(strings.TrimSpace(p.Last), replyRunes)
	case p.Item.Type == "UserMessage" && len(p.Item.Content) > 0:
		s.turn(true)
		s.Human, s.Question, s.Asked, s.Reply = true, "", tail(p.Item.Content[0].Text), ""
		if s.Prompt == "" {
			s.Prompt = util.Runes(strings.Join(strings.Fields(p.Item.Content[0].Text), " "), titleRunes)
		}
	}
}
