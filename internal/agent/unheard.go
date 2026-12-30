package agent

import (
	"sync"
	"time"

	"june/internal/audio"
)

const (
	// SpeechLevel is the loudness, on audio.PCMLevel's 0 to 1 scale, above which the microphone counts as hearing speech: an RMS of 500 out of 32768, where a quiet room reads a few tens and ordinary speech a couple of thousand.
	SpeechLevel = 500.0 / 32768 * 3

	// minUnheardSpeech is how much loud audio makes a question rather than a cough or a key press.
	minUnheardSpeech = 400 * time.Millisecond

	// speechGap is the longest pause inside one stretch of sound: the silence the server itself takes for the end of a turn.
	speechGap = silenceDurationMs * time.Millisecond

	// maxQuestion is the longest stretch that can be a question the server never got to; anything longer is the room. In 26 spoken lines on 2026-12-26 the longest ran 6.7 s.
	maxQuestion = 10 * time.Second

	// minLoudShare is how much of a stretch must be loud for it to be speech. Those lines were loud for 75% or more, and typing is loud only at each key.
	minLoudShare = 0.6

	// echoTail is how long after June was last audible the microphone can still be hearing her.
	echoTail = time.Second

	// unheardWindow is how long before a drop the speech may have ended and still be what the drop cut off. On 2026-12-26 the server's transcript came 1.2 to 3.8 s after the end of a line, so by then it had let the speech pass.
	unheardWindow = 4 * time.Second
)

// unheardSpeech measures the latest stretch of sound the microphone has sent, to tell whether a drop cut off a question the server never got to. It holds the sound of that stretch in memory only, so it can be sent again. audioSendLoop adds to it, and receiveLoop marks it heard when a transcript or a reply arrives.
type unheardSpeech struct {
	mu          sync.Mutex
	first, last time.Time
	loud        time.Duration
	heard       bool
	juneHeard   time.Time
	// recent is the latest sound sent, no more than maxQuestion of it, and bytes its length.
	recent [][]byte
	bytes  int
	// cutOff is the question the last drop cut off, for the next session.
	cutOff [][]byte
}

// keep adds a chunk to recent and drops the oldest past maxQuestion.
func (u *unheardSpeech) keep(pcm []byte) {
	u.recent, u.bytes = append(u.recent, pcm), u.bytes+len(pcm)
	for u.bytes > pcmBytes(maxQuestion) {
		u.bytes -= len(u.recent[0])
		u.recent = u.recent[1:]
	}
}

// pcmBytes is how many bytes of 24 kHz 16-bit audio last d.
func pcmBytes(d time.Duration) int { return int(d * 24000 / time.Second * 2) }

// add counts one chunk of 24 kHz 16-bit microphone audio. Input: the chunk, whether June is audible right now, and now.
func (u *unheardSpeech) add(pcm []byte, juneAudible bool, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if juneAudible {
		u.juneHeard = now
	}
	if now.Sub(u.juneHeard) < echoTail {
		u.recent, u.bytes = nil, 0
		return
	}
	u.keep(pcm)
	if audio.PCMLevel(pcm) < SpeechLevel {
		return
	}
	length := time.Duration(len(pcm)/2) * time.Second / 24000
	if now.Sub(u.last) > speechGap+length {
		u.first, u.loud, u.heard = now.Add(-length), 0, false
		// What came before is not part of the question, except the moment its first sound may have begun in.
		for u.bytes > len(pcm)+pcmBytes(prefixPaddingMs*time.Millisecond) {
			u.bytes -= len(u.recent[0])
			u.recent = u.recent[1:]
		}
	}
	u.loud += length
	u.last = now
}

// lastVoice is when the microphone last heard sound as loud as speech while June was silent, zero when it has heard none.
func (u *unheardSpeech) lastVoice() time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last
}

// markHeard records that the server has heard the current stretch, however much longer it goes on.
func (u *unheardSpeech) markHeard() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.heard = true
}

// take returns when the question a drop cut off ended, and moves its sound to cutOff. Input: the time of the drop. Output: false when the latest stretch was heard, is too short, too long or too broken up to be one, or ended too long before.
func (u *unheardSpeech) take(dropped time.Time) (time.Time, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	length := u.last.Sub(u.first)
	missed := !u.heard && u.loud >= minUnheardSpeech && length <= maxQuestion &&
		u.loud.Seconds() >= minLoudShare*length.Seconds() && dropped.Sub(u.last) <= unheardWindow
	ended := u.last
	u.cutOff = nil
	if missed {
		u.cutOff = u.recent
	}
	// The next session starts a stretch of its own.
	u.recent, u.bytes, u.last, u.heard = nil, 0, time.Time{}, true
	return ended, missed
}

// forget drops all the sound held.
func (u *unheardSpeech) forget() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.recent, u.bytes, u.cutOff = nil, 0, nil
}

// question returns the sound of the question the last drop cut off, once.
func (u *unheardSpeech) question() [][]byte {
	u.mu.Lock()
	defer u.mu.Unlock()
	q := u.cutOff
	u.cutOff = nil
	return q
}
