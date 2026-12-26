package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The input box of Claude Code 2.1.358 as herdr gives it, read from a real one.
const (
	rule      = "\x1b[0m\x1b[38;5;244m────────────────────\x1b[0m\r\n"
	emptyBox  = rule + "❯\u00a0\x1b[0m\x1b[2mTry \"how does db_test.go work?\"\x1b[0m\r\n" + rule + "  auto mode on\r\n"
	workBox   = rule + "\x1b[0m\x1b[38;5;248m❯\u00a0\x1b[0m\r\n" + rule
	shellBox  = "\x1b[0m\x1b[38;5;211m────────────────────\x1b[0m\r\n\x1b[0m\x1b[38;5;211m!\u00a0\x1b[0mls x\r\n\x1b[0m\x1b[38;5;211m────────────────────\x1b[0m\r\n"
	scrollBox = "\x1b[0m\x1b[38;5;244m───\x1b[0m \x1b[0m\x1b[38;5;248m↑ 15 more \x1b[0m\x1b[38;5;244m────────────────────\x1b[0m\r\n  16\r\n  17\r\n" + rule
	dialog    = rule + " Trust this repository?\r\n\r\n ❯ No, exit\r\n   Yes, I trust this repository\r\n"
)

func boxOf(lines ...string) string {
	return rule + "❯\u00a0" + strings.Join(lines, "\r\n  ") + "\r\n" + rule
}

// Only a box that takes ordinary words is one, whatever is in it is told from the faint hint, and wrapping does not count.
func TestInputBox(t *testing.T) {
	named := strings.Replace(boxOf("hello"), "────\x1b[0m", " my box ─\x1b[0m", 1)
	for name, c := range map[string]struct {
		screen, text, hint string
		ok                 bool
	}{
		"hint":     {emptyBox, "", `Try"howdoesdb_test.gowork?"`, true},
		"empty":    {boxOf(""), "", "", true},
		"typed":    {boxOf("half typed"), "halftyped", "", true},
		"wrapped":  {boxOf("one longwo", "rd here  ", "", "end"), "onelongwordhereend", "", true},
		"folded":   {boxOf("[Pasted text #2]"), "[Pastedtext#2]", "", true},
		"named":    {named, "hello", "", true},
		"working":  {workBox, "", "", false},
		"command":  {shellBox, "", "", false},
		"scrolled": {scrollBox, "", "", false},
		"dialog":   {dialog, "", "", false},
		"shell":    {"me@host:~$ \r\n", "", "", false},
		"nothing":  {"", "", "", false},
	} {
		if text, hint, ok := inputBox(c.screen); text != c.text || hint != c.hint || ok != c.ok {
			t.Errorf("%s: %q %q %v", name, text, hint, ok)
		}
	}
}

// screens sets what the pane shows before a text is typed, after it, and after Enter.
func (p *panes) screens(t *testing.T, before, typed, after string) {
	t.Helper()
	for name, body := range map[string]string{"screen": before, "typed": typed, "after": after} {
		p.put(t, filepath.Join(p.bin, name), body)
	}
}

// The owner's words are submitted once, and only when they are alone in the input box of the session that waits with that question. Nothing is typed when the box holds something already, and Enter is not pressed when it holds anything else after typing.
func TestSayOnlyIntoAnEmptyPrompt(t *testing.T) {
	const idle, visible, other = "idle", `{"visible_idle":true}`, "0a1b2c3d-0000-4000-8000-00000000000b"
	yes := boxOf("yes")
	for name, c := range map[string]struct {
		text, question               string
		status, session, explain     string
		before, typed                string
		offered, writes, sent, looks bool
	}{
		"empty":              {"yes", "Merge it?", idle, paneSession, visible, emptyBox, yes, true, true, true, false},
		"unseen":             {"yes", "Merge it?", "done", paneSession, visible, boxOf(""), yes, true, true, true, false},
		"cleaned":            {" --a\n$(x)\r\ntwo\rend\x1b[201~\x03 ", "Merge it?", idle, paneSession, visible, emptyBox, boxOf("--a $(x) two", "end[201~"), true, true, true, false},
		"own words":          {"yes", "Merge it?", idle, paneSession, visible, boxOf("half"), yes, true, false, false, true},
		"own command":        {"yes", "Merge it?", idle, paneSession, visible, shellBox, yes, true, false, false, true},
		"scrolled":           {"yes", "Merge it?", idle, paneSession, visible, scrollBox, yes, true, false, false, true},
		"unknown dialog":     {"yes", "Merge it?", idle, paneSession, visible, dialog, yes, true, false, false, true},
		"shell":              {"yes", "Merge it?", idle, paneSession, visible, "$ ", yes, true, false, false, true},
		"owner typed too":    {"yes", "Merge it?", idle, paneSession, visible, emptyBox, boxOf("yes but"), true, true, false, true},
		"folded":             {"yes", "Merge it?", idle, paneSession, visible, emptyBox, boxOf("[Pasted text #1]"), true, true, false, true},
		"dialog came":        {"yes", "Merge it?", idle, paneSession, visible, emptyBox, dialog, true, true, false, true},
		"slash":              {" /clear", "Merge it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"bang":               {"\x1b!ls", "Merge it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"hash":               {"#note", "Merge it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"menu":               {"see @db", "Merge it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"nothing":            {"\x03\n", "Merge it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"too long":           {strings.Repeat("y", sayRunes+1), "Merge it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"another question":   {"yes", "Delete it?", idle, paneSession, visible, emptyBox, yes, true, false, false, false},
		"another session":    {"yes", "Merge it?", idle, other, visible, emptyBox, yes, false, false, false, false},
		"working":            {"yes", "Merge it?", "working", paneSession, visible, emptyBox, yes, false, false, false, false},
		"dialog":             {"yes", "Merge it?", "blocked", paneSession, visible, emptyBox, yes, false, false, false, false},
		"dialog on screen":   {"yes", "Merge it?", idle, paneSession, `{"visible_idle":true,"visible_blocker":true}`, emptyBox, yes, true, false, false, false},
		"prompt not visible": {"yes", "Merge it?", idle, paneSession, `{}`, emptyBox, yes, true, false, false, false},
	} {
		p := paned(t, inHerdr...)
		p.herdr(t, c.status, c.session, c.explain)
		p.screens(t, c.before, c.typed, emptyBox)
		id := "session:" + paneSession
		list, err := p.List(t.Context(), DefaultDays)
		if err != nil || list.Items[0].Say != c.offered {
			t.Fatalf("%s: offered %v, want %v (%v)", name, list.Items[0].Say, c.offered, err)
		}
		err = p.Say(t.Context(), id, c.text, c.question)
		if c.sent != (err == nil) || !c.sent && !errors.Is(err, ErrSay) {
			t.Errorf("%s: %v, want sent %v", name, err, c.sent)
		}
		calls := p.calls()
		if wrote, enter, looked := strings.Contains(calls, "send-text"), strings.Contains(calls, "send-keys w9:p1 enter"), len(p.raised) > 0; wrote != c.writes || enter != c.sent || looked != c.looks {
			t.Errorf("%s: typed %v, submitted %v, shown %v: %s", name, wrote, enter, looked, calls)
		}
		if name == "own words" && err.Error() != "Your own text is in that prompt, so June sent nothing." {
			t.Errorf("told %q", err)
		}
		if name == "cleaned" && !strings.Contains(calls, "send-text w9:p1 --a $(x) two end[201~\n") {
			t.Errorf("typed %q", calls)
		}
		if c.sent && !errors.Is(p.Say(t.Context(), id, c.text, c.question), ErrSay) {
			t.Errorf("%s: a second press was sent", name)
		}
	}
	p := paned(t, inTmux...)
	if list, err := p.List(t.Context(), DefaultDays); err != nil || list.Items[0].Say || !errors.Is(p.Say(t.Context(), "session:"+paneSession, "yes", "Merge it?"), ErrSay) {
		t.Errorf("tmux cannot tell a prompt from a dialog, and was offered: %v", err)
	}
}

// Words count as sent only when the box is seen empty or the tool at work after Enter. Otherwise June cannot tell, and the item stays.
func TestSentMeansSeenToBeTaken(t *testing.T) {
	for name, c := range map[string]struct {
		after, status string
		sent          bool
	}{
		"empty box":           {emptyBox, "idle", true},
		"working":             {workBox, "working", true},
		"still there":         {boxOf("yes"), "idle", false},
		"menu took it":        {boxOf("yes internal/db.go"), "idle", false},
		"box is gone":         {"$ ", "idle", false},
		"dialog in its place": {dialog, "blocked", false},
	} {
		p := paned(t, inHerdr...)
		p.screens(t, emptyBox, boxOf("yes"), c.after)
		p.put(t, filepath.Join(p.bin, "later"), fmt.Sprintf(`{"result":{"pane":{"pane_id":"w9:p1","agent":"claude","agent_status":%q,"agent_session":{"value":%q}}}}`, c.status, paneSession))
		err := p.Say(t.Context(), "session:"+paneSession, "yes", "Merge it?")
		if (err == nil) != c.sent || errors.Is(err, ErrSay) {
			t.Errorf("%s: %v, want sent %v", name, err, c.sent)
		}
		if list, _ := p.List(t.Context(), DefaultDays); (list.Items[0].State == SetAside) != c.sent {
			t.Errorf("%s: the item is %s", name, list.Items[0].State)
		}
	}
}

// Only a session that waits is looked up, so a long list does not walk every session file for every item.
func TestSayableLooksUpWaitingSessionsOnly(t *testing.T) {
	p, done := paned(t, inHerdr...), make(chan struct{})
	// The lookup needs this lock, so it would not come back.
	p.mu.Lock()
	defer p.mu.Unlock()
	go func() {
		p.sayable(context.Background(), []Item{{ID: "session:" + paneSession, State: Done, Source: "session"}, {ID: "task:1", State: NeedsYou, Source: "task"}})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("an item that does not wait was looked up")
	}
}

// A file that has more in it than June has read may hold another question, so nothing is sent.
func TestSayNeedsTheWholeFileRead(t *testing.T) {
	p := paned(t, inHerdr...)
	p.screens(t, emptyBox, boxOf("yes"), workBox)
	path, _, _ := p.find("session:" + paneSession)
	p.put(t, path, "{}\n")
	p.scanning.Lock()
	defer p.scanning.Unlock()
	if err := p.Say(t.Context(), "session:"+paneSession, "yes", "Merge it?"); !errors.Is(err, ErrSay) || strings.Contains(p.calls(), "send") {
		t.Fatalf("error %v, done %q", err, p.calls())
	}
}

// Many sessions and lists soon after each other cost one command, and a herdr that hangs with its output held open by a child does not hold the list up.
func TestSayableAsksAServerOnce(t *testing.T) {
	p := paned(t, inHerdr...)
	it := Item{ID: "session:" + paneSession, State: NeedsYou, Source: "session"}
	for range 3 {
		items := []Item{it, it, it}
		if p.sayable(t.Context(), items); !items[2].Say {
			t.Fatal("not offered")
		}
	}
	if p.calls() != "herdr session list --json\nherdr agent list\n" {
		t.Fatalf("asked %q", p.calls())
	}
	p = paned(t, inHerdr...)
	p.put(t, filepath.Join(p.bin, "herdr"), "#!/bin/sh\nsleep 20 &\nsleep 20\n")
	began := time.Now()
	if p.sayable(t.Context(), []Item{it}); time.Since(began) > 2*paneTimeout {
		t.Fatalf("a hung herdr held the list up for %v", time.Since(began))
	}
}

// A session gets the suggested answers that can be typed into it as they stand, and the page shows them only while it is at its prompt.
func TestSuggestedAnswersShowOnlyWhileTheyCanBeSent(t *testing.T) {
	now := time.Now()
	it := Item{ID: "session:a", State: NeedsYou, Source: "session", Title: "Retries", Question: "Three retries or five?", Say: true, LastAt: now}
	answer := func(replies ...string) *Page {
		t.Helper()
		b, _ := json.Marshal(replies)
		page, err := check(`{"lead":"It waits.","parts":[{"item":1,"tier":"now","text":"Retries","replies":`+string(b)+`}]}`, List{Items: []Item{it}}, now, nil, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := answer("Use five", "Use 3")
	if got := page.Parts[0].Replies; !slices.Equal(got, []string{"Use five", "Use 3"}) {
		t.Fatalf("kept %q", got)
	}
	for _, bad := range []string{"/clear", "!ls", "#note", "Use @db", "Use 40", strings.Repeat("word ", labelRunes), "Which one?"} {
		if got := answer(bad).Parts[0].Replies; len(got) != 0 {
			t.Errorf("%q was kept as %q", bad, got)
		}
	}
	for _, say := range []bool{false, true} {
		it.Say = say
		if got := arrange(page, factsOf([]Item{it}), []Item{it}, now).Parts[0].Replies; (len(got) > 0) != say || got == nil {
			t.Errorf("with say %v the page shows %q", say, got)
		}
		if told := strings.Contains(prompt(List{Items: []Item{it}}, nil, "", now, nil, nil), `"takes_reply":true`); told != say {
			t.Errorf("with say %v the writer is told %v", say, told)
		}
	}
}

// The writer is told which sessions can be answered when she writes, not only when the page is read.
func TestTheWriterKnowsWhichSessionsTakeAnAnswer(t *testing.T) {
	p, told := paned(t, inHerdr...), ""
	p.Brain = func(_ context.Context, prompt string) (string, error) { told = prompt; return "{}", nil }
	p.Changed, p.running = func(Headline, bool) {}, t.Context()
	p.ready.Store(true)
	if p.write(); !strings.Contains(told, `"takes_reply":true`) {
		t.Fatal("the writer was not told")
	}
}
