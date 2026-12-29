package agent

import (
	"context"
	"log/slog"
	"time"

	"june/internal/db"
)

// moments returns the latest set of remembered moments the dream wrote, or "" when there is none.
func (a *Agent) moments(ctx context.Context) string {
	sets, err := a.brain.DiaryEntriesThrough(ctx, db.MomentsKind, time.Now().Format(time.DateOnly))
	if err != nil {
		slog.Warn("moments fetch failed, continuing without them", "error", err)
	}
	if len(sets) == 0 {
		return ""
	}
	return sets[len(sets)-1].Content
}
