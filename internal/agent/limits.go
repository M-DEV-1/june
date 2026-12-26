package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"google.golang.org/genai"

	"june/internal/browser"
	"june/internal/util"
)

// limits narrows what one ask or job may do, because words from somebody other than the owner are part of its task. It holds whatever those words say.
type limits struct {
	tools map[string]bool
	// links are the only addresses open_url may open, fixed before anything private is read.
	links []string
	tab   *browser.Tab
	send  *approvedSend
}

// approvedSend is the one text a job may type and send, in the chat named to that shows message.
type approvedSend struct {
	text, to, message string
	mu                sync.Mutex
	used              bool
}

type limitsKey struct{}

var (
	prepareTools = map[string]bool{"query_memory": true, "recall": true, "open_url": true, "observe_screen": true}
	sendTools    = map[string]bool{"open_app": true, "observe_screen": true, "click": true, "scroll_to": true, "type_text": true, "wait_for": true}
)

// AskToPrepare answers a question that carries other people's words. It can read the owner's memory and open the given links in June's own browser, and can change nothing.
func (a *Agent) AskToPrepare(ctx context.Context, question string, links []string) (TurnTrace, error) {
	// The page gets no task, so that a link to a private address stays closed.
	l := &limits{tools: prepareTools, links: links, tab: a.Browser.NewTab("")}
	defer l.tab.Close()
	return a.AskText(context.WithValue(ctx, limitsKey{}, l), question)
}

// preparing reports whether ctx belongs to an AskToPrepare.
func preparing(ctx context.Context) bool { return ctx.Value(limitsKey{}) != nil }

// offered is the tools an ask is told about. A preparing ask hears only of those it may use.
func (a *Agent) offered(ctx context.Context) []*genai.FunctionDeclaration {
	if !preparing(ctx) {
		return a.askToolDeclarations()
	}
	return trimToDeclarations(a.askToolDeclarations(), prepareTools)
}

// refuse says why a limited ask or job may not run a tool, or "".
func (a *Agent) refuse(ctx context.Context, name string, args map[string]any) string {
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

// ApproveSend lets the job with this goal type text and press Enter once, in the chat named to while it shows message. Call it before the job starts.
func (a *Agent) ApproveSend(goal, text, to, message string) {
	a.sends.Store(goal, &approvedSend{text: text, to: to, message: message})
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
	if s.how == "click" && chatEntries[s.item.Role] && s.why() == "" && strings.EqualFold(strings.TrimSpace(s.commits), commitsNothing) && opensWith(s.item.Label, p.to) {
		return ""
	}
	if s.how != "type" || s.keys != p.text || !s.enter || !typingPlaces[s.item.Role] {
		return "the owner approved only opening the chat and typing the exact reply with enter set."
	}
	if p.used {
		return "the reply was already sent once."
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
