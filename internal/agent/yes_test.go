package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"june/internal/act"
	"june/internal/tracker"
)

// TestAYesCountsOnlyForItsMoment checks that a yes to a stopped step and a press on Send are both spent by a hold of the job, however short, that the owner is asked again, and that the new yes runs the step once.
func TestAYesCountsOnlyForItsMoment(t *testing.T) {
	d := tracker.NewDaemon(nil, time.Second, time.Second, nil, nil)
	t.Cleanup(d.Resume)
	typed := step{how: "type", keys: "Fine", commits: "sends it", enter: true, item: act.Item{Role: "entry", Label: "Message"}}
	chat := func(string) (string, string) { return "Arjun", "Arjun: review it please" }
	for _, c := range []struct {
		what          string
		before, after func(a *Agent, job context.Context)
		stands        bool
	}{
		{what: "no hold", stands: true},
		{what: "June paused and resumed", after: func(*Agent, context.Context) { d.Pause(); d.Resume() }},
		{what: "a yes given while June was paused", before: func(*Agent, context.Context) { d.Pause() }, after: func(*Agent, context.Context) { d.Resume() }},
		{what: "the job paused by hand", after: func(a *Agent, job context.Context) { a.Approve(job, "") }},
		{what: "the laptop slept", after: func(a *Agent, job context.Context) {
			s := a.askState(job)
			s.approved.at = s.approved.at.Add(-yesLasts)
			if s.limits != nil {
				s.limits.send.ok.at = s.limits.send.ok.at.Add(-yesLasts)
			}
		}},
	} {
		if c.before == nil {
			c.before = func(*Agent, context.Context) {}
		}
		if c.after == nil {
			c.after = func(*Agent, context.Context) {}
		}

		a := &Agent{}
		job := a.NewScreenScope(context.Background(), "a goal", "a window", false)
		if a.mayAct(job, typed) == "" {
			t.Fatal("the step ran without a yes")
		}
		c.before(a, job)
		a.Approve(job, "yes")
		c.after(a, job)
		if got := a.mayAct(job, typed); (got == "") != c.stands {
			t.Errorf("%s: the stopped step after an old yes: %q", c.what, got)
		}
		if !c.stands {
			a.Approve(job, "yes")
			if got := a.mayAct(job, typed); got != "" {
				t.Errorf("%s: a new yes did not run the step: %q", c.what, got)
			}
		}
		if a.mayAct(job, typed) == "" {
			t.Errorf("%s: one yes ran the step twice", c.what)
		}

		press := func() (context.Context, *approvedSend) {
			a.ApproveSend("send it", "Fine", "Arjun", "review it please")
			job := a.NewScreenScope(context.Background(), "send it", "a window", false)
			return job, a.askState(job).limits.send
		}
		c.before(a, job)
		sending, send := press()
		c.after(a, sending)
		if got := send.may(typed, chat); (got == "") != c.stands || !c.stands && !strings.Contains(got, "has waited") {
			t.Errorf("%s: the send after an old press: %q", c.what, got)
		}
		if sent := a.EndSend("send it"); sent != c.stands {
			t.Errorf("%s: the send is reported as used = %v", c.what, sent)
		}
		if !c.stands {
			if _, send = press(); send.may(typed, chat) != "" {
				t.Errorf("%s: a new press did not send", c.what)
			}
		}
		if send.may(typed, chat) == "" {
			t.Errorf("%s: one press sent twice", c.what)
		}
	}
	if y := yesNow(); true {
		d.Pause()
		if !y.stands(true) || y.stands(false) {
			t.Error("a pause of June has to end a yes on the owner's screen, and not one on June's own page")
		}
	}
}
