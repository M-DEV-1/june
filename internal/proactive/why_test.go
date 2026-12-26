package proactive

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// reasoned is a failure that carries a sentence for the owner, as a step's does.
type reasoned struct{ say string }

func (r reasoned) Error() string  { return "raw cause 9f3" }
func (r reasoned) Reason() string { return r.say }

// A notice about a failed step says the step's own reason, and never the error's text; a failure with no reason says only that it could not be done.
func TestAFailedStepNoticeSaysWhy(t *testing.T) {
	var mu sync.Mutex
	var said []Notice
	noticeMu.Lock()
	old := noticeSend
	noticeSend = func(n Notice) bool { mu.Lock(); defer mu.Unlock(); said = append(said, n); return true }
	noticeMu.Unlock()
	defer func() { noticeMu.Lock(); noticeSend = old; noticeMu.Unlock() }()
	for _, c := range []struct {
		fail error
		want string
	}{{reasoned{"The model's login has expired."}, "The model's login has expired.\nSend Mira the numbers"}, {errors.New("raw cause 9f3"), "Send Mira the numbers"}} {
		s := &Scheduler{}
		s.take = func(item, label string, done func(text, note string, err error)) error {
			go done("", "", c.fail)
			return nil
		}
		mu.Lock()
		before := len(said)
		mu.Unlock()
		if err := s.takeStep(Notice{Kind: "task", ID: "7", Body: "Send Mira the numbers"}, "Draft the message"); err != nil {
			t.Fatal(err)
		}
		body := ""
		for start := time.Now(); time.Since(start) < 2*time.Second; time.Sleep(5 * time.Millisecond) {
			mu.Lock()
			if len(said) > before {
				body = said[len(said)-1].Body
			}
			mu.Unlock()
			if body != "" {
				break
			}
		}
		if body != c.want || strings.Contains(body, "raw cause") {
			t.Fatalf("body = %q, want %q", body, c.want)
		}
	}
}
