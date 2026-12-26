package agent

import (
	"sync"
	"time"

	"june/internal/audio"
)

const (
	// speechLevel is the loudness, on audio.PCMLevel's 0 to 1 scale, above which the microphone counts as hearing speech: an RMS of 500 out of 32768, where a quiet room reads a few tens and ordinary speech a couple of thousand.
	speechLevel = 500.0 / 32768 * 3

	// minUnheardSpeech is how much loud audio makes a question rather than a cough or a key press.
	minUnheardSpeech = 400 * time.Millisecond

	// speechGap is the longest pause inside one stretch of speech.
	speechGap = 2 * time.Second

	// echoTail is how long after June was last audible the microphone can still be hearing her.
	echoTail = time.Second

	// unheardWindow is how long before a drop the speech may have ended and still be what the drop cut off. Speech the server let pass for longer was not meant for June.
	unheardWindow = 5 * time.Second
)

// unheardSpeech measures the speech the microphone has sent that the server has shown no sign of hearing. It keeps times and lengths only, never audio. audioSendLoop adds to it, and receiveLoop clears it when a transcript or a reply arrives.
type unheardSpeech struct {
	mu        sync.Mutex
	spoken    time.Duration
	last      time.Time
	juneHeard time.Time
}

// add counts one chunk of 24 kHz 16-bit microphone audio. Input: the chunk, whether June is audible right now, and now.
func (u *unheardSpeech) add(pcm []byte, juneAudible bool, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if juneAudible {
		u.juneHeard = now
	}
	if now.Sub(u.juneHeard) < echoTail || audio.PCMLevel(pcm) < speechLevel {
		return
	}
	if now.Sub(u.last) > speechGap {
		u.spoken = 0
	}
	u.spoken += time.Duration(len(pcm)/2) * time.Second / 24000
	u.last = now
}

// clear forgets the speech so far, because the server has heard it.
func (u *unheardSpeech) clear() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.spoken = 0
}

// take returns when the speech a drop cut off ended, and forgets it. Input: the time of the drop. Output: false when there was too little speech, or it ended too long before.
func (u *unheardSpeech) take(dropped time.Time) (time.Time, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	missed := u.spoken >= minUnheardSpeech && dropped.Sub(u.last) <= unheardWindow
	u.spoken = 0
	return u.last, missed
}
