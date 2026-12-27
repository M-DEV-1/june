package audio

import (
	"slices"

	"github.com/jfreymuth/pulse"
)

// silentSink is the sink the audio server makes up when the computer has no sound output.
const silentSink = "auto_null"

// HasOutput reports whether something can be heard on this computer. It is false only when the sound server says there is no output: without one the window may still play by itself. The window asks before it plays a recording.
func HasOutput() bool {
	c, err := pulse.NewClient(pulse.ClientApplicationName("June"))
	if err != nil {
		return true
	}
	defer c.Close()
	sinks, err := c.ListSinks()
	return err != nil || slices.ContainsFunc(sinks, func(s *pulse.Sink) bool { return s.ID() != silentSink })
}
