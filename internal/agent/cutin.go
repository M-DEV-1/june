package agent

import (
	"sync"
	"time"

	"june/internal/audio"
)

// cutIn tells the user's voice from the room while June holds her tongue after an Interrupted, since their words only come once they have finished speaking.
type cutIn struct {
	mu    sync.Mutex
	until time.Time
	loud  time.Duration
}

// arm starts listening for a voice for bargeInHold.
func (c *cutIn) arm(now time.Time) {
	c.mu.Lock()
	c.until, c.loud = now.Add(bargeInHold), 0
	c.mu.Unlock()
}

func (c *cutIn) disarm() {
	c.mu.Lock()
	c.until = time.Time{}
	c.mu.Unlock()
}

// add counts one chunk of 24 kHz 16-bit microphone audio. Output: true once per arm, when enough of it has been loud to be somebody talking rather than a cough or a key press.
func (c *cutIn) add(pcm []byte, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !now.Before(c.until) || audio.PCMLevel(pcm) < speechLevel {
		return false
	}
	c.loud += time.Duration(len(pcm)/2) * time.Second / 24000
	if c.loud < minUnheardSpeech {
		return false
	}
	c.until = time.Time{}
	return true
}
