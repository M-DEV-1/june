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

func TestATurnBegunByAnyoneHoldsOnlyItsOwnReply(t *testing.T) {
	for _, origin := range []string{"human", "task-notification", "peer"} {
		s := session{Question: "Ship it?", Reply: "Ship it?"}
		addClaude(&s, []byte(`{"type":"user","origin":{"kind":"`+origin+`"},"message":{"content":"go on"}}`))
		addClaude(&s, []byte(`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`))
		addClaude(&s, []byte(`{"type":"assistant","message":{"stop_reason":"end_turn","content":"Done."}}`))
		if s.Reply != "Done." {
			t.Errorf("%s: reply %q", origin, s.Reply)
		}
	}
}
