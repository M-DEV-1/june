// library.go reads the recordings on disk for June's window: which there are, how each one stands, who said what in it, and its sound a piece at a time.
package recorder

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"june/internal/util"
)

// The ways a recording without minutes stands, as GET /meetings sends them. A recording whose minutes are written has none of these.
const (
	StateWriting      = "writing"       // June is writing it up now
	StateSoon         = "soon"          // the next sweep takes it
	StateCharger      = "charger"       // it waits for mains power
	StateSetup        = "setup"         // it waits for meeting transcripts to be installed
	StateNoMinutes    = "no_minutes"    // the words are there and the minutes could not be written
	StateNoTranscript = "no_transcript" // the sound could not be turned into words
	StateSilent       = "silent"        // June heard nobody speak
)

// Recording is one recording on disk. NoteID is the note its minutes were filed under, 0 for none, and State is "" once the minutes are written.
type Recording struct {
	Name          string // the directory's name, which every call below takes
	StartedAt     time.Time
	Duration      time.Duration
	NoteID        int64
	State         string
	Failure       string // the error behind StateNoMinutes and StateNoTranscript, for the log and not for the owner
	HasTranscript bool
	HasSound      bool // there is sound that Sound can give back
	CanRetry      bool
}

var (
	// ErrNoRecording means no recording has that name.
	ErrNoRecording = errors.New("no such recording")
	// ErrCannotRetry means the recording is being written up already, is finished, or has nothing left to write up from.
	ErrCannotRetry = errors.New("nothing to try again for this recording")
)

// Recordings lists the recordings on disk, oldest first, without the one running now and without those that hold neither words nor sound.
func (r *Recorder) Recordings() []Recording {
	entries, err := os.ReadDir(filepath.Join(r.dataDir, "recordings"))
	if err != nil {
		return nil
	}
	var out []Recording
	for _, e := range entries {
		if rec, err := r.recording(e.Name()); err == nil {
			out = append(out, rec)
		}
	}
	return out
}

// recordingName is what makeRecordingDir names a directory.
var recordingName = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d(-\d)?$`)

// dirOf is the directory of a recording. The name comes from a request, so only one that can be a recording's is looked for.
func (r *Recorder) dirOf(name string) (string, error) {
	dir := filepath.Join(r.dataDir, "recordings", name)
	info, err := os.Lstat(dir)
	if !recordingName.MatchString(name) || err != nil || !info.IsDir() || dir == r.liveDir() {
		return "", ErrNoRecording
	}
	return dir, nil
}

// recording reads how one recording stands.
func (r *Recorder) recording(name string) (Recording, error) {
	dir, err := r.dirOf(name)
	if err != nil {
		return Recording{}, err
	}
	has := func(file string) bool { return util.Exists(filepath.Join(dir, file)) }
	s := pickupSession(dir)
	rec := Recording{Name: name, StartedAt: s.startedAt, HasTranscript: has("transcript.md")}
	if d := audioDuration(filepath.Join(dir, "mic.wav")); d > 0 {
		rec.Duration = d
	}
	kept := false
	for _, side := range sides {
		wav, opus := has(side+".wav"), has(side+".opus")
		kept = kept || wav || opus
		rec.HasSound = rec.HasSound || wav || opus && canReadOpus()
	}
	written := has("minutes.md")
	if !kept && !rec.HasTranscript && !written {
		return Recording{}, ErrNoRecording
	}
	if b, err := os.ReadFile(filepath.Join(dir, noteIDFile)); err == nil {
		rec.NoteID, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}

	// Whisper reads only the sound as it was recorded.
	wavs := has("mic.wav") && has("system.wav")
	switch {
	case r.claimedElsewhere(dir):
		rec.State = StateWriting
	case written:
	case has(noSpeechMarker):
		rec.State = StateSilent
	case !rec.HasTranscript && wavs && !r.TranscriptionReady():
		rec.State = StateSetup
	case has(failedMarker) && rec.HasTranscript:
		rec.State = StateNoMinutes
	case has(failedMarker) || !rec.HasTranscript && !wavs:
		rec.State = StateNoTranscript
	case !r.onAC():
		rec.State = StateCharger
	default:
		rec.State = StateSoon
	}
	rec.Failure = failedReason(dir)
	rec.CanRetry = rec.State != "" && rec.State != StateWriting && (rec.HasTranscript || wavs && r.TranscriptionReady())
	return rec, nil
}

// Retry writes up a recording again now, whatever its last attempt left behind. ctx bounds the work, which goes on in the background. The markers are cleared first, which is what makes it unfinished again (see unfinished).
func (r *Recorder) Retry(ctx context.Context, name string) error {
	rec, err := r.recording(name)
	if err != nil {
		return err
	}
	if !rec.CanRetry {
		return ErrCannotRetry
	}
	dir := filepath.Join(r.dataDir, "recordings", name)
	for _, marker := range []string{failedMarker, noSpeechMarker} {
		if err := os.Remove(filepath.Join(dir, marker)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("clear the marker of the last attempt: %w", err)
		}
	}
	s, ok := unfinished(dir)
	if !ok {
		return ErrCannotRetry
	}
	go func() {
		if err := r.process(ctx, s); err != nil {
			slog.Error("could not write up a recording the user asked for again", "dir", dir, "error", err)
		}
	}()
	return nil
}

// Line is one turn of a transcript: when it starts, whose side it is on as the transcript labels it, such as "me" or "call:S2", and the words.
type Line struct {
	At            time.Duration
	Speaker, Text string
}

// transcriptLine matches a turn as renderTranscript writes it.
var transcriptLine = regexp.MustCompile(`^\[(\d+):(\d\d):(\d\d)\] \[([^\]]+)\] (.*)$`)

// parseTranscript reads back what renderTranscript wrote. A line that does not start a turn belongs to the one above it.
func parseTranscript(text string) []Line {
	var out []Line
	for _, row := range strings.Split(text, "\n") {
		row = strings.TrimSpace(row)
		if m := transcriptLine.FindStringSubmatch(row); m != nil {
			out = append(out, Line{At: hmsToDuration(m[1], m[2], m[3], ""), Speaker: m[4], Text: m[5]})
		} else if row != "" && len(out) > 0 {
			out[len(out)-1].Text += " " + row
		}
	}
	return out
}

// Transcript is who said what in a recording, in order.
func (r *Recorder) Transcript(name string) ([]Line, error) {
	dir, err := r.dirOf(name)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "transcript.md"))
	if os.IsNotExist(err) {
		return nil, ErrNoRecording
	}
	return parseTranscript(string(b)), err
}

// sides are the two files a recording keeps, the microphone's and the call's, as .wav when recorded and .opus once made smaller.
var sides = []string{"mic", "system"}

// PieceLength is how much sound one call of Sound gives.
const PieceLength = 10 * time.Second

// Sound gives PieceLength of a recording from a moment in it, as a WAV with both sides in it. The error is io.EOF past the end, and ErrNoRecording when no sound is kept.
func (r *Recorder) Sound(ctx context.Context, name string, from time.Duration) ([]byte, error) {
	dir, err := r.dirOf(name)
	if err != nil {
		return nil, err
	}
	var mix []float64
	kept := false
	for _, side := range sides {
		samples, err := sidePiece(ctx, filepath.Join(dir, side), from)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		kept = true
		if len(samples) > len(mix) {
			mix, samples = samples, mix
		}
		for i, v := range samples {
			mix[i] += v
		}
	}
	if !kept {
		return nil, ErrNoRecording
	}
	if len(mix) == 0 {
		return nil, io.EOF
	}
	out := wavHeader(uint32(len(mix) * 2))
	for _, v := range mix {
		out = binary.LittleEndian.AppendUint16(out, uint16(int16(max(math.MinInt16, min(math.MaxInt16, v)))))
	}
	return out, nil
}

// canReadOpus reports whether this machine has the ffmpeg that reads a recording kept as .opus.
func canReadOpus() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// sidePiece reads PieceLength of samples of one side from a moment in it. Input: the file without its ending. Output: the samples, none past the end; an error os.IsNotExist knows when the side is not kept.
func sidePiece(ctx context.Context, path string, from time.Duration) ([]float64, error) {
	const n = int(PieceLength/time.Second) * sampleRate
	samples, err := samplesAt(path+".wav", int(from.Seconds()*sampleRate), n)
	if !os.IsNotExist(err) {
		return samples, err
	}
	if _, err := os.Stat(path + ".opus"); err != nil {
		return nil, err
	}
	start := strconv.FormatFloat(from.Seconds(), 'f', 3, 64)
	end := strconv.FormatFloat((from + PieceLength).Seconds(), 'f', 3, 64)
	// Past its end ffmpeg seeks to the last second there is, so the times are kept and what lies outside the piece is cut.
	out, errOut, err := runChild(exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-ss", start, "-copyts", "-i", path+".opus", "-af", "atrim="+start+":"+end, "-ac", "1", "-ar", strconv.Itoa(sampleRate), "-f", "s16le", "-"))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w (%s)", filepath.Base(path), err, strings.TrimSpace(errOut))
	}
	return samplesOf([]byte(out)), nil
}
