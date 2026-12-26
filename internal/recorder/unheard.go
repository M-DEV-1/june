package recorder

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// minUnheard is how much speech may go by with nothing written down before that stretch counts as unheard.
const minUnheard = time.Minute

// minUnheardAlone is the same for a file with no words at all. The detector heard at most 2 s of speech in six silent sides of real calls.
const minUnheardAlone = 10 * time.Second

// span is a stretch of a recording.
type span struct{ start, end time.Duration }

// written reports whether any segment overlaps the stretch.
func (s span) written(segs []Segment) bool {
	return slices.ContainsFunc(segs, func(seg Segment) bool { return seg.Start < s.end && seg.End > s.start })
}

// vadLine matches the line whisper's log has for each stretch its voice detector takes for speech, in seconds.
var vadLine = regexp.MustCompile(`VAD segment \d+: start = ([0-9.]+), end = ([0-9.]+)`)

// speechIn returns when somebody speaks in a file. Input: the log of a whisper run on it. Output: the stretches in time order, none when the voice detector is not installed.
func speechIn(log string) []span {
	var out []span
	for _, m := range vadLine.FindAllStringSubmatch(log, -1) {
		start, _ := strconv.ParseFloat(m[1], 64)
		end, _ := strconv.ParseFloat(m[2], 64)
		out = append(out, span{time.Duration(start * float64(time.Second)), time.Duration(end * float64(time.Second))})
	}
	return out
}

// minWordRate is the fewest words a second of speech a line can hold and still count as writing it down; talk runs at two to three.
const minWordRate = 1.0

// keptPace returns the segments that hold enough words for the speech they span.
func keptPace(speech []span, segs []Segment) []Segment {
	var out []Segment
	for _, seg := range segs {
		var spoken time.Duration
		for _, s := range speech {
			spoken += max(0, min(s.end, seg.End)-max(s.start, seg.Start))
		}
		words := len(strings.Fields(seg.Text))
		// A script written without spaces is counted by its letters.
		if words == 1 {
			words = utf8.RuneCountInString(strings.TrimSpace(seg.Text))
		}
		if float64(words) >= minWordRate*spoken.Seconds() {
			out = append(out, seg)
		}
	}
	return out
}

// unheard returns the stretches that hold at least minUnheard of speech, or minUnheardAlone when there are no segments, and no segment that kept pace with it.
func unheard(speech []span, segs []Segment) []span {
	var out []span
	enough := minUnheard
	if len(segs) == 0 {
		enough = minUnheardAlone
	}
	segs = keptPace(speech, segs)
	var stretch span
	var spoken time.Duration
	flush := func() {
		if spoken >= enough {
			out = append(out, stretch)
		}
		spoken = 0
	}
	for _, s := range speech {
		// Coughs and the odd word far apart are not one stretch of speech.
		if s.start-stretch.end > minUnheard {
			flush()
		}
		if s.written(segs) {
			flush()
			continue
		}
		if spoken == 0 {
			stretch.start = s.start
		}
		stretch.end = s.end
		spoken += s.end - s.start
	}
	flush()
	return out
}

// markUnheard adds a line for every stretch in which somebody spoke and next to nothing was written down. Input: one file's segments and its speech. Output: the segments in time order.
func markUnheard(segs []Segment, speech []span) []Segment {
	for _, gap := range unheard(speech, segs) {
		text := "until " + clock(gap.end)
		segs = append(segs, Segment{Start: gap.start, End: gap.end, Speaker: speakerUnheard, Text: text})
	}
	slices.SortStableFunc(segs, func(a, b Segment) int { return cmp.Compare(a.Start, b.Start) })
	return segs
}

// clock writes a time into a recording as HH:MM:SS.
func clock(d time.Duration) string {
	total := int(d.Seconds())
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, total/60%60, total%60)
}

// unheardNote is the line June itself adds to the minutes when speech is missing from the transcript. Input: the rendered transcript. Output: the line, empty when nothing is missing.
func unheardNote(transcript string) string {
	var gaps []string
	for _, line := range strings.Split(transcript, "\n") {
		if start, until, ok := strings.Cut(line, " ["+speakerUnheard+"] "); ok {
			gaps = append(gaps, "from "+strings.Trim(start, "[]")+" "+until)
		}
	}
	if len(gaps) == 0 {
		return ""
	}
	return "\n\n_June missed speech " + strings.Join(gaps, ", ") + "._\n"
}
