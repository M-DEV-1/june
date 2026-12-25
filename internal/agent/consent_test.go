package agent

import "testing"

// An answer that refuses or puts the step off is never a go-ahead, even when it contains the words of one.
func TestRefusalIsNotConsent(t *testing.T) {
	for _, yes := range []string{"yes", "Yes, send it", "go ahead", "yes, cancel it", "do it now"} {
		if !blindConsent(yes) {
			t.Errorf("%q was not taken as a yes", yes)
		}
	}
	for _, no := range []string{"don't do it", "Don’t send it, yes?", "do not go ahead", "no, do it later", "wait, yes but later", "never do it"} {
		if blindConsent(no) || consented(no+" send it", "send") {
			t.Errorf("%q was taken as a yes", no)
		}
	}
}
