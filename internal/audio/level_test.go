package audio

import "testing"

func TestPCMLevelRisesWithAmplitudeAndStaysInRange(t *testing.T) {
	last := -1.0
	for _, amp := range []int16{0, 500, 4000, 32767} {
		got := PCMLevel([]byte{byte(amp), byte(amp >> 8), byte(amp), byte(amp >> 8)})
		if got <= last && got != 1 || got < 0 || got > 1 {
			t.Fatalf("PCMLevel at amplitude %d = %v, after %v", amp, got, last)
		}
		last = got
	}
	if PCMLevel(nil) != 0 {
		t.Fatal("no samples must read as silence")
	}
}
