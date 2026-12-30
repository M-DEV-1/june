package tracker

import (
	"context"
	"testing"
	"time"
)

func TestCaptureReadAcrossAPauseIsNotStored(t *testing.T) {
	for name, during := range map[string]func(*Daemon){
		"paused":             (*Daemon).Pause,
		"paused and resumed": func(d *Daemon) { d.Pause(); d.Resume() },
	} {
		events := make(chan Activity, 1)
		d := NewDaemon(nil, time.Second, time.Second, nil, events)
		d.captureAndEmit(context.Background(), Activity{App: "editor"}, func(Activity) captureOut {
			during(d)
			return captureOut{text: "secret"}
		}, false)
		for d.capturing.Load() {
			time.Sleep(time.Millisecond)
		}
		if len(events) != 0 {
			t.Errorf("%s: stored %q", name, (<-events).ScreenText)
		}

		d.meetingEvery = time.Millisecond
		d.meeting = func() (string, string, string, bool) {
			d.Resume()
			during(d)
			return "meet", "call", "secret", true
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		d.watchMeetingWindow(ctx)
		cancel()
		if len(events) != 0 {
			t.Errorf("%s: stored the call's %q", name, (<-events).ScreenText)
		}
	}
}
