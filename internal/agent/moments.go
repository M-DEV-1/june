package agent

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"june/internal/db"
)

// moments returns the latest set of remembered moments the dream wrote, after the day of the diary it was written from, or "" when there is none.
func (a *Agent) moments(ctx context.Context) string {
	sets, err := a.brain.DiaryEntriesThrough(ctx, db.MomentsKind, time.Now().Format(time.DateOnly))
	if err != nil {
		slog.Warn("moments fetch failed, continuing without them", "error", err)
	}
	if len(sets) == 0 {
		return ""
	}
	last := sets[len(sets)-1]
	return fmt.Sprintf("(Written from their diary up to %s, so \"yesterday\" and the like count from that day.)\n%s", last.Day, last.Content)
}
