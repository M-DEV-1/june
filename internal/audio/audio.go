package audio

import (
	"context"
	"io"
	"time"
)

type Microphone interface {
	io.Closer
	// opens the mic, returns a channel of 16-bit PCM chunks (raw uncompressed audio, 2 bytes per sample, ~20-100ms per chunk)
	StartCapture(ctx context.Context) (<-chan []byte, error)
	// this is for the window's waveform
	CurrentAmplitude() float64
}

// What a MicReporter says about its microphone.
const (
	MicOK = "ok"
	// MicQuiet is a microphone so quiet that June is raising its sound 12 dB or more.
	MicQuiet = "quiet"
	// MicSilent is a microphone that has given no sound at all for micSilentAfter.
	MicSilent = "silent"
	// MicMuted is a microphone switched off in the computer's sound settings.
	MicMuted = "muted"
)

// MicReporter is a Microphone that can say why it may not be hearing the user. Only the Linux one does; the voice session asks for it by type assertion.
type MicReporter interface {
	// MicState returns one of the Mic constants above.
	MicState() string
}

type Speaker interface {
	io.Closer
	// play audio output through speaker
	Play(pcm []byte) error
	// clear the current audio buffer immediately (for interrupts)
	Flush()
	// Hold goes silent for d and then carries on where it stopped; Flush ends the silence at once.
	Hold(d time.Duration)
	// returns peak amp
	CurrentAmplitude() float64
}

// Drainer is a Speaker that can wait for what it has been given to finish playing. Play only queues, and Close and Flush both drop what is queued, so a caller that plays one line and closes has to wait in between. Both real speakers are Drainers, which each one's file checks at build time; it is kept out of Speaker so the fakes the agent and voice session tests play into do not need a method nothing there calls.
type Drainer interface {
	// Drain blocks until everything queued has been heard, ctx ends, or the speaker cannot play it, and returns nil only in the first case.
	Drain(ctx context.Context) error
}
