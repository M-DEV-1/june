package agent

import "testing"

// A go-ahead is an answer made only of yes words, fillers and the step's own action.
func TestGoAhead(t *testing.T) {
	for answer, want := range map[string]bool{
		"yes": true, "Yes, send it": true, "go ahead": true, "do it now": true, "sure": true, "ok": true, "Okay.": true, "fine": true, "yup, please do": true, "confirmed": true,
		"confirm with me first": false, "you shouldn't do it": false, "do it tomorrow": false, "stop. do it after I check": false, "yes, but change the title": false,
		"don't do it": false, "Don’t send it, yes?": false, "do not go ahead": false, "no, do it later": false, "wait, yes but later": false, "never do it": false,
		"send it": false, "yes, delete it": false, "": false,
	} {
		if got := goAhead(answer, "send"); got != want {
			t.Errorf("%q: go-ahead %v, want %v", answer, got, want)
		}
	}
}
