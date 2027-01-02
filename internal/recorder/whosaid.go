package recorder

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Loudness is compared in frames of 10 ms, and the two files are lined up afresh for every chunk because a dropped buffer moves them apart.
const (
	frameLen     = sampleRate / 100
	framesPerSec = sampleRate / frameLen
	chunkFrames  = 60 * framesPerSec
	maxShift     = 3 * framesPerSec
)

// What counts as sound, as an echo and as a copy.
const (
	// soundLevel is the loudness in dB below which a frame of the call is silence.
	soundLevel = -60.0
	// minCallSound is the least sound a chunk of the call needs before it can be lined up with the microphone.
	minCallSound = 2 * framesPerSec
	// echoMatch is how closely the microphone's loudness must follow the call's for the call to be audible in it.
	echoMatch = 0.4
	// copyMatch is how closely the samples themselves must match for both files to hold one stream; a room changes a loudspeaker's sound far more than this.
	copyMatch = 0.95
	// ownMargin is how many dB above the expected echo the microphone must be for somebody near it to be speaking.
	ownMargin = 6.0
	// echoFade is how many dB a room's echo fades in one frame.
	echoFade = 0.75
	// speechPad is how many frames around a stretch of speech are averaged and kept with it.
	speechPad = framesPerSec / 5
)

// separateSides writes copies of the two recordings in which each voice is heard in one file only. Input: the paths of the microphone's and the call's WAV and of the two copies to write. Output: the loudness of the microphone, its copy, the call and its copy, and an error if a file could not be read or written.
// The copies are what the voices are split on and what dropDoubles takes as evidence, never what is transcribed.
// The microphone goes silent where all it holds is the call coming out of the speakers, and the call goes silent where it is a copy of the microphone.
func separateSides(micPath, callPath, micOut, callOut string) (levels [4][]float64, err error) {
	mic, err := loudness(micPath)
	if err != nil {
		return levels, err
	}
	call, err := loudness(callPath)
	if err != nil {
		return levels, err
	}
	echo, copied, err := findEcho(micPath, callPath, mic, call)
	if err != nil {
		return levels, err
	}
	if err := copyWithout(micPath, micOut, echo); err != nil {
		return levels, err
	}
	levels = [4][]float64{mic, silenced(mic, echo), call, silenced(call, copied)}
	return levels, copyWithout(callPath, callOut, copied)
}

// silenced returns the levels with the marked frames at the level of pure silence.
func silenced(levels []float64, mark []bool) []float64 {
	out := slices.Clone(levels)
	for i := range out {
		if i < len(mark) && mark[i] {
			out[i] = -100
		}
	}
	return out
}

// dropDoubles settles the lines of one side that lost more than half their sound's power to the cut, which are the ones that may belong to the other side. Input: the side's lines, the other side's lines, the loudness of this side's recording and of its cut copy, when this side started, and the label of a line nobody can be named for.
// Output: the lines without those the other side says at the same moment; the rest of the cut ones stay, under that label.
func dropDoubles(lines, other []Segment, raw, cut []float64, offset time.Duration, unnamed string) []Segment {
	var out []Segment
	for _, line := range lines {
		from := max(0, int((line.Start-offset)*framesPerSec/time.Second))
		to := min(len(raw), len(cut), int((line.End-offset)*framesPerSec/time.Second))
		if line.Speaker != speakerUnheard && from < to && mostlyCut(raw[from:to], cut[from:to]) {
			if saidBy(other, line) {
				continue
			}
			line.Speaker = unnamed
		}
		out = append(out, line)
	}
	return out
}

// mostlyCut reports whether more than half the power of the sounding frames was cut, so that faint noise left behind does not count.
func mostlyCut(raw, cut []float64) bool {
	var all, gone float64
	for i, v := range raw {
		if v > soundLevel {
			p := math.Pow(10, v/10)
			all += p
			if cut[i] <= soundLevel {
				gone += p
			}
		}
	}
	return gone > all/2
}

// saidBy reports whether the lines that overlap this one in time hold its words in its order, allowing one word in five to be heard differently.
func saidBy(other []Segment, line Segment) bool {
	var said []string
	for _, o := range other {
		if o.Speaker != speakerUnheard && o.Start < line.End && o.End > line.Start {
			said = append(said, wordsOf(o.Text)...)
		}
	}
	words := wordsOf(line.Text)
	for at := 0; len(words) > 0 && at+len(words) <= len(said); at++ {
		differ := 0
		for i, w := range words {
			if !alike(w, said[at+i]) {
				differ++
			}
		}
		if differ <= len(words)/5 {
			return true
		}
	}
	return false
}

// alike reports whether two words are the same, or one of four letters or more begins the other, as "ship" does "shipped".
func alike(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return a == b || len(a) >= 4 && strings.HasPrefix(b, a)
}

// wordsOf splits text into lower-case words without punctuation, in any script.
func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
}

// loudness returns the level in dB of every frame of a WAV, taken from the difference between neighbouring samples so that rumble does not count.
func loudness(path string) ([]float64, error) {
	var levels []float64
	last := 0.0
	err := eachFrame(path, func(frame []byte) error {
		sum := 0.0
		for i := 0; i+1 < len(frame); i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(frame[i:]))) / 32768
			sum += (v - last) * (v - last)
			last = v
		}
		levels = append(levels, 10*math.Log10(sum/frameLen+1e-10))
		return nil
	})
	return levels, err
}

// eachFrame calls do with the bytes of each frame of a WAV in turn; the last one may be short.
func eachFrame(path string, do func(frame []byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<16)
	if _, err := r.Discard(wavHeaderSize); err != nil {
		return nil
	}
	frame := make([]byte, frameLen*2)
	for {
		n, err := io.ReadFull(r, frame)
		if n > 0 {
			if err := do(frame[:n]); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// copyWithout copies a WAV with the frames marked in silent zeroed.
func copyWithout(from, to string, silent []bool) error {
	out, err := newWAV(to)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(out, 1<<16)
	i := 0
	err = eachFrame(from, func(frame []byte) error {
		if i < len(silent) && silent[i] {
			clear(frame)
		}
		i++
		_, err := w.Write(frame)
		return err
	})
	return errors.Join(err, w.Flush(), out.Close())
}

// findEcho marks the microphone frames that hold nothing but the call, and the call frames that are a copy of the microphone. Input: the two WAVs and their loudness. Output: one mark per frame of each file.
func findEcho(micPath, callPath string, mic, call []float64) (echo, copied []bool, err error) {
	echo, copied = make([]bool, len(mic)), make([]bool, len(call))
	expected := make([]float64, len(mic))
	for i := range expected {
		expected[i] = math.Inf(-1)
	}
	for from := 0; from < len(call); from += chunkFrames {
		to := min(from+chunkFrames, len(call))
		shift, match := lineUp(mic, call, from, to)
		if match < echoMatch {
			continue
		}
		same, err := sameStream(micPath, callPath, call, from, to, shift)
		if err != nil {
			return nil, nil, err
		}
		if same {
			for i := from; i < to; i++ {
				copied[i] = true
			}
			continue
		}
		drop := levelDrop(mic, call, from, to, shift)
		for i := from; i < to; i++ {
			if j := i + shift; j >= 0 && j < len(mic) && call[i] > soundLevel {
				expected[j] = call[i] + drop
			}
		}
	}
	for i := 1; i < len(expected); i++ {
		expected[i] = max(expected[i], expected[i-1]-echoFade)
	}
	markEcho(echo, mic, expected)
	return echo, copied, nil
}

// lineUp finds how many frames later the microphone hears what the call plays between two frames. Output: that shift, and how closely the two loudnesses follow each other at it, from 0 to 1.
// Only the frames in and just around the call's sound are compared, so what is said near the microphone while the call is silent does not hide the match.
func lineUp(mic, call []float64, from, to int) (shift int, match float64) {
	var frames []int
	sound, next := 0, from
	for i := from; i < to; i++ {
		if call[i] <= soundLevel {
			continue
		}
		sound++
		for next = max(next, i-speechPad); next < min(to, i+speechPad+1); next++ {
			frames = append(frames, next)
		}
	}
	if sound < minCallSound {
		return 0, 0
	}
	for s := -maxShift; s <= maxShift; s++ {
		if m := follows(mic, call, frames, s); m > match {
			shift, match = s, m
		}
	}
	return shift, match
}

// follows is Pearson's correlation of the call's loudness on the given frames with the microphone's shift frames later, 0 when either is constant. Both are floored at soundLevel, so noise under it does not count.
func follows(mic, call []float64, frames []int, shift int) float64 {
	var n, sx, sy, sxx, syy, sxy float64
	for _, i := range frames {
		if i+shift < 0 || i+shift >= len(mic) {
			continue
		}
		x, y := max(mic[i+shift], soundLevel), max(call[i], soundLevel)
		n, sx, sy, sxx, syy, sxy = n+1, sx+x, sy+y, sxx+x*x, syy+y*y, sxy+x*y
	}
	spread := (n*sxx - sx*sx) * (n*syy - sy*sy)
	if spread <= 0 {
		return 0
	}
	return (n*sxy - sx*sy) / math.Sqrt(spread)
}

// levelDrop is how much quieter the call is in the microphone than in its own file, in dB: the middle value over the frames where the call has sound.
func levelDrop(mic, call []float64, from, to, shift int) float64 {
	var drops []float64
	for i := from; i < to; i++ {
		if j := i + shift; j >= 0 && j < len(mic) && call[i] > soundLevel {
			drops = append(drops, mic[j]-call[i])
		}
	}
	slices.Sort(drops)
	return drops[len(drops)/2]
}

// markEcho sets echo for every frame where the microphone is no louder than the expected echo allows, averaged over the frames around it.
func markEcho(echo []bool, mic, expected []float64) {
	heard, played := runningPower(mic), runningPower(expected)
	margin := math.Pow(10, ownMargin/10)
	for i := range echo {
		echo[i] = played(i) > 0
	}
	for i := range echo {
		if heard(i) > margin*played(i) {
			for j := max(0, i-speechPad); j <= min(len(echo)-1, i+speechPad); j++ {
				echo[j] = false
			}
		}
	}
}

// runningPower returns a function giving the total power of the frames within speechPad of a frame.
func runningPower(levels []float64) func(i int) float64 {
	sums := make([]float64, len(levels)+1)
	for i, v := range levels {
		sums[i+1] = sums[i] + math.Pow(10, v/10)
	}
	return func(i int) float64 {
		return sums[min(len(levels), i+speechPad+1)] - sums[max(0, i-speechPad)]
	}
}

// sameStream reports whether the microphone holds the very samples of the call, by comparing the loudest second of the call between two frames with the microphone around shift frames later.
func sameStream(micPath, callPath string, call []float64, from, to, shift int) (bool, error) {
	power, loudest := runningPower(call), from
	for i := from; i < to; i++ {
		if power(i) > power(loudest) {
			loudest = i
		}
	}
	start := max(0, loudest-framesPerSec/2, -shift+1)
	played, err := samplesAt(callPath, start*frameLen, framesPerSec*frameLen)
	if err != nil {
		return false, err
	}
	heard, err := samplesAt(micPath, (start+shift-1)*frameLen, (framesPerSec+2)*frameLen)
	if err != nil {
		return false, err
	}
	for s := 0; s+len(played) <= len(heard); s++ {
		if likeness(heard[s:s+len(played)], played) > copyMatch {
			return true, nil
		}
	}
	return false, nil
}

// samplesAt reads up to n samples of a WAV from sample number at.
func samplesAt(path string, at, n int) ([]float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw := make([]byte, n*2)
	got, err := f.ReadAt(raw, int64(wavHeaderSize+at*2))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return samplesOf(raw[:got]), nil
}

// samplesOf turns s16le bytes into samples.
func samplesOf(raw []byte) []float64 {
	out := make([]float64, len(raw)/2)
	for i := range out {
		out[i] = float64(int16(binary.LittleEndian.Uint16(raw[i*2:])))
	}
	return out
}

// likeness is how closely two equally long runs of samples match whatever their loudness, from -1 to 1.
func likeness(a, b []float64) float64 {
	var aa, bb, ab float64
	for i := range a {
		aa, bb, ab = aa+a[i]*a[i], bb+b[i]*b[i], ab+a[i]*b[i]
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}
