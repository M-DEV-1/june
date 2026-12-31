package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"google.golang.org/genai"

	"june/internal/browser"
	"june/internal/hide"
	"june/internal/util"
)

// limits narrows what one ask or job may do, because words from somebody other than the owner are part of its task. It holds whatever those words say.
type limits struct {
	tools map[string]bool
	// offer, when set, is what the ask is told about in place of the preparing set.
	offer map[string]bool
	// links are the only addresses open_url may open, fixed before anything private is read.
	links []string
	tab   *browser.Tab
	send  *approvedSend
}

// approvedSend is the one text a job may type and send, in the chat named to that shows message.
type approvedSend struct {
	text, to, message string
	mu                sync.Mutex
	ok                yes
	used              bool
}

type limitsKey struct{}

var (
	prepareTools = map[string]bool{"query_memory": true, "recall": true, "open_url": true, "observe_screen": true}
	sendTools    = map[string]bool{"open_app": true, "observe_screen": true, "click": true, "scroll_to": true, "type_text": true, "wait_for": true}
)

// memoryTools are what an ask may use that nobody asked for at that moment: June's memory, and neither the screen nor a link.
var memoryTools = map[string]bool{"query_memory": true, "recall": true}

// AskFromMemory answers a question that carries other people's words from June's memory alone. It is for a text she prepares before the owner asks: it cannot look at the screen, open anything or change anything.
func (a *Agent) AskFromMemory(ctx context.Context, question string) (TurnTrace, error) {
	return a.AskUnattended(context.WithValue(ctx, limitsKey{}, &limits{tools: memoryTools, offer: memoryTools}), question)
}

// AskToPrepare answers a question that carries other people's words. It can read the owner's memory and open the given links in June's own browser, and can change nothing.
func (a *Agent) AskToPrepare(ctx context.Context, question string, links []string) (TurnTrace, error) {
	// The page gets no task, so that a link to a private address stays closed.
	l := &limits{tools: prepareTools, links: links, tab: a.Browser.NewTab("")}
	defer l.tab.Close()
	return a.AskUnattended(context.WithValue(ctx, limitsKey{}, l), question)
}

type (
	unattendedKey struct{}
	hidingKey     struct{}
)

// AskUnattended is AskText for a question the owner did not just ask: private values in all that a hosted model reads are hidden, and its tool calls and answer get the real ones back. It gets no pictures of the screen.
func (a *Agent) AskUnattended(ctx context.Context, question string) (TurnTrace, error) {
	return a.AskText(context.WithValue(ctx, unattendedKey{}, true), question)
}

// hiding is the one table of an unattended ask, and stop ends the ask when a text cannot be hidden. The zero hiding changes nothing.
type hiding struct {
	table *hide.Table
	stop  context.CancelCauseFunc
}

func hidingFrom(ctx context.Context) hiding {
	h, _ := ctx.Value(hidingKey{}).(hiding)
	return h
}

// askHidden runs ask with the question hidden and returns its trace with the answer restored. Everything else in the trace keeps the stand-ins.
func askHidden(ctx context.Context, question string, ask func(context.Context, string) (TurnTrace, error)) (TurnTrace, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	h := hiding{hide.NewTable(ctx), stop}
	question = h.hide(question)
	if ctx.Err() != nil {
		return TurnTrace{}, context.Cause(ctx)
	}
	tr, err := ask(context.WithValue(ctx, hidingKey{}, h), question)
	if cause := context.Cause(ctx); errors.Is(cause, hide.ErrNotSent) {
		return tr, cause
	}
	if err == nil {
		tr.Answer, err = h.table.Restore(tr.Answer)
	}
	return tr, err
}

// hide returns text as a hosted model may read it. When that fails the ask ends and the text is "".
func (h hiding) hide(text string) string {
	hidden, err := h.table.Hide(text)
	if err != nil {
		h.stop(err)
	}
	return hidden
}

// show returns text with the real values.
func (h hiding) show(text string) string {
	text, _ = h.table.Restore(text)
	return text
}

// preparing reports whether ctx belongs to an AskToPrepare.
func preparing(ctx context.Context) bool { return ctx.Value(limitsKey{}) != nil }

// offered is the tools an ask is told about. A preparing ask hears only of those it may use.
func (a *Agent) offered(ctx context.Context) []*genai.FunctionDeclaration {
	if !preparing(ctx) {
		return withCard(ctx, a.askToolDeclarations())
	}
	tools := prepareTools
	// An ask held to fewer tools than a preparing one hears only of those.
	if l, _ := ctx.Value(limitsKey{}).(*limits); l != nil && l.offer != nil {
		tools = l.offer
	}
	return trimToDeclarations(a.askToolDeclarations(), tools)
}

// refuse says why a limited ask or job may not run a tool, or "".
func (a *Agent) refuse(ctx context.Context, name string, args map[string]any) string {
	if name == "look" && hidingFrom(ctx).table != nil {
		return toolError("there are no pictures in this ask, because names in them cannot be hidden; use observe_screen")
	}
	l := a.askState(ctx).limits
	if l == nil {
		return ""
	}
	url, _ := args["url"].(string)
	switch {
	case !l.tools[name]:
		return fmt.Sprintf("error: tool %q %s", name, askGateMark)
	case name == "open_url" && !slices.Contains(l.links, url):
		return toolError("only the links in the message can be opened")
	}
	return ""
}

// ApproveSend lets the job with this goal type text and press Enter once, in the chat named to while it shows message, for as long as the owner's yes stands. Call it before the job starts.
func (a *Agent) ApproveSend(goal, text, to, message string) {
	a.sends.Store(goal, &approvedSend{text: text, to: to, message: message, ok: yesNow()})
}

// EndSend forgets the approval for a goal and reports whether it was used.
func (a *Agent) EndSend(goal string) bool {
	v, ok := a.sends.LoadAndDelete(goal)
	if !ok {
		return false
	}
	p := v.(*approvedSend)
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

// chatEntries are the roles an entry in a list of chats can have.
var chatEntries = map[string]bool{"list item": true, "option": true, "row": true, "table row": true, "table cell": true, "tree item": true}

// may returns "" when a sending job may take this step, or why not. region reads the part of the page that holds the message field: its name, "" when that cannot be told, and its text.
func (p *approvedSend) may(s step, region func(ref string) (name, text string)) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, nothing := declaredNothing(s.commits); s.how == "click" && chatEntries[s.item.Role] && s.why() == "" && nothing && opensWith(s.item.Label, p.to) {
		return ""
	}
	if s.how != "type" || s.keys != p.text || !s.enter || !typingPlaces[s.item.Role] {
		return "the owner approved only opening the chat and typing the exact reply with enter set."
	}
	if p.used {
		return "the reply was already sent once."
	}
	if !p.ok.stands(false) {
		return "your OK to send was for when you gave it, and this has waited since."
	}
	name, text := region(s.item.Ref)
	if name == "" {
		return "I cannot tell which chat is open."
	}
	if plainWords(name) != plainWords(p.to) {
		return fmt.Sprintf("the open chat is %q.", util.Runes(name, 60))
	}
	if message := plainWords(p.message); message == "" || !strings.Contains(plainWords(text), message) {
		return "the open chat does not show the message being answered."
	}
	p.used = true
	return ""
}

// opensWith reports whether the label of a list entry starts with the whole name of a chat.
func opensWith(label, name string) bool {
	rest, ok := strings.CutPrefix(plainWords(label), plainWords(name))
	return ok && (rest == "" || rest[0] == ' ')
}

// plainWords puts text on one line in lower case, so that it matches however the screen wraps it.
func plainWords(s string) string { return strings.ToLower(util.OneLine(s)) }
