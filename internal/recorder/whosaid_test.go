package recorder

import (
	"encoding/binary"
	"math"
	"math/rand"
	"slices"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testSeconds = 40
	testBlock   = 4 // seconds one side speaks before the other does
)

// speech makes a noise that rises and falls in syllables during every other block, starting with the first block or the second. Output: the samples, from -1 to 1.
func speech(rng *rand.Rand, first int) []float64 {
	out := make([]float64, testSeconds*sampleRate)
	level := 0.0
	for i := range out {
		if i%(sampleRate/8) == 0 {
			level = 0.02 + 0.2*rng.Float64()
		}
		if i/(testBlock*sampleRate)%2 == first && i%(testBlock*sampleRate) < (testBlock-1)*sampleRate {
			out[i] = level * rng.NormFloat64()
		}
	}
	return out
}

// throughRoom is a sound heard again shift samples later, quieter by a factor and smeared by the room's reverberation.
func throughRoom(rng *rand.Rand, in []float64, shift int, factor float64) []float64 {
	out := make([]float64, len(in))
	for range 40 {
		delay := rng.Intn(sampleRate / 10)
		gain := factor * rng.NormFloat64() / 6 * math.Pow(10, -float64(delay)/float64(sampleRate/10))
		for i := max(0, shift+delay); i < len(out); i++ {
			out[i] += gain * in[i-shift-delay]
		}
	}
	return out
}

func writeSamples(t *testing.T, path string, tracks ...[]float64) {
	t.Helper()
	w, err := newWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 2*len(tracks[0]))
	for i := range tracks[0] {
		sum := 0.0
		for _, track := range tracks {
			sum += track[i]
		}
		binary.LittleEndian.PutUint16(raw[2*i:], uint16(int16(max(-1, min(1, sum))*32767)))
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// heard is the share of the frames where a voice speaks in track that still have sound in the file.
func heard(t *testing.T, path string, track []float64) float64 {
	t.Helper()
	levels, err := loudness(path)
	if err != nil {
		t.Fatal(err)
	}
	spoken, kept := 0, 0
	for i := range levels {
		if track[i*frameLen] == 0 {
			continue
		}
		spoken++
		if levels[i] > -90 {
			kept++
		}
	}
	return float64(kept) / float64(spoken)
}

// Whatever the echo's loudness and delay, the call goes from the microphone's copy and the user stays; with no echo nothing goes; and when both files are one stream only the microphone's stays.
func TestSeparateSides(t *testing.T) {
	for seed := range int64(6) {
		rng := rand.New(rand.NewSource(seed))
		own, call, hiss := speech(rng, 0), speech(rng, 1), make([]float64, testSeconds*sampleRate)
		for i := range hiss {
			hiss[i] = 0.0005 * rng.NormFloat64()
		}
		shift := rng.Intn(2 * sampleRate)
		dir := t.TempDir()
		path := func(name string) string { return filepath.Join(dir, name) }
		check := func(what string, got, low, high float64) {
			if got < low || got > high {
				t.Errorf("seed %d: %s: %.2f of the speech is left, want %.2f to %.2f", seed, what, got, low, high)
			}
		}
		separate := func() {
			if _, err := separateSides(path("mic.wav"), path("system.wav"), path("mic-out.wav"), path("system-out.wav")); err != nil {
				t.Fatal(err)
			}
		}

		echo := throughRoom(rng, call, shift, 0.05+0.4*rng.Float64())
		echoed := make([]float64, len(call))
		copy(echoed[shift:], call)
		writeSamples(t, path("system.wav"), call)
		writeSamples(t, path("mic.wav"), echo, hiss)
		separate()
		check("echo alone in the microphone", heard(t, path("mic-out.wav"), echoed), 0, 0.1)

		writeSamples(t, path("mic.wav"), own, echo, hiss)
		separate()
		check("user over an echo", heard(t, path("mic-out.wav"), own), 0.95, 1)
		check("call", heard(t, path("system-out.wav"), call), 1, 1)

		writeSamples(t, path("mic.wav"), own, hiss)
		separate()
		check("user with a headset", heard(t, path("mic-out.wav"), own), 1, 1)

		late := append(append([]float64{}, own[shift:]...), make([]float64, shift)...)
		writeSamples(t, path("system.wav"), late)
		separate()
		check("microphone copied into the call's file", heard(t, path("mic-out.wav"), own), 1, 1)
		check("copy of the microphone", heard(t, path("system-out.wav"), late), 0, 0)
	}
}

// One voice near the microphone is the user; with more, no line is.
func TestMarkRoom(t *testing.T) {
	turns := []diarTurn{{End: 5 * time.Second}, {Start: 5 * time.Second, End: 9 * time.Second}}
	line := func() []Segment { return []Segment{{End: 9 * time.Second, Speaker: speakerMe, Text: "One. Two."}} }
	for _, one := range [][]diarTurn{nil, turns} {
		if got := assignSpeakers(markRoom(line(), one, true), one); len(got) != 1 || got[0].Speaker != speakerMe {
			t.Errorf("one voice: %v", got)
		}
	}
	stray := []diarTurn{{End: 20 * time.Second}, {Start: 20 * time.Second, End: 22 * time.Second, Speaker: 1}}
	mine := []Segment{{End: 9 * time.Second, Speaker: speakerMe}, {Start: 20 * time.Second, End: 22 * time.Second, Speaker: speakerMe}}
	if got := markRoom(slices.Clone(mine), stray, true); got[0].Speaker != speakerMe || got[1].Speaker != speakerRoom {
		t.Errorf("a stray voice: %v", got)
	}
	if got := markRoom(mine, stray, false); got[0].Speaker != speakerRoom {
		t.Errorf("a room where one person talks most: %v", got)
	}
	turns[1].Speaker = 1
	got := assignSpeakers(markRoom(line(), turns, true), turns)
	if len(got) != 2 || got[0].Speaker != "room:S1" || got[1].Speaker != "room:S2" {
		t.Errorf("two voices: %v", got)
	}
}

// Whatever the turns, the words that come out are the words that went in less the true doubles: a line whose sound was cut from its own side, said by the other side at that moment.
func TestDropDoubles(t *testing.T) {
	vocabulary := []string{"we", "ship", "the", "build", "on", "friday", "yes"}
	for seed := range int64(200) {
		rng := rand.New(rand.NewSource(seed))
		var mine, theirs []Segment
		raw, cut := make([]float64, 100*framesPerSec), make([]float64, 100*framesPerSec)
		want := 0
		for i := range 10 {
			at := time.Duration(i) * 10 * time.Second
			words := make([]string, 1+rng.Intn(5))
			for j := range words {
				words[j] = vocabulary[rng.Intn(len(vocabulary))]
			}
			text := strings.Join(words, " ")
			echo, silent := rng.Intn(2) == 0, rng.Intn(2) == 0
			mine = append(mine, Segment{Start: at, End: at + 5*time.Second, Speaker: speakerMe, Text: text})
			said := "something else entirely"
			if echo {
				said = "So " + text + ", then."
			}
			theirs = append(theirs, Segment{Start: at + time.Second, End: at + 6*time.Second, Speaker: speakerCall, Text: said})
			for f := i * 10 * framesPerSec; f < (i*10+10)*framesPerSec; f++ {
				raw[f], cut[f] = -20, -20
				if silent {
					cut[f] = -100
				}
			}
			if !echo || !silent {
				want += len(words)
			}
		}
		got := 0
		for _, line := range dropDoubles(mine, theirs, raw, cut, 0, speakerRoom) {
			got += len(wordsOf(line.Text))
		}
		if got != want {
			t.Fatalf("seed %d: %d words are left, want %d", seed, got, want)
		}
	}
}

// Faint noise left in a cut line does not keep it, a word heard a little differently is still the same, and other words are not.
func TestDropDoubles_Noise(t *testing.T) {
	raw, cut := make([]float64, 600), make([]float64, 600)
	for i := range raw {
		raw[i], cut[i] = -55, -55
		if i >= 100 && i < 300 {
			raw[i], cut[i] = -30, -100
		}
	}
	line := Segment{End: 6 * time.Second, Speaker: speakerMe, Text: "we ship on friday"}
	for said, want := range map[string]int{"We shipped on Friday.": 0, "we meet on monday": 1} {
		other := []Segment{{End: 6 * time.Second, Speaker: speakerCall, Text: said}}
		if got := dropDoubles([]Segment{line}, other, raw, cut, 0, speakerRoom); len(got) != want {
			t.Errorf("%q: %v", said, got)
		}
	}
}
