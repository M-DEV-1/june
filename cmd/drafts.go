package cmd

import (
	"context"

	"june/internal/actjob"
	"june/internal/inbox"
)

// tellDrafts passes on the events that end the sending of a draft: the job ended, asked something, or was held by a pause, after which the owner has to press Send again.
func tellDrafts(ctx context.Context, drafts *inbox.Service, ev actjob.Event) {
	switch ev.Kind {
	case "question", "done":
	case "paused":
		ev.Text = "June or this job was paused before it went out. Press Send again when you want it sent."
	default:
		return
	}
	drafts.JobMoved(ctx, ev.Job, ev.State == actjob.Done, ev.Text)
}
