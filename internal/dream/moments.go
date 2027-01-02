package dream

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"

	"june/internal/db"
	"june/internal/util"
)

const (
	// momentsDays is how far back the moments call reads the diary.
	momentsDays = 60
	// momentsPastSets is how many earlier sets the call is shown so it does not repeat them.
	momentsPastSets = 3
	// A reply line outside these lengths, or past the line cap, is not a moment and is dropped.
	minMomentLen = 20
	maxMomentLen = 300
	maxMoments   = 24
)

var listMark = regexp.MustCompile(`^(?:[-*•]|\d{1,2}[.)])\s+`)

// momentsStage writes a new set of moments when the diary has days newer than the last set, stored under the newest diary day it read.
func (r *Runner) momentsStage(ctx context.Context, night string) error {
	r.momentsTried = night
	days, err := r.store.DiaryDays(ctx, nightMinus(night, momentsDays), night)
	if err != nil || len(days) == 0 {
		return err
	}
	sets, err := r.store.DiaryEntriesThrough(ctx, db.MomentsKind, night)
	if err != nil {
		return err
	}
	newest := days[len(days)-1].Day
	if len(sets) > 0 && newest <= sets[len(sets)-1].Day {
		return nil
	}
	reply, err := r.ask(ctx, night, db.MomentsKind, momentsPrompt(sets[max(0, len(sets)-momentsPastSets):], days))
	if err != nil {
		return err
	}
	kept := parseMoments(reply)
	if kept == "" {
		return fmt.Errorf("the moments reply held no usable line")
	}
	return r.store.SetDiaryEntry(ctx, newest, db.MomentsKind, kept)
}

// firstMoments makes the first set on an idle tick after the night is already finished, so it does not wait for the next night.
func (r *Runner) firstMoments(ctx context.Context, night string) {
	sets, err := r.store.DiaryEntriesThrough(ctx, db.MomentsKind, night)
	if err == nil && len(sets) == 0 {
		err = r.momentsStage(ctx, night)
	}
	r.momentsTried = night
	if err != nil {
		slog.Warn("dreaming: could not write the first moments", "night", night, "error", err)
	}
}

// parseMoments keeps the reply's lines that are the length of a moment, without list marks or headings.
func parseMoments(reply string) string {
	var kept []string
	for _, line := range strings.Split(reply, "\n") {
		line = listMark.ReplaceAllString(strings.TrimSpace(line), "")
		n := utf8.RuneCountInString(line)
		if n < minMomentLen || n > maxMomentLen || strings.HasSuffix(line, ":") || strings.HasPrefix(line, "#") {
			continue
		}
		if kept = append(kept, line); len(kept) == maxMoments {
			break
		}
	}
	return strings.Join(kept, "\n")
}

// momentsPrompt puts the instruction before the earlier sets and the diary, both fenced as data.
func momentsPrompt(past []db.DiaryDay, days []db.DiaryDay) string {
	var b strings.Builder
	b.WriteString(momentsInstruction)
	if len(past) > 0 {
		var p strings.Builder
		for _, s := range past {
			p.WriteString(s.Content + "\n")
		}
		b.WriteString("\n\n--- Already brought up lately; at most half may stay, the rest must be new ---\n" + util.Quote(p.String()))
	}
	var d strings.Builder
	for _, day := range days {
		fmt.Fprintf(&d, "%s %s\n\n", day.Day, day.Content)
	}
	b.WriteString("\n\n--- The diary ---\n" + util.Quote(d.String()))
	return b.String()
}
