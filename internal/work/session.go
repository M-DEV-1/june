package work

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"june/internal/hide"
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
	// Past is the last pastMost exchanges before the one in Asked and Reply, oldest first.
	Past []exchange `json:"past,omitempty"`
	// Before is the end of what answered Asked before a note from the harness began a turn of its own.
	Before string `json:"before,omitempty"`
}

// exchange is the end of something the owner wrote to a session and the end of what it answered.
type exchange struct {
	Asked string `json:"they_wrote"`
	Reply string `json:"it_answered,omitempty"`
}

const pastMost, pastRunes = 4, 600

// ending is the last n runes of text with its secrets taken out. They go before the cut, since half a key no longer looks like one.
func ending(text string, n int) string {
	return util.LastRunes(hide.Secrets(util.LastRunes(text, 2*n)), n)
}

// turn ends the turn that words from anyone follow. The owner's words end the exchange too, which is kept if it had an answer.
func (s *session) turn(human bool) {
	reply := strings.TrimSpace(s.Before + "\n\n" + s.Reply)
	s.Before = util.LastRunes(reply, 2*pastRunes)
	if !human {
		return
	}
	if s.Before = ""; s.Asked != "" && reply != "" {
		s.Past = append(slices.Clone(s.Past), exchange{ending(s.Asked, pastRunes), ending(reply, pastRunes)})
		s.Past = s.Past[max(0, len(s.Past)-pastMost):]
	}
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
	// continueSession returns the arguments that continue a session, whose id follows them, without a terminal and with the words read from stdin, with the rules in allow for that turn alone. It is nil when June does not continue this tool's sessions.
	continueSession func(allow []string) []string
	// trusts reports whether the owner has accepted a folder in the tool, for a tool with continueSession.
	trusts func(dir string) bool
	// rule returns the tool's rule that allows one refused thing and nothing else, or "", for a tool with continueSession.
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

// saidRunes is how much of the end of the owner's message is kept, and replyRunes how much of a turn's replies, which the card shows and the page's writer reads.
const saidRunes, replyRunes = 1800, 6000

// tail returns the end of a message with its lines kept, at most saidRunes long.
func tail(t string) string {
	return strings.TrimSpace(util.LastRunes(strings.TrimSpace(t), saidRunes))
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
