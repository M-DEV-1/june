package work

import (
	"testing"
	"time"
)

func TestAQuestionAskedBackBringsTheDecisionWithItsAnswer(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		words, reply, ends, want string
		open, answered           bool
	}{
		{words: "what are they?", reply: "The lexer.", want: "Cut it?", answered: true},
		{words: "what are they?", reply: "The lexer. Now?", ends: "Now?", want: "Now?", answered: true},
		{words: "what are they?", reply: "The lexer.", open: true},
		{words: "what are they?"},
		{words: "yes", reply: "Done."},
	} {
		s := &Service{}
		s.hold("a", c.words, "Cut it?")
		it := s.answered(Item{State: InProgress}, session{Asked: c.words, Reply: c.reply, Question: c.ends, Open: c.open, Last: now}, "a", now)
		if it.Answered != c.answered || it.Question != c.want {
			t.Errorf("%+v: got %q, answered %v", c, it.Question, it.Answered)
		}
	}
}
