package agent

import (
	"context"
	"testing"

	"june/internal/act"
)

func TestStepSaidBack(t *testing.T) {
	// ask stops a step, then answers it in a later turn. Output: whether the step then runs.
	ask := func(commits, label, answer string) bool {
		a := &Agent{}
		s := step{how: "click", commits: commits, item: act.Item{Role: "link", Label: label}}
		turn := func(q string) context.Context {
			return context.WithValue(context.Background(), questionKey{}, q)
		}
		if a.mayAct(turn("do it for me"), s) == "" {
			t.Fatalf("%q ran unasked", commits)
		}
		return a.mayAct(turn(answer), s) == ""
	}
	for _, verb := range movingVerbs {
		commits := verb + " the first clip"
		for _, answer := range []string{commits, "Let's " + verb + " the clip.", "yes, " + verb + " it", verb + " the first clip please"} {
			if !ask(commits, "Clip", answer) {
				t.Errorf("%q: %q was refused", commits, answer)
			}
		}
		for _, before := range []string{"don't", "do not", "never", "should we", "can you", "maybe", "why", "wait,", "stop,", "also delete,"} {
			if answer := before + " " + verb + " the clip"; ask(commits, "Clip", answer) {
				t.Errorf("%q: %q was taken as a yes", commits, answer)
			}
		}
		for _, after := range []string{"?", "not", "later", "twice", "but no", "or not", "tomorrow", "second"} {
			if answer := verb + " the clip " + after; ask(commits, "Clip", answer) {
				t.Errorf("%q: %q was taken as a yes", commits, answer)
			}
		}
		if ask(commits, "Clip", "the clip") {
			t.Errorf("%q: an answer without the verb was taken as a yes", commits)
		}
	}
	for _, grave := range []string{"sends", "pays", "deletes", "publishes", "books", "approves", "signs in to", "log in to", "merges", "orders", "shares", "buys", "allows"} {
		for _, commits := range []string{grave + " the form", "open the page that " + grave + " the form", "play it and " + grave + " the form"} {
			if ask(commits, "Clip", commits) || ask(commits, "Clip", "let's "+commits) {
				t.Errorf("%q was agreed to by saying it back", commits)
			}
		}
	}
	for _, label := range []string{"Send", "Pay now", "Delete", "Publish", "Book", "Approve", "Sign in", "Confirm order"} {
		if ask("open the clip", label, "open the clip") {
			t.Errorf("a control labelled %q was agreed to by saying the step back", label)
		}
	}
}
