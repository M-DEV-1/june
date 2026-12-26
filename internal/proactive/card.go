// card.go is the one notice a written-up call gets: what the user owes, what the user is owed, and three buttons.
package proactive

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"june/internal/memory"
)

const (
	cardKind      = "card"
	actionRight   = "right"
	actionNotMine = "notmine"
	actionView    = "open"
	maxCardOwed   = 3
)

var cardActions = []Action{{actionRight, "Right"}, {actionNotMine, "Not mine"}, {actionView, "Open"}}

// PostCard posts the after-call card for the meeting filed under noteID. Output: false when no scheduler is wired or the call left nothing owed by or to the user, so the caller posts its own notice instead.
func PostCard(ctx context.Context, noteID int64, name string) bool {
	noticeMu.Lock()
	s := noticeCards
	noticeMu.Unlock()
	if s == nil {
		return false
	}
	items, err := s.store.MeetingActionItems(ctx, noteID)
	if err != nil {
		slog.Warn("card: reading the meeting's action items failed", "error", err)
		return false
	}
	identity := s.store.Identity(ctx)
	var mine, unsure, owed []string
	for _, a := range items {
		if a.Status != memory.StatusOpen {
			continue
		}
		switch a.OwnerClass(identity) {
		case memory.OwnerMe:
			mine = append(mine, sentence(a.Text))
		case memory.OwnerUnclear:
			unsure = append(unsure, sentence(a.Text))
		case memory.OwnerThem:
			if namesUser(a.Text, identity) {
				owed = append(owed, a.Owner+" owes you: "+sentence(a.Text))
			}
		}
	}
	var lines []string
	if len(mine) > 0 {
		lines = append(lines, fmt.Sprintf("You owe %d. %s", len(mine), firstFew(mine)))
	}
	if len(mine) == 0 && len(unsure) > 0 {
		lines = append(lines, "Perhaps yours: "+firstFew(unsure))
	}
	lines = append(lines, owed...)
	if len(lines) == 0 {
		return false
	}
	id := strconv.FormatInt(noteID, 10)
	slog.Info("notice card", "kind", cardKind, "id", id, "action", "posted")
	s.say(Notice{Title: "From the call: " + name, Body: strings.Join(lines, "\n"), Place: "meetings", ID: id, Kind: cardKind, Actions: cardActions})
	return true
}

// firstFew joins the first maxCardOwed sentences and says how many more there are.
func firstFew(items []string) string {
	line := strings.Join(items[:min(len(items), maxCardOwed)], " ")
	if more := len(items) - maxCardOwed; more > 0 {
		line += fmt.Sprintf(" And %d more.", more)
	}
	return line
}

// pressCard applies one card button from the stored minutes and items, so it works hours later and after a restart.
func (s *Scheduler) pressCard(ctx context.Context, id, action string) error {
	class := ""
	switch action {
	case actionRight:
		class = memory.OwnerMe
	case actionNotMine:
		class = memory.OwnerThem
	case actionView, actionOpen:
		if s.openWindow != nil {
			s.openWindow()
		}
	default:
		return ErrBadNoticeAction
	}
	slog.Info("notice card", "kind", cardKind, "id", id, "action", action)
	if class == "" {
		return nil
	}
	noteID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || noteID <= 0 {
		return ErrBadNoticeAction
	}
	items, err := s.store.MeetingActionItems(ctx, noteID)
	if err != nil {
		return err
	}
	identity := s.store.Identity(ctx)
	// "Right" after "Not mine" has to bring the items back, so an item already marked by hand is judged on what the minutes said.
	for i := range items {
		items[i].OwnerOverride = ""
	}
	// The press is about the items that are the user's by the minutes, or about the perhaps ones when none is.
	about := memory.OwnerUnclear
	if slices.ContainsFunc(items, func(a memory.ActionItem) bool { return a.OwnerClass(identity) == memory.OwnerMe }) {
		about = memory.OwnerMe
	}
	for _, a := range items {
		if a.Status == memory.StatusOpen && a.OwnerClass(identity) == about {
			if err := s.store.SetOwnerClass(ctx, a.NoteID, class); err != nil {
				return err
			}
		}
	}
	return nil
}

// sentence capitalises an item's text and ends it with a full stop.
func sentence(text string) string {
	r := []rune(strings.TrimRight(strings.TrimSpace(text), "."))
	if len(r) == 0 {
		return ""
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r) + "."
}

// namesUser reports whether another person's item is owed to the user: its text says "me" or "you", or names them.
// ponytail: a word match, since the minutes have no "owed to" field; add one to the minutes prompt if this misses.
func namesUser(text, identity string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }), func(w string) bool {
		return strings.EqualFold(w, "me") || strings.EqualFold(w, "you") || (unicode.IsUpper([]rune(w)[0]) && memory.OwnedByUser(w, identity))
	})
}
