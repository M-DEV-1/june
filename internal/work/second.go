package work

import (
	"context"
	"errors"
	"strings"

	"june/internal/hide"
	"june/internal/util"
)

// pastLeast is how many earlier exchanges a session needs before its course can be judged.
const pastLeast = 2

// lastAsked and lastReply are how much of the last exchange the second model gets. Both are less than June keeps, so a key that her own cut left half of is not in them.
const lastAsked, lastReply = saidRunes * 3 / 4, replyRunes * 3 / 4

// secondLabel is the label of the step that asks the model called name.
func secondLabel(name string) string { return "Ask " + name }

// seconds names on each waiting session the model that could look at it, when it has enough behind it.
func (s *Service) seconds(items []Item) {
	if s.Second == nil {
		return
	}
	for i, it := range items {
		if it.State == NeedsYou && len(it.past) >= pastLeast {
			items[i].second, _ = s.Second(it.Tool)
		}
	}
}

// secondAsk is what the second model is asked about the session quoted above it.
const secondAsk = `Above are the last exchanges between a person and their coding agent, oldest first and each cut to its end. They keep failing at the same thing. Look at it afresh.
Answer with this JSON and nothing else: {"text": ""}
- text: at most 150 words, in plain words, to the person. Say what is most likely wrong, above all what every try so far took for granted, and then the one or two things to try or check next, concretely enough to paste to the agent. Do not repeat what was tried. You see only these exchanges, so say which part is a guess. Change nothing and run nothing.
`

// second sends a stuck session's last exchanges, without secrets, to the model the owner pressed for. Input: the session and the label they pressed. Output: what the model said, or an error when that model is no longer the one on offer or it said nothing.
func (s *Service) second(ctx context.Context, it Item, label string) (Ready, error) {
	name, ask := s.Second(it.Tool)
	if it.State != NeedsYou || name == "" || secondLabel(name) != label {
		return Ready{}, &StepError{Say: "That session has moved on or the other model is signed out, so nothing was sent.", Err: errors.New("the session or the second model changed")}
	}
	var b strings.Builder
	b.WriteString(it.Title + "\n")
	for _, e := range it.past {
		b.WriteString("\nThe person wrote:\n" + e.Asked + "\n\nThe agent answered:\n" + e.Reply + "\n")
	}
	b.WriteString("\nThe person wrote:\n" + ending(it.asked, lastAsked) + "\n\nThe agent answered:\n" + ending(it.said, lastReply))
	answer, err := ask(ctx, util.Quote(hide.Secrets(b.String()))+"\n"+secondAsk)
	if err != nil {
		return Ready{}, &StepError{Say: strings.ToUpper(name[:1]) + name[1:] + " could not answer just now.", Err: err}
	}
	r, err := made(answer, label)
	if err == nil && r.Text == "" {
		err = errors.New("the second model said nothing")
	}
	r.Until = it.LastAt
	return r, err
}
