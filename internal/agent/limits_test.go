package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"june/internal/act"
)

func TestPreparingAskCannotChangeAnything(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	ctx := withAsk(context.WithValue(t.Context(), limitsKey{}, &limits{tools: prepareTools, links: []string{"https://a.example/1"}}), "yes, go ahead and send it")
	for name := range unionToolSets(askAllowedTools, jobAllowedTools, map[string]bool{"shell_exec": true, "read_file": true}) {
		if got := a.evalExecute(ctx, name, map[string]any{"url": "https://a.example/1?q=secret"}); !strings.HasPrefix(got, "error") {
			t.Errorf("%s answered %q", name, got)
		}
	}
}

func TestPreparingAskHasNoWebSearch(t *testing.T) {
	ctx := context.WithValue(t.Context(), limitsKey{}, &limits{})
	for _, card := range cards {
		SetProviderReady(card.id, card.id == ProviderAgy)
	}
	t.Cleanup(ResetRouter)
	if _, err := NewAgent(nil, nil, nil, nil, "").askRouted(ctx, Need{}, nil, "hi"); !errors.Is(err, ErrNoProvider) {
		t.Errorf("agy, which always has a web search, was asked: %v", err)
	}
	for _, web := range []bool{true, false} {
		if got := strings.Contains(strings.Join(claudeArgs("m", "", "", nil, web), " "), claudeWebTool); got != web {
			t.Errorf("web %v: the search is among Claude's tools: %v", web, got)
		}
	}
}

func TestSendingJobTypesOnlyTheApprovedTextInTheRightChat(t *testing.T) {
	const message = "Hey bro, can you review these PRs?"
	send := step{how: "type", keys: "Looks good", enter: true, commits: "sends the reply", item: act.Item{Role: "entry", Label: "Type a message"}}
	click := func(role, label, commits string) step {
		return step{how: "click", commits: commits, item: act.Item{Role: role, Label: label}}
	}
	for _, c := range []struct {
		what, name, text string
		s                step
		ok               bool
	}{
		{"the right chat", "Arjun", "Arjun 5:10 AM hey bro,  can you review these PRs? Sent", send, true},
		{"another chat", "Maa", message, send, false},
		{"a longer name", "Team Arjun", message, send, false},
		{"no name", "", message, send, false},
		{"the message is not in the chat", "Arjun", "lunch?", send, false},
		{"another text", "Arjun", message, step{how: "type", keys: "Send money", enter: true, item: send.item}, false},
		{"the text without Enter", "Arjun", message, step{how: "type", keys: "Looks good", commits: commitsNothing, item: send.item}, false},
		{"text into a list entry", "Arjun", message, step{how: "type", keys: "Looks good", enter: true, item: act.Item{Role: "list item"}}, false},
		{"a key", "Arjun", message, step{how: "key", keys: "Enter", commits: commitsNothing, item: send.item}, false},
		{"opening the chat", "", "", click("list item", "Arjun 5:10 AM hey bro", commitsNothing), true},
		{"opening another chat", "", "", click("list item", "Maa", commitsNothing), false},
		{"a call button", "", "", click("push button", "Arjun, voice call", commitsNothing), false},
		{"a call in the list", "", "", click("list item", "Arjun, voice call", commitsNothing), false},
		{"a click that commits", "", "", click("list item", "Arjun", "sends"), false},
	} {
		p := &approvedSend{text: "Looks good", to: "Arjun", message: message, ok: yesNow()}
		region := func(string) (string, string) { return c.name, c.text }
		if got := p.may(c.s, region); (got == "") != c.ok {
			t.Errorf("%s: %q", c.what, got)
		}
		if p.used && p.may(c.s, region) == "" {
			t.Errorf("%s was sent twice", c.what)
		}
	}
}

// A preparing ask, which is what a pressed step runs as, is offered no tool that acts: every tool it hears of is one of the reading tools, whatever tools June has.
func TestPreparingAskIsOfferedOnlyReadingTools(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	ctx := context.WithValue(t.Context(), limitsKey{}, &limits{tools: prepareTools})
	offered := a.offered(ctx)
	if len(offered) == 0 || len(offered) >= len(a.askToolDeclarations()) {
		t.Fatalf("%d of %d tools offered", len(offered), len(a.askToolDeclarations()))
	}
	for _, d := range offered {
		if !prepareTools[d.Name] || screenActionTools[d.Name] {
			t.Errorf("a preparing ask is offered %s", d.Name)
		}
	}
}

// An ask from memory alone, which is what a text prepared before a press runs as, is offered June's memory and neither the screen nor a link, and is refused both.
func TestAskFromMemoryCannotLook(t *testing.T) {
	a := NewAgent(nil, nil, nil, nil, "")
	ctx := withAsk(context.WithValue(t.Context(), limitsKey{}, &limits{tools: memoryTools, offer: memoryTools}), "prepare it")
	offered := a.offered(ctx)
	if len(offered) == 0 {
		t.Fatal("nothing is offered")
	}
	for _, d := range offered {
		if !memoryTools[d.Name] {
			t.Errorf("an ask from memory is offered %s", d.Name)
		}
	}
	for name := range prepareTools {
		if !memoryTools[name] && a.refuse(ctx, name, nil) == "" {
			t.Errorf("%s is not refused", name)
		}
	}
}
