//go:build linux

package audio

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"testing"
)

const testChunk = 1200 // 50 ms at 24 kHz, what the capture callback delivers

// tone returns n samples of a sine whose RMS is rms, over a whole number of cycles so the RMS is exact.
func tone(n int, rms float64) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(math.Round(rms * math.Sqrt2 * math.Sin(2*math.Pi*float64(i)*100/float64(n))))
	}
	return out
}

func TestEchoGuard_MutesOnlyTheFirstSecondAfterOpen(t *testing.T) {
	g := newEchoGuard()
	for i := 0; i < 2*micOpenMuteSamples/testChunk; i++ {
		silenced := g.process(tone(testChunk, 3000), 0, 0)
		if want := i < micOpenMuteSamples/testChunk; silenced != want {
			t.Fatalf("chunk %d: silenced = %v, want %v", i, silenced, want)
		}
	}
}

func TestEchoGuard_SilencesChunksQuieterThanTheRatioToPlayback(t *testing.T) {
	for _, playback := range []float64{500, 2000, 8000, 20000} {
		for _, ratio := range []float64{0.01, 0.05, 0.1, 0.2, 0.24, 0.26, 0.5, 1, 3} {
			g := &echoGuard{}
			chunk := tone(testChunk, ratio*playback)
			silenced := g.process(chunk, playback, 0)
			if want := ratio <= echoRatio; silenced != want {
				t.Errorf("playback %.0f, mic at %.2f of it: silenced = %v, want %v", playback, ratio, silenced, want)
			}
			if silenced && sampleRMS(chunk) != 0 {
				t.Errorf("playback %.0f, mic at %.2f of it: silenced chunk still has sound", playback, ratio)
			}
		}
	}
}

func TestEchoGuard_ReferenceFadesAfterPlaybackStops(t *testing.T) {
	g := &echoGuard{}
	const playback = 10000.0
	g.process(tone(testChunk, playback), playback, 0)
	if !g.process(tone(testChunk, 0.1*playback), 0, 0) {
		t.Error("echo right after playback stopped was passed")
	}
	for i := 0; i < 20; i++ {
		g.process(tone(testChunk, 0), 0, 0)
	}
	if g.process(tone(testChunk, 0.1*playback), 0, 0) {
		t.Error("a quiet sound a second after playback stopped was still treated as echo")
	}
}

func TestTakePlaybackPeak_ReturnsTheLoudestWriteThenResets(t *testing.T) {
	takePlaybackPeak()
	for _, rms := range []float64{3, 5, 4} {
		notePlayback(rms)
	}
	if got := takePlaybackPeak(); got != 5 {
		t.Errorf("peak = %v, want 5", got)
	}
	if got := takePlaybackPeak(); got != 0 {
		t.Errorf("peak after taking = %v, want 0", got)
	}
}

// readReplay returns the chunks of testdata/echoguard_replay.s16 and the playback level beside each, by kind. The sound is the echo-cancelled mic as 24 kHz s16: 48 "echo" chunks recorded while the assistant spoke and nobody else did, then 24 "user" chunks of a person speaking with nothing playing. The text file has one line per chunk: its kind and the loudest playback RMS the speaker wrote in the 50 ms before it arrived.
func readReplay(t *testing.T) (chunks map[string][][]int16, playback map[string][]float64) {
	t.Helper()
	raw, err := os.ReadFile("testdata/echoguard_replay.s16")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/echoguard_replay.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	chunks, playback = map[string][][]int16{}, map[string][]float64{}
	for lines := bufio.NewScanner(f); lines.Scan(); raw = raw[2*testChunk:] {
		var kind string
		var level float64
		if _, err := fmt.Sscan(lines.Text(), &kind, &level); err != nil {
			t.Fatal(err)
		}
		chunk := make([]int16, testChunk)
		for i := range chunk {
			chunk[i] = int16(binary.LittleEndian.Uint16(raw[i*2:]))
		}
		chunks[kind], playback[kind] = append(chunks[kind], chunk), append(playback[kind], level)
	}
	return chunks, playback
}

func TestEchoGuard_RecordedSession(t *testing.T) {
	chunks, playback := readReplay(t)
	passed, lostSpeech := 0, 0
	echo, user := &echoGuard{}, &echoGuard{}
	for i, chunk := range chunks["echo"] {
		if !echo.process(chunk, playback["echo"][i], 0) {
			passed++
		}
	}
	for i, chunk := range chunks["user"] {
		hadSound := sampleRMS(chunk) != 0
		if user.process(chunk, playback["user"][i], 0) && hadSound {
			lostSpeech++
		}
	}
	if passed*10 > len(chunks["echo"]) {
		t.Errorf("echo chunks passed: %d of %d, want at most 10%%", passed, len(chunks["echo"]))
	}
	if lostSpeech != 0 {
		t.Errorf("%d speech chunks with sound were silenced while nothing was playing, want 0", lostSpeech)
	}
}

// The recorded person speaks over the recorded assistant after a quiet spell in the room, for each level their voice may have on the microphone. The echo stays as it was recorded.
func TestEchoGuard_HearsTheUserOverJune(t *testing.T) {
	const recorded = 183.0 // the median RMS of the recorded person
	for _, voice := range []float64{100, recorded, 360, 730, 2500} {
		chunks, playback := readReplay(t)
		over, alone := &echoGuard{}, &echoGuard{}
		for range 40 {
			over.process(tone(testChunk, 5), 0, voice)
			alone.process(tone(testChunk, 5), 0, voice)
		}
		speech, heard, echo := 0, 0, 0
		for i, june := range chunks["echo"] {
			said := append([]int16(nil), chunks["user"][i%len(chunks["user"])]...)
			for k := range said {
				said[k] = int16(math.Max(math.MinInt16, math.Min(math.MaxInt16, float64(said[k])*voice/recorded+float64(june[k]))))
			}
			loud := sampleRMS(said) > voiceShare*voice
			silenced := over.process(said, playback["echo"][i], voice)
			if loud {
				speech++
				if !silenced {
					heard++
				}
			}
			if !alone.process(june, playback["echo"][i], voice) {
				echo++
			}
		}
		t.Logf("voice %.0f: %d of %d chunks of speech heard, %d of %d of echo", voice, heard, speech, echo, len(chunks["echo"]))
		if heard*2 < speech {
			t.Errorf("voice %.0f: %d of %d chunks of speech over June were heard, want at least half", voice, heard, speech)
		}
		if echo*10 > len(chunks["echo"]) {
			t.Errorf("voice %.0f: %d of %d chunks of June's own voice passed, want at most 10%%", voice, echo, len(chunks["echo"]))
		}
	}
}
