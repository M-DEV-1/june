package work

import (
	"strings"
	"testing"
)

func TestReplyKeepsEveryMessageOfTheTurn(t *testing.T) {
	var s session
	addClaude(&s, []byte(`{"type":"user","origin":{"kind":"human"},"message":{"content":"tidy the parser"}}`))
	addClaude(&s, []byte(`{"type":"assistant","message":{"content":"- the old lexer\n- the unused flag"}}`))
	addClaude(&s, []byte(`{"type":"assistant","message":{"stop_reason":"end_turn","content":"Should I make these cuts?"}}`))
	if s.Question != "Should I make these cuts?" || !strings.Contains(s.Reply, "the old lexer") {
		t.Fatalf("question %q, reply %q", s.Question, s.Reply)
	}
}

func TestSaidLinesKeepsTheLines(t *testing.T) {
	if got := saidLines("Two cuts:\n\n- lexer\n- flag", "two", 100); got != "Two cuts:\n- lexer\n- flag" {
		t.Errorf("got %q", got)
	}
}
