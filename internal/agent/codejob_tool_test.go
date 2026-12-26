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
	for _, ctx := range []struct{ item, question string }{{"", ""}, {"job:code-1", ""}, {"job:code-2", "Ship it?"}, {"session:code-1", "Ship it?"}} {
		before := len(got)
		if out := a.codeJob(WithShownItem(t.Context(), ctx.item, ctx.question), args); !strings.HasPrefix(out, "error") || len(got) != before {
			t.Fatalf("%+v was answered: %q", ctx, out)
		}
	}
}
