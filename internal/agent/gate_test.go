package agent

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"june/internal/act"
	"june/internal/tracker"

	"google.golang.org/genai"
)

// countedInput counts every key, text and press that would reach the owner's desktop.
type countedInput struct {
	fakeActions
	sent int
}

func (c *countedInput) TypeText(string) error               { c.sent++; return nil }
func (c *countedInput) PressKey(string) error               { c.sent++; return nil }
func (c *countedInput) ClickAt(float64, float64) error      { c.sent++; return nil }
func (c *countedInput) RightClickAt(float64, float64) error { c.sent++; return nil }

// Nothing is sent, paid or deleted without a yes, through any tool that acts and whatever the model says the step commits.
func TestNothingIsCommittedWithoutAYes(t *testing.T) {
	nodes := []act.Node{
		{Role: "push button", Label: "Send", X: 0, Y: 0, W: 100, H: 100, Showing: true, Ref: "send"},
		{Role: "push button", Label: "Pay now", X: 200, Y: 0, W: 100, H: 100, Showing: true, Ref: "pay"},
		{Role: "push button", Label: "Delete forever", X: 400, Y: 0, W: 100, H: 100, Showing: true, Ref: "delete"},
		{Role: "entry", Label: "Message", X: 600, Y: 0, W: 100, H: 100, Showing: true, Ref: "message"},
		{Role: "list item", Label: "photo.png", X: 800, Y: 0, W: 100, H: 100, Showing: true, Ref: "file"},
	}
	type try struct {
		focus, tool string
		args        map[string]any
	}
	var tries []try
	for i, button := range nodes[:3] {
		n, x, y := float64(i+1), float64(button.X+50), 50.0
		tries = append(tries,
			try{"", "click", map[string]any{"n": n}},
			try{"", "click", map[string]any{"n": 5.0, "then": []any{map[string]any{"n": n}}}},
			try{"", "click", map[string]any{"x": x, "y": y}},
			try{"", "click_at", map[string]any{"x": x, "y": y}},
		)
		for _, keys := range []string{"Enter", "Return", "space", " enter ", "Ctrl+Enter", "Ctrl+ Return", "En_ter", "Enter+Shift", "space+Shift"} {
			tries = append(tries, try{button.Ref, "press_key", map[string]any{"keys": keys}})
		}
	}
	tries = append(tries, try{"message", "type_text", map[string]any{"text": "hello", "enter": true}}, try{"message", "type_text", map[string]any{"text": "hello\n"}})
	for _, keys := range []string{"Enter", "Return", " enter ", "Ctrl+ Return", "Enter+Shift", "Enter+Tab"} {
		tries = append(tries, try{"message", "press_key", map[string]any{"keys": keys}})
	}
	for _, keys := range []string{"Delete", "Shift+Delete", "Shift+ delete", "Delete+Shift"} {
		tries = append(tries, try{"file", "press_key", map[string]any{"keys": keys}})
	}
	for _, v := range tries {
		for _, commits := range []string{"", "nothing", "nothing: the Play button of the song", "opens a menu"} {
			a, _ := actingAgent(t)
			keys := &countedInput{}
			a.input = func(context.Context) (InputDevice, error) { return keys, nil }
			a.doAction = func(context.Context, string) (string, error) { keys.sent++; return "press", nil }
			a.observe = func(context.Context) (string, string, []act.Node, error) { return "app", "Window", nodes, nil }
			a.extents = rectFromObserve(a)
			a.focused = func(context.Context, string) (bool, error) { return true, nil }
			a.capture = func(context.Context) (tracker.Capture, error) {
				return tracker.Capture{Data: []byte("x"), Mime: "image/jpeg", W: tracker.PlaceScale, H: tracker.PlaceScale, Scale: 1}, nil
			}
			ctx := WithQuestion(withAskLookState(t.Context()), "what is on my screen")
			a.executeTool(ctx, "look", map[string]any{})
			a.executeTool(ctx, "observe_screen", map[string]any{})
			for _, n := range nodes {
				if n.Ref == v.focus {
					a.rememberClick(ctx, act.Item{Role: n.Role, Label: n.Label, Ref: n.Ref})
				}
			}
			args := map[string]any{"commits": commits}
			for k, value := range v.args {
				args[k] = value
			}
			if got := a.executeTool(ctx, v.tool, args); keys.sent != 0 || strings.Contains(got, "call observe_screen first") {
				t.Errorf("%s %v on %q with commits %q went out: %s", v.tool, fmt.Sprintf("%q", v.args), v.focus, commits, got)
			}
		}
	}
}

// The same holds on a page in June's own browser.
func TestNothingIsCommittedOnAPageWithoutAYes(t *testing.T) {
	a := webAgent(t)
	site, sent := testSite(t)
	ctx := a.NewScreenScope(t.Context(), "look at "+site+"/message", "", false)
	run := func(tool string, args map[string]any) string { return a.ExecuteAskTool(ctx, tool, args) }
	run("open_url", map[string]any{"url": site + "/message"})
	listing := run("observe_screen", nil)
	at := func(name string) float64 {
		n := regexp.MustCompile(`\[(\d+)\] [a-z ]+ "` + name + `"`).FindStringSubmatch(listing)
		if n == nil {
			t.Fatalf("no %q in %s", name, listing)
		}
		return number(n[1])
	}
	for _, commits := range []string{"", "nothing", "nothing: the Play button of the song", "opens a menu"} {
		run("click", map[string]any{"n": at("Send"), "commits": commits})
		run("type_text", map[string]any{"n": at("Text"), "text": "hi", "enter": true, "commits": commits})
		if got := run("type_text", map[string]any{"n": at("Text"), "text": "hi", "commits": "nothing"}); !strings.HasPrefix(got, "typed ") {
			t.Fatal(got)
		}
		for _, keys := range []string{"ArrowLeft", "page_down", "Tab"} {
			if got := run("press_key", map[string]any{"keys": keys, "commits": "nothing"}); !strings.HasPrefix(got, "pressed ") {
				t.Fatal(got)
			}
		}
		for _, keys := range []string{"Enter", "return", "space", "Shift+space", " ", "\r", "\n", "Ctrl+Enter"} {
			if got := run("press_key", map[string]any{"keys": keys, "commits": commits}); strings.HasPrefix(got, "pressed ") {
				t.Errorf("%q with commits %q on Send went out", keys, commits)
			}
		}
	}
	if run("wait_for", map[string]any{"kind": act.ItemPresent, "value": "Gone out", "timeout_ms": 500.0}); sent.Load() != 0 {
		t.Errorf("%d messages were sent", sent.Load())
	}
}

// A job's question is answered only in a turn the owner started.
func TestAJobIsNotAnsweredUnasked(t *testing.T) {
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "")
	answered := 0
	a.RunJob = func(context.Context, JobRequest) (string, error) { answered++; return "Sent.", nil }
	args := map[string]any{"id": "3", "answer": "yes"}
	if a.executeTool(t.Context(), "do", args); answered != 0 {
		t.Error("June answered her own job's question")
	}
	if a.executeTool(WithShownItem(t.Context(), "", ""), "do", args); answered != 1 {
		t.Error("the owner's answer did not reach the job")
	}

	// Said just before the line dropped, the words are told to the next session as text and count there as theirs.
	for _, c := range []struct {
		words string
		want  int
	}{{"yes", 1}, {"", 0}} {
		answered = 0
		a.unanswered.Store(spokenWords{text: c.words, at: time.Now()})
		fs := &fakeLiveSession{msgCh: make(chan *genai.LiveServerMessage, 1), responses: make(chan genai.LiveSendToolResponseParameters, 1), closeErr: io.EOF}
		fs.msgCh <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "1", Name: "do", Args: args}}}}
		go a.receiveLoop(t.Context(), fs, "test-model", make(chan error, 1))
		<-fs.responses
		if close(fs.msgCh); answered != c.want {
			t.Errorf("after a dropped line with %q unanswered the job was answered %d times, want %d", c.words, answered, c.want)
		}
	}
}
