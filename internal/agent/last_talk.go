package agent

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"june/internal/db"
	"june/internal/util"
)

const (
	// lastTalkAge is how old a talk may be and still go into the next one's prompt.
	lastTalkAge = 24 * time.Hour
	// lastTalkTurns, lastTalkOpenings and the rune caps keep the block near 250 tokens.
	lastTalkTurns    = 4
	lastTalkOpenings = 3
	lastTalkRunes    = 120
	openingRunes     = 90
)

// lastTalk gives the handshake prompt the end of the last talk and how June opened the last few. Input: the time of the connect. Output: context lines and when that talk ended, or nil and the zero time when none was filed within lastTalkAge.
func (a *Agent) lastTalk(ctx context.Context, now time.Time) ([]string, time.Time) {
	store, ok := a.brain.(interface {
		TurnsBetween(ctx context.Context, from, to time.Time) ([]db.Turn, error)
	})
	if !ok {
		return nil, time.Time{}
	}
	turns, err := store.TurnsBetween(ctx, now.Add(-lastTalkAge), now)
	if err != nil {
		slog.Warn("failed to read the last talk, continuing without it", "error", err)
		return nil, time.Time{}
	}
	turns = slices.DeleteFunc(turns, func(t db.Turn) bool { return t.Kind != "voice" })
	if len(turns) == 0 {
		return nil, time.Time{}
	}
	var openings []string
	seen := map[int64]bool{}
	for _, t := range turns {
		if !seen[t.ConversationID] && t.Role == "june" {
			openings = append(openings, "    "+util.Runes(flattenRecall(t.Text), openingRunes))
		}
		seen[t.ConversationID] = true
	}
	last := turns[len(turns)-1]
	end := slices.DeleteFunc(turns, func(t db.Turn) bool { return t.ConversationID != last.ConversationID })
	lines := []string{"  [your last call] ended " + actReferenceAge(last.When, now) + ", and its last words were:"}
	for _, t := range end[max(len(end)-lastTalkTurns, 0):] {
		who := "them"
		if t.Role == "june" {
			who = "you"
		}
		lines = append(lines, "    "+who+": "+util.Runes(flattenRecall(t.Text), lastTalkRunes))
	}
	if len(openings) > 0 {
		lines = append(lines, "  [openings already used]")
		lines = append(lines, openings[max(len(openings)-lastTalkOpenings, 0):]...)
	}
	return lines, last.When
}

// calledBack is how soon after a talk a new one is the same talk going on.
const calledBack = 5 * time.Minute

// kickoff is what June is told as a call opens. The owner called to say something, so she only picks up. Input: how long ago the last talk ended.
func kickoff(since time.Duration) string {
	if since >= 0 && since < calledBack {
		return "(The user has called you straight back, so the last call simply goes on.) Pick up with one or two words, such as \"yeah?\", and listen."
	}
	return "(The user has just called you.) Pick up with a short hello of a few words, unlike the openings already used, and listen. Say nothing yet of their screen, their work, their messages or anything they have to do: they called to tell you something."
}
