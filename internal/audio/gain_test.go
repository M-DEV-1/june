package audio

import (
	"math"
	"testing"
)

// voiceTone returns one 50 ms chunk of a 200 Hz tone of the given RMS.
func voiceTone(rms float64) []int16 {
	out := make([]int16, 1200)
	for i := range out {
		out[i] = int16(math.Round(rms * math.Sqrt2 * math.Sin(2*math.Pi*200*float64(i)/24000)))
	}
	return out
}

// speak runs syllables of 300 ms with 100 ms of a quiet room between them, and returns the loudness of the last syllable.
func speak(g *micGain, rms float64, syllables int) (heard float64) {
	for range syllables {
		for i := range 8 {
			s := voiceTone(rms)
			if i < 2 {
				s = voiceTone(3)
			}
			g.process(s, true)
			heard = sampleRMS(s)
		}
	}
	return heard
}

func TestMicGain_BringsAQuietVoiceUp(t *testing.T) {
	for _, tc := range []struct{ rms, want float64 }{{40, 40 * maxMicGain}, {125, 125 * maxMicGain}, {200, speechTarget}, {1000, speechTarget}, {5000, 5000}} {
		if got := speak(&micGain{}, tc.rms, 1); math.Abs(got-tc.want) > 0.1*tc.want {
			t.Errorf("a voice at RMS %v came out at %.0f within its first 300 ms, want about %.0f", tc.rms, got, tc.want)
		}
	}
}

func TestMicGain_IsNotTaughtByWhatIsNotAVoiceNearby(t *testing.T) {
	for name, chunk := range map[string]func(i int) (rms float64, learn bool){
		"a far voice":     func(i int) (float64, bool) { return []float64{2, 12}[min(i%8/2, 1)], true },
		"a loud fan":      func(i int) (float64, bool) { return 150, true },
		"typing":          func(i int) (float64, bool) { return []float64{800, 10}[min(i%10, 1)], true },
		"June's own echo": func(i int) (float64, bool) { return []float64{200, 5}[min(i%8/6, 1)], false },
	} {
		g := &micGain{}
		for i := range 400 {
			rms, learn := chunk(i)
			g.process(voiceTone(rms), learn)
		}
		if g.gain() != 1 {
			t.Errorf("%s taught a gain of %.1f, want 1", name, g.gain())
		}
	}
	g := &micGain{}
	speak(g, 125, 5)
	far := voiceTone(minVoiceRMS - 1)
	g.process(far, true)
	// 500 is what the agent takes for speech (speechLevel in unheard.go).
	if got := sampleRMS(far); got >= 500 {
		t.Errorf("after a near voice, a sound too faint to be one came out at RMS %.0f, want below speech level", got)
	}
}

func TestMicGain_ACoughDoesNotLoseTheVoice(t *testing.T) {
	g := &micGain{}
	speak(g, 125, 5)
	for range 5 {
		g.process(voiceTone(5000), true)
	}
	if g.gain() < 0.5*maxMicGain {
		t.Errorf("a 250 ms cough took the gain to %.1f, want at least half of %v left", g.gain(), maxMicGain)
	}
	if got := speak(g, 125, 2); got < 0.9*125*maxMicGain {
		t.Errorf("after two more syllables the voice came out at RMS %.0f, want %v again", got, 125*maxMicGain)
	}
}

func TestMicGain_NothingClips(t *testing.T) {
	for _, loud := range []float64{500, 3000, 10000, 20000} {
		g := &micGain{}
		speak(g, 125, 5)
		raw := voiceTone(loud)
		// A click on top of the tone, four times its RMS where that fits.
		raw[600] = int16(math.Min(4*loud, math.MaxInt16))
		got := append([]int16(nil), raw...)
		g.process(got, false)
		if rms := sampleRMS(got); rms > 1.01*math.Max(2*speechTarget, sampleRMS(raw)) {
			t.Errorf("a sound at RMS %v came out at %.0f, louder than twice an ordinary voice", loud, rms)
		}
		for i := range got {
			if raw[i] != math.MaxInt16 && (got[i] == math.MaxInt16 || got[i] == math.MinInt16) || raw[i] > 0 != (got[i] > 0) {
				t.Fatalf("a sound at RMS %v clips at sample %d: %d became %d", loud, i, raw[i], got[i])
			}
		}
	}
}
