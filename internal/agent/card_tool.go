package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"google.golang.org/genai"
)

// cardTool lets an ask typed under a card on the Work page say which of that card's buttons the owner's words mean. It is offered only in such an ask (see withCard) and sends nothing: the window shows what it proposes and the owner presses.
var cardTool = &genai.FunctionDeclaration{
	Name: "card",
	Description: "Their message was typed under the card the box showed and may be meant for it. This readies one of that card's own buttons and sends nothing: only their press sends. " +
		"do answer, when the message plainly answers the card's question: text is their answer in their own words, or the choice they mean; they then see Send with those words. " +
		"do reword, when the card holds a draft reply and they say how to change it: text is the whole new reply; it goes out by the card's Send. " +
		"do later, when they say not now, later or the like and that is not one of the card's choices: the card is put off and they can undo it. " +
		"Afterwards say in a few words what waits for their press. A question about the card, a doubt, or anything about something else is answered in words, with no call.",
	Parameters: &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"do":   {Type: genai.TypeString, Enum: []string{"answer", "reword", "later"}},
			"text": {Type: genai.TypeString, Description: "The answer, or the whole new reply. Not needed for later."},
		},
		Required: []string{"do"},
	},
}

// Proposal is what the card tool hands the window: which button the owner's words mean (answer, reword or later), the item and its question as the box showed them when the owner wrote, and the words for an answer or a reworded reply.
type Proposal struct {
	Do       string `json:"do"`
	Item     string `json:"item"`
	Question string `json:"question"`
	Text     string `json:"-"`
}

type proposerKey struct{}

// proposer shows the window what an ask proposes, and remembers that it did, since only the first proposal of an ask counts.
type proposer struct {
	show func(Proposal)
	done atomic.Bool
}

// WithProposer gives an ask the way to show the window a proposal. The ask route sets it; an ask without one has no window and proposes nothing.
func WithProposer(ctx context.Context, propose func(Proposal)) context.Context {
	return context.WithValue(ctx, proposerKey{}, &proposer{show: propose})
}

// cardTextMax is the longest answer or reply the card tool proposes, in characters, so the card's Send stays in sight.
const cardTextMax = 2000

type typedKey struct{}

// WithTyped marks an ask the owner typed in a window, where a job is answered only by a press on its card. Input: the ask's context. Output: the marked context.
func WithTyped(ctx context.Context) context.Context { return context.WithValue(ctx, typedKey{}, true) }

// carded returns the item and question of the card an ask was typed under. Output: both as the box showed them, and false for an ask typed under no card, which is also every voice turn.
func carded(ctx context.Context) ([2]string, bool) {
	shown, _ := ctx.Value(shownItemKey{}).([2]string)
	return shown, shown[0] != "" && ctx.Value(underItemKey{}) != nil
}

// withCard adds the card tool to the tools of an ask typed under a card. Input: the ask's context and its declarations, which are not changed. Output: the declarations to offer.
func withCard(ctx context.Context, decls []*genai.FunctionDeclaration) []*genai.FunctionDeclaration {
	if _, under := carded(ctx); !under {
		return decls
	}
	return append(slices.Clip(decls), cardTool)
}

// card runs the card tool: it proposes a press on the card the ask was typed under and sends nothing. The item and question are the ask's own, whatever the model passes.
func (a *Agent) card(ctx context.Context, args map[string]any) string {
	shown, under := carded(ctx)
	propose, _ := ctx.Value(proposerKey{}).(*proposer)
	if !under || propose == nil {
		return toolError("there is no card in front of them")
	}
	do, _ := args["do"].(string)
	text, _ := args["text"].(string)
	text = strings.TrimSpace(text)
	// A prepared reply is an item of the inbox, and a question in words is asked only by a session or a job.
	draft := strings.HasPrefix(shown[0], "draft:")
	asks := strings.HasPrefix(shown[0], "session:") || strings.HasPrefix(shown[0], "job:")
	said := ""
	switch {
	case do == "later":
		text, said = "", "The card is put off, and they see Undo. It comes back when it moves again."
	case text == "":
		return toolError("text is needed: their answer, or the whole new reply")
	case utf8.RuneCountInString(text) > cardTextMax:
		return toolError(fmt.Sprintf("text is too long for a card: keep it under %d characters", cardTextMax))
	case do == "answer" && asks:
		said = "They now see Send with those words under the card. Nothing was sent, and nothing is until they press it."
	case do == "reword" && draft:
		said = "The card now shows that reply, and they can put the old one back. Nothing was sent: it goes out when they press Send."
	case draft:
		return toolError("this card holds a draft reply: change it with do reword, and it goes out by its own Send button")
	default:
		return toolError("this card takes no " + do + ": its own buttons are the way, so say which one does it")
	}
	// A second proposal in one ask would change the card after they had read it, so it is refused.
	if !propose.done.CompareAndSwap(false, true) {
		return toolError("the card already shows what this turn proposed, and only the first proposal of a turn counts: tell them what stands there, and they can write again to change it")
	}
	propose.show(Proposal{Do: do, Item: shown[0], Question: shown[1], Text: text})
	return said
}
