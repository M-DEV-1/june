package proactive

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// A task notice leads with the step the page names for its task, and a press runs it once in the background and says once how it ended.
func TestTaskNoticeLeadsWithItsStepAndSaysHowItEnded(t *testing.T) {
	s := &Scheduler{}
	if got := s.taskActions("7"); len(got) != len(noticeActions) {
		t.Fatalf("with no step wired: %+v", got)
	}
	var mu sync.Mutex
	var said []Notice
	noticeMu.Lock()
	old := noticeSend
	noticeSend = func(n Notice) bool { mu.Lock(); defer mu.Unlock(); said = append(said, n); return true }
	noticeMu.Unlock()
	defer func() { noticeMu.Lock(); noticeSend = old; noticeMu.Unlock() }()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(said) }
	fail, missing := false, false
	runs := 0
	s.SetStep(func(item string) (string, string) {
		if item == "owed:7" {
			return "Draft the message", "Write Mira a short message."
		}
		return "", ""
	}, func(item, label string, done func(text, note string, err error)) error {
		if runs++; label != "Draft the message" {
			return errors.New("not the step the owner read")
		}
		go func() {
			if fail {
				done("", "", errors.New("no model"))
				return
			}
			if missing {
				done("", "I could not find the numbers.", nil)
				return
			}
			done("Hi Mira, the numbers are attached.", "", nil)
		}()
		return nil
	})
	if s.stepGoal("7") != "\nWrite Mira a short message." || s.stepGoal("8") != "" {
		t.Fatalf("goal under the text: %q", s.stepGoal("7"))
	}
	if got := s.taskActions("7"); len(got) != 3 || got[0] != (Action{actionStep, "Draft the message"}) || got[1].Key != actionDone {
		t.Fatalf("actions = %+v", got)
	}
	if got := s.taskActions("8"); len(got) != len(noticeActions) {
		t.Fatalf("a task with no step: %+v", got)
	}
	task := Notice{Kind: "task", ID: "7", Body: "Send Mira the numbers", Actions: s.taskActions("7")}
	wait := func(n int) {
		for start := time.Now(); count() < n && time.Since(start) < 2*time.Second; {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := s.takeStep(task); err != nil {
		t.Fatal(err)
	}
	wait(1)
	if len(said) != 1 || runs != 1 || !strings.Contains(said[0].Title, "Draft the message") || !strings.Contains(said[0].Body, "Hi Mira") || said[0].ID != "owed:7" {
		t.Fatalf("said %+v after %d runs", said, runs)
	}
	fail = true
	_ = s.takeStep(task)
	wait(2)
	if len(said) != 2 || !strings.Contains(said[1].Title, "Could not") || !strings.Contains(said[1].Body, "no model") {
		t.Fatalf("said %+v", said)
	}
	// Without the facts there is nothing to read yet, and the notice says what is missing.
	fail, missing = false, true
	_ = s.takeStep(task)
	wait(3)
	if len(said) != 3 || strings.Contains(said[2].Title, "Ready to read") || said[2].Body != "I could not find the numbers." {
		t.Fatalf("said %+v", said)
	}
	// A button from before the step changed names the old one, and is refused.
	task.Actions = []Action{{actionStep, "Draft the letter"}}
	if err := s.takeStep(task); err == nil {
		t.Fatal("a step the owner did not read was taken")
	}
	// With the rule wired, a task worth no notice is not one of June's to announce.
	s.SetTaskWorth(func(string) bool { return true }, func(item string) bool { return item == "owed:7" })
	if !s.taskWorth(taskItem("7")) || s.taskWorth(taskItem("8")) {
		t.Fatal("the rule does not go by the work item")
	}
}
