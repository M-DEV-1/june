package recorder

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// speechLog is whisper's log for a file in which somebody speaks for the first eight and a half of every ten seconds, except from from to to.
func speechLog(seconds, from, to int) string {
	var log strings.Builder
	for s := 0; s < seconds; s += 10 {
		if s < from || s >= to {
			fmt.Fprintf(&log, "whisper_vad_segments_from_probs: VAD segment %d: start = %d.00, end = %d.50 (duration: 8.50)\n", s/10, s, s+8)
		}
	}
	return log.String()
}

// linesUntil is whisper's output with one different line every ten seconds up to a time, except one lost at 50 s.
func linesUntil(seconds int) string {
	var out strings.Builder
	for s := 0; s < seconds; s += 10 {
		if s != 50 {
			fmt.Fprintf(&out, "[%s.000 --> %s.000]   ", clock(time.Duration(s)*time.Second), clock(time.Duration(s+8)*time.Second))
			for w := range 10 {
				fmt.Fprintf(&out, "word%d-%d ", s, w)
			}
			out.WriteString("\n")
		}
	}
	return out.String()
}

// A stretch with a minute of speech and no words is marked in the transcript and noted under the minutes; pauses, silence and short losses are not.
func TestMarkUnheard(t *testing.T) {
	speech := speechIn(speechLog(600, 100, 200))
	if len(speech) != 50 {
		t.Fatalf("read %d stretches of speech, want 50", len(speech))
	}
	for until, want := range map[int]string{
		600: "",
		570: "",
		300: "\n\n_June missed speech from 00:05:00 until 00:09:58._\n",
	} {
		segs := parseSegments(linesUntil(until), speakerMe, 0)
		if note := unheardNote(renderTranscript(markUnheard(segs, speech))); note != want {
			t.Errorf("words until %d s: note %q, want %q", until, note, want)
		}
	}
}

// A line with far fewer words than the speech it spans does not count as writing that speech down.
func TestMarkUnheard_ThinLines(t *testing.T) {
	speech := []span{{0, 2 * time.Minute}}
	for words, want := range map[int]int{16: 1, 300: 0} {
		segs := []Segment{{End: 2 * time.Minute, Speaker: speakerCall, Text: strings.Repeat("word ", words)}}
		if got := len(unheard(speech, segs)); got != want {
			t.Errorf("%d words over two minutes of speech: %d unheard stretches, want %d", words, got, want)
		}
	}
}

// A side that spoke for less than a minute is still marked when nothing at all was written down for it.
func TestMarkUnheard_NoWords(t *testing.T) {
	for seconds, want := range map[int]int{2: 0, 18: 1} {
		speech := []span{{0, time.Duration(seconds) * time.Second}}
		if got := len(markUnheard(nil, speech)); got != want {
			t.Errorf("%d s of speech and no words: %d marks, want %d", seconds, got, want)
		}
	}
	var coughs []span
	for at := time.Duration(0); at < time.Hour; at += 2 * time.Minute {
		coughs = append(coughs, span{at, at + 2*time.Second})
	}
	if got := len(markUnheard(nil, coughs)); got != 0 {
		t.Errorf("a cough every two minutes: %d marks, want none", got)
	}
	short := []Segment{{End: 5 * time.Second, Text: strings.Repeat("word ", 12)}}
	if got := len(unheard([]span{{0, 5 * time.Second}, {10 * time.Second, 28 * time.Second}}, short)); got != 0 {
		t.Errorf("18 s lost beside written speech: %d marks, want none", got)
	}
}
