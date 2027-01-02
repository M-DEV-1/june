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
	// last is when the latest loud chunk came.
	last time.Time
}

// What a chunk of sound says about who made it.
const (
	cutInNo = iota
	cutInMaybe
	cutInSure
)

// arm starts listening for a voice for bargeInHold.
func (c *cutIn) arm(now time.Time) {
	c.mu.Lock()
	c.until, c.loud = now.Add(bargeInHold), 0
	c.mu.Unlock()
}

// heard ends the wait because words were made out. Output: whether June was waiting for a sign of the user.
func (c *cutIn) heard(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := now.Before(c.until)
	c.until = time.Time{}
	return waiting
}

func (c *cutIn) disarm() {
	c.mu.Lock()
	c.until = time.Time{}
	c.mu.Unlock()
}

// add counts one chunk of 24 kHz 16-bit microphone audio. Output: cutInMaybe for a loud one, and cutInSure once per arm, when enough of them were loud to be somebody talking rather than a cough or a key press.
func (c *cutIn) add(pcm []byte, now time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !now.Before(c.until) || audio.PCMLevel(pcm) < SpeechLevel {
		return cutInNo
	}
	// Sounds this far apart are key presses or knocks, and do not add up to a voice.
	if now.Sub(c.last) > speechGap {
		c.loud = 0
	}
	c.last = now
	c.loud += time.Duration(len(pcm)/2) * time.Second / 24000
	if c.loud < minUnheardSpeech {
		// Only sound that goes on keeps June waiting.
		if c.loud > time.Duration(len(pcm)/2)*time.Second/24000 {
			c.until = now.Add(bargeInHold)
			return cutInMaybe
		}
		return cutInNo
	}
	c.until = time.Time{}
	return cutInSure
}
