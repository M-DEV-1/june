//go:build linux

package audio

import "testing"

func TestMic_KeepsTheNewestSpeechWhenNobodyReads(t *testing.T) {
	m := &pulseMic{micChan: make(chan []byte, 3)}
	for i := range 5 {
		m.writeFn([]int16{int16(i)})
	}
	for want := 2; want < 5; want++ {
		if got := <-m.micChan; int(got[0]) != want {
			t.Fatalf("chunk %d came out, want %d", got[0], want)
		}
	}
}
