package proactive

import (
	"context"
	"fmt"
	"june/internal/util"
	"log/slog"
	"slices"
	"strings"
	"time"

	"june/internal/db"
	"june/internal/memory"
	"june/internal/obs"
	"june/internal/spend"
)

// maybeBrief delivers the morning brief once the brief hour has passed and the user's first activity of the day shows up — the newest episode inside activityWindow is that signal. Today's kind='brief' diary row is the once-per-day marker.
func (s *Scheduler) maybeBrief(ctx context.Context) {
	if s.briefHour < 0 {
		return
	}
	now := s.now()
	if now.Hour() < s.briefHour {
		return
	}
	if s.backedOff("brief", now) {
		return
	}
	day := now.Format(time.DateOnly)
	existing, err := s.store.DiaryEntry(ctx, day, "brief")
	if err != nil {
		slog.Warn("morning brief: reading brief marker failed", "error", err)
		return
	}
	if existing != "" {
		return
	}
	last, err := s.store.MemoryAsOf(ctx, "episode:recent")
	if err != nil || last.IsZero() || s.now().Sub(last) > activityWindow {
		return
	}
	if err := s.deliverBrief(ctx, now, day); err != nil {
		s.failed("brief", now)
		slog.Warn("morning brief failed, backing off", "error", err)
		return
	}
	s.succeeded("brief")
}

// briefInstruction heads the morning brief prompt.
const briefInstruction = `You are June, writing the user's morning brief, a desktop notification.

Principles:
- At most three short lines, plain text, no markdown, no greeting, no sign-off.
- Each line states something the user owes, and to whom only when the item itself names that person. A meeting's title is no person.
- Name only the listed action items. The minutes are context for them; never invent items.
- Never ask a question, and never mention June or its faults.`

// deliverBrief asks the brain for a brief of what the user owes, records the kind='brief' row and posts the notice. With nothing owed it does neither, and the row is written before the notice so a failure never repeats one.
func (s *Scheduler) deliverBrief(ctx context.Context, now time.Time, day string) error {
	owed, err := s.owedItems(ctx, now)
	if err != nil || len(owed) == 0 {
		return err
	}
	ctx, span := obs.StartSpan(ctx, "Duty.Brief")
	defer span.End()
	// Closes tasks that later writing says are finished, since the nightly dream that does this may not have run.
	if closed, err := s.store.CloseDoneActionItems(ctx, now.Add(-briefClosingWindow)); err != nil {
		slog.Warn("morning brief: could not close finished tasks first, the brief may name some", "error", err)
	} else if closed > 0 {
		slog.Info("morning brief: closed tasks the evidence says are finished", "closed", closed)
		if owed, err = s.owedItems(ctx, now); err != nil || len(owed) == 0 {
			return err
		}
	}
	minutes, err := s.store.NotesOfKindSince(ctx, "meeting", now.Add(-briefMinutesWindow))
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString(briefInstruction)
	fmt.Fprintf(&b, "\n\nToday is %s.\n", now.Format("Monday, 2 January 2006"))

	b.WriteString("\n--- Open action items ---\n")
	for _, a := range owed {
		item := fmt.Sprintf("[%s] %s — %s (raised in the meeting titled %q on %s)\n", a.Priority, a.Owner, a.Text, a.Source, a.Raised.Format(time.DateOnly))
		b.WriteString(util.Quote(item))
	}

	b.WriteString("\n--- Meeting minutes from the last few days ---\n")
	writeNotes(&b, minutes)

	brief, err := s.brain(spend.For(ctx, "morning brief"), b.String())
	if err != nil {
		return fmt.Errorf("brief brain call: %w", err)
	}
	brief = strings.TrimSpace(brief)
	if brief == "" {
		return fmt.Errorf("brief brain call returned nothing")
	}
	if err := s.store.SetDiaryEntry(ctx, day, "brief", brief); err != nil {
		return err
	}
	s.say(Notice{Title: "Morning brief", Body: brief, Place: "days", ID: day, Kind: "brief", Actions: noticeActions})
	return nil
}

// briefClosingWindow is how far back the brief looks for writing that says a task is finished.
const briefClosingWindow = 7 * 24 * time.Hour

// maxBriefsPerItem is how many morning briefs may name one action item.
const maxBriefsPerItem = 1

// owedItems returns the user's open action items the brief may name, high priority first and then oldest. An item qualifies if it was filed before today and fewer than maxBriefsPerItem briefs have gone out on later days.
func (s *Scheduler) owedItems(ctx context.Context, now time.Time) ([]memory.ActionItem, error) {
	open, err := s.store.OpenActionItems(ctx)
	if err != nil || len(open) == 0 {
		return nil, err
	}
	briefs, err := s.store.DiaryEntriesThrough(ctx, "brief", now.AddDate(0, 0, -1).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	today := db.DayStart(now)
	owed := slices.DeleteFunc(open, func(a memory.ActionItem) bool {
		filed, sent := a.Created.Local().Format(time.DateOnly), 0
		for _, b := range briefs {
			if b.Day > filed {
				sent++
			}
		}
		return !a.Created.Before(today) || sent >= maxBriefsPerItem
	})
	slices.SortStableFunc(owed, func(x, y memory.ActionItem) int {
		if c := priorityRank(x.Priority) - priorityRank(y.Priority); c != 0 {
			return c
		}
		return x.Raised.Compare(y.Raised)
	})
	return owed, nil
}

// priorityRank orders the priorities most-pressing first, for sorting.
func priorityRank(p string) int {
	switch p {
	case memory.PriorityHigh:
		return 0
	case memory.PriorityLow:
		return 2
	default:
		return 1
	}
}
