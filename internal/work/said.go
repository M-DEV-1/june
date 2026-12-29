package work

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
)

const (
	// endBytes is how much of a session file's end is read for its last turns; one file is 47 MB and the turns asked about are at its end.
	endBytes = 512 << 10
	// endRunes is how much of those turns June is given, enough to answer what a pull request changes.
	endRunes = 6000
)

// turnOf reads one record of Claude Code's or Codex's as a message. Input: one line of a session file. Output: whether the owner wrote it, its text, and false for a record that is neither the owner's message nor the tool's reply, such as a tool result, a side agent's turn or text the harness added as a user record.
func turnOf(line []byte) (owner bool, said string, ok bool) {
	var r record
	_ = json.Unmarshal(line, &r)
	switch {
	case r.Sidechain || r.IsMeta:
	case r.Type == "assistant":
		return false, strings.TrimSpace(text(r.Message.Content)), true
	case r.Type == "user" && r.Origin.Kind == "human":
		return true, strings.TrimSpace(text(r.Message.Content)), true
	}
	var c struct {
		Type    string
		Payload struct {
			Type string
			Last string `json:"last_agent_message"`
			Item struct {
				Type    string
				Content []struct{ Text string }
			}
		}
	}
	_ = json.Unmarshal(line, &c)
	switch p := c.Payload; {
	case c.Type != "event_msg":
	case p.Type == "task_complete":
		return false, strings.TrimSpace(p.Last), true
	case p.Item.Type == "UserMessage" && len(p.Item.Content) > 0:
		return true, strings.TrimSpace(p.Item.Content[0].Text), true
	}
	return false, "", false
}

// lastTurns reads the end of a session file and returns its last messages, the owner's and the tool's, each under the label given for its writer, text only, in order and with their lines kept. Input: the file. Output: whole turns from the end that fit endRunes, or the end of the last one when it alone is longer; "" when the file cannot be read or holds none.
func lastTurns(path, ownerSaid, toolSaid string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	start := max(0, info.Size()-endBytes)
	raw := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(raw, start); err != nil && err != io.EOF {
		return ""
	}
	lines := bytes.Split(raw, []byte("\n"))
	// The first line is cut off when the read began inside it.
	if start > 0 {
		lines = lines[1:]
	}
	var turns []string
	for _, line := range lines {
		if owner, said, ok := turnOf(line); ok && said != "" {
			who := toolSaid
			if owner {
				who = ownerSaid
			}
			turns = append(turns, who+"\n"+said)
		}
	}
	size, first := 0, len(turns)
	for i := len(turns) - 1; i >= 0; i-- {
		if size += len([]rune(turns[i])); size > endRunes && first < len(turns) {
			break
		}
		first = i
	}
	out := []rune(strings.Join(turns[first:], "\n\n"))
	return string(out[max(0, len(out)-endRunes):])
}
