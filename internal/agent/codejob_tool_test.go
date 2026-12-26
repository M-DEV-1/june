package agent

import (
	"errors"
	"strings"
	"testing"
)

// An answer June passes on reaches only the job the box showed, with the question it showed, whatever the model sends; anything else is refused before a job hears of it.
func TestCodeJobAnswersOnlyTheQuestionShown(t *testing.T) {
	var got [][3]string
	refuse := errors.New("the job now asks something else")
	a := &Agent{AnswerJob: func(id, text, question string) error {
		got = append(got, [3]string{id, text, question})
		if question != "Ship it?" {
			return refuse
		}
		return nil
	}}
	args := map[string]any{"action": "answer", "id": "code-1", "text": "yes", "question": "made up by the model"}
	if out := a.codeJob(WithShownItem(t.Context(), "job:code-1", "Ship it?"), args); strings.HasPrefix(out, "error") || len(got) != 1 || got[0] != [3]string{"code-1", "yes", "Ship it?"} {
		t.Fatalf("out %q, got %v", out, got)
	}
	if out := a.codeJob(WithShownItem(t.Context(), "job:code-1", "Push it?"), args); !strings.Contains(out, refuse.Error()) {
		t.Fatalf("a changed question was not refused: %q", out)
	}
	for _, ctx := range []struct{ item, question string }{{"job:code-1", ""}, {"job:code-2", "Ship it?"}, {"session:code-1", "Ship it?"}} {
		before := len(got)
		if out := a.codeJob(WithShownItem(t.Context(), ctx.item, ctx.question), args); !strings.HasPrefix(out, "error") || len(got) != before {
			t.Fatalf("%+v was answered: %q", ctx, out)
		}
	}
	// With no box, as in voice, the job's question has to be named and the owner has to have spoken in the turn.
	args["question"] = "Ship it?"
	spoken := WithQuestion(t.Context(), "yes, ship it")
	before := len(got)
	if out := a.codeJob(spoken, args); strings.HasPrefix(out, "error") || got[len(got)-1] != [3]string{"code-1", "yes", "Ship it?"} {
		t.Fatalf("a spoken answer was refused: %q", out)
	}
	if out := a.codeJob(t.Context(), args); !strings.HasPrefix(out, "error") || len(got) != before+1 {
		t.Fatalf("an answer in a turn nobody spoke in went out: %q", out)
	}
	delete(args, "question")
	if out := a.codeJob(spoken, args); !strings.HasPrefix(out, "error") || len(got) != before+1 {
		t.Fatalf("an answer with no question went out: %q", out)
	}
}

// How a session ended is read only when asked for, for the item the box showed or one that is named, and comes back as quoted material.
func TestCodeJobAboutReadsTheEndOfASession(t *testing.T) {
	a := &Agent{SessionEnd: func(item string) string {
		if item == "session:x" {
			return "It last replied: Shall I go on?"
		}
		return ""
	}}
	about := map[string]any{"action": "about"}
	if out := a.codeJob(WithShownItem(t.Context(), "session:x", "Go on?"), about); !strings.Contains(out, "Shall I go on?") || !strings.Contains(out, "[quoted]") {
		t.Fatalf("out = %q", out)
	}
	about["item"] = "session:y"
	if out := a.codeJob(t.Context(), about); !strings.HasPrefix(out, "error") {
		t.Fatalf("out = %q", out)
	}
}
