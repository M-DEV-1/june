package audio

import (
	"testing"
	"time"
)

func TestHoldIsSilentThenCarriesOnWhereItStopped(t *testing.T) {
	s := &pulseSpeaker{chunks: make(chan []byte, 4)}
	s.Play([]byte{1, 0, 2, 0, 3, 0, 4, 0})
	read := func() [2]int16 {
		var out [2]int16
		s.readFn(out[:])
		return out
	}
	if got := read(); got != [2]int16{1, 2} {
		t.Fatalf("before the hold: %v", got)
	}
	s.Hold(time.Hour)
	if got := read(); got != [2]int16{} {
		t.Fatalf("during the hold: %v", got)
	}
	s.Hold(0)
	if got := read(); got != [2]int16{3, 4} {
		t.Fatalf("after the hold: %v", got)
	}
	s.Hold(time.Hour)
	s.Flush()
	s.Play([]byte{5, 0, 6, 0})
	if got := read(); got != [2]int16{5, 6} {
		t.Fatalf("a flush must end the hold: %v", got)
	}
}
