package agent

import (
	"encoding/binary"
	"math"
	"testing"
)

// Each step makes the voice quieter, and a sharp tone loses more than a low one.
func TestSoftVoice_TakesMoreOffTheSharpPart(t *testing.T) {
	level := func(v *softVoice, hz float64) float64 {
		pcm := make([]byte, 9600)
		for i := range len(pcm) / 2 {
			binary.LittleEndian.PutUint16(pcm[2*i:], uint16(int16(20000*math.Sin(2*math.Pi*hz*float64(i)/24000))))
		}
		sum, out := 0.0, v.apply(pcm)
		for i := 0; i < len(out); i += 2 {
			x := float64(int16(binary.LittleEndian.Uint16(out[i:])))
			sum += x * x
		}
		return 10 * math.Log10(sum)
	}
	kept := -1
	v := softVoice{save: func(steps int) { kept = steps }}
	low, high := level(&v, 200), level(&v, 5000)
	for range maxSoftness {
		v.step("softer")
		l, h := level(&v, 200), level(&v, 5000)
		if l >= low-2 || h >= high-4 || high-h <= low-l {
			t.Errorf("a step took %.1f dB off the low tone and %.1f off the sharp one", low-l, high-h)
		}
		low, high = l, h
	}
	v.step("softer")
	if l := level(&v, 200); math.Abs(l-low) > 0.1 {
		t.Error("the voice went on getting softer past its last step")
	}
	if kept != maxSoftness {
		t.Errorf("kept %d steps for the next talk, want %d", kept, maxSoftness)
	}
	v.step("normal")
	if pcm := []byte{1, 2}; &v.apply(pcm)[0] != &pcm[0] {
		t.Error("a voice back to normal is still changed")
	}
}
