package agent

import (
	"testing"

	"june/internal/act"
)

// A yes said in a talk answers the question put a moment ago, and not one from long before.
func TestAYesDoesNotAnswerAnOldQuestion(t *testing.T) {
	for _, old := range []bool{false, true} {
		a := NewAgent(nil, nil, nil, nil, "")
		ask := func(words string) string {
			return a.mayAct(WithQuestion(withAskLookState(t.Context()), words), step{how: "click", commits: "sends the letter", item: act.Item{Role: "push button", Label: "Send"}, window: "Mail"})
		}
		if ask("write to them") == "" {
			t.Fatal("the step was not stopped")
		}
		if old {
			a.askScreen.asked.at = a.askScreen.asked.at.Add(-yesLasts)
		}
		if ran := ask("ok") == ""; ran == old {
			t.Errorf("old question %v: the step ran = %v", old, ran)
		}
	}
}
