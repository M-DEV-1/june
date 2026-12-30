package agent

import (
	"testing"
	"time"
)

// The wait for June's first sound counts from the last loud sound on the microphone, not from when its words were written down, and a voice from before the last turn ended counts for nothing.
func TestTurnClockCountsFromTheVoiceOnTheMicrophone(t *testing.T) {
	loud := make([]byte, 4800)
	for i := 1; i < len(loud); i += 2 {
		loud[i] = 0x20
	}
	var u unheardSpeech
	var c turnClock
	start := time.Now()
	u.add(loud, false, start)
	u.add(make([]byte, 4800), false, start.Add(500*time.Millisecond))
	// June is audible, so this loud chunk is not the owner.
	u.add(loud, true, start.Add(700*time.Millisecond))
	c.userSpoke(u.lastVoice())
	if d, ok := c.firstSound(start.Add(800 * time.Millisecond)); !ok || d != 800*time.Millisecond {
		t.Errorf("first sound after %v (%v), want 800ms", d, ok)
	}
	c.turnDone(start.Add(time.Second))
	c.userSpoke(u.lastVoice())
	if d, ok := c.firstSound(start.Add(3 * time.Second)); ok {
		t.Errorf("an old voice gave %v", d)
	}
}
