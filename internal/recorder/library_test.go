package recorder

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"june/internal/util"
)

// writeSide writes one side of a recording, seconds long, in which every sample is at(second).
func writeSide(t *testing.T, path string, seconds int, at func(second int) int16) {
	t.Helper()
	w, err := newWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	for s := range seconds {
		v := uint16(at(s))
		buf := make([]byte, sampleRate*2)
		for i := 0; i < len(buf); i += 2 {
			buf[i], buf[i+1] = byte(v), byte(v>>8)
		}
		if _, err := w.Write(buf); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordings_SayHowEachOneStands(t *testing.T) {
	const words, wavs = "[00:00:00] [me] hello\n", "x"
	for _, c := range []struct {
		files              map[string]string
		noWhisper, battery bool
		state              string
		retry              bool
	}{
		{files: map[string]string{"transcript.md": words, "minutes.md": "# Minutes"}},
		{files: map[string]string{"transcript.md": words}, state: StateSoon, retry: true},
		{files: map[string]string{"transcript.md": words}, battery: true, state: StateCharger, retry: true},
		{files: map[string]string{"transcript.md": words, failedMarker: "attempts: 6"}, state: StateNoMinutes, retry: true},
		{files: map[string]string{"mic.wav": wavs, "system.wav": wavs}, state: StateSoon, retry: true},
		{files: map[string]string{"mic.wav": wavs, "system.wav": wavs}, noWhisper: true, state: StateSetup},
		{files: map[string]string{"mic.wav": wavs, "system.wav": wavs, failedMarker: "attempts: 1"}, state: StateNoTranscript, retry: true},
		{files: map[string]string{"mic.wav": wavs, "system.wav": wavs, noSpeechMarker: ""}, state: StateSilent, retry: true},
		{files: map[string]string{"mic.opus": wavs, noSpeechMarker: ""}, state: StateSilent},
	} {
		r, _, _ := newTestRecorder(t, &fakeStore{})
		if c.noWhisper {
			r.findWhisper = func(string) (string, error) { return "", errors.New("none") }
		}
		r.onAC = func() bool { return !c.battery }
		writeRecording(t, filepath.Join(r.dataDir, "recordings", "2026-01-02T03-04-05"), c.files)
		recs := r.Recordings()
		if len(recs) != 1 || recs[0].State != c.state || recs[0].CanRetry != c.retry {
			t.Errorf("%v: got %+v, want state %q and retry %v", c.files, recs, c.state, c.retry)
		}
		// A write-up says twice that it moved, and the test must not end while one runs.
		told := make(chan bool, 2)
		r.AddWriteUpObserver(func() { told <- true })
		r.minutes = func(context.Context, string) (string, error) { return "# Minutes", nil }
		err := r.Retry(context.Background(), "2026-01-02T03-04-05")
		if (err == nil) != c.retry {
			t.Errorf("%v: Retry answered %v, want it to run: %v", c.files, err, c.retry)
		}
		if err == nil {
			<-told
			<-told
		}
	}
}

// The error a failed attempt ends with reads back as it was, whatever lines are in it.
func TestFailedReason_ReadsBackTheError(t *testing.T) {
	for _, want := range []string{"429 quota", "one\ntwo", "one\n\ntwo\n\nthree"} {
		dir := t.TempDir()
		markOutcome(dir, errors.New(want))
		markOutcome(dir, errors.New(want))
		if got := failedReason(dir); got != want {
			t.Errorf("read back %q, want %q", got, want)
		}
	}
}

// A press writes up at once a recording the sweep has given up on, and the window is told when that starts and when it ends.
func TestRetry_WritesUpWhatWasGivenUp(t *testing.T) {
	r, _, _ := newTestRecorder(t, &fakeStore{})
	dir := writeRecording(t, filepath.Join(r.dataDir, "recordings", "2026-01-02T03-04-05"), map[string]string{
		"transcript.md": "[00:00:02] [call] friday works\n", failedMarker: "attempts: 6\n",
	})
	told := make(chan string, 2)
	r.AddWriteUpObserver(func() { told <- r.Recordings()[0].State })
	if err := r.Retry(context.Background(), filepath.Base(dir)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{StateWriting, ""} {
		select {
		case got := <-told:
			if got != want {
				t.Errorf("the window was told at state %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the write-up never said it had moved")
		}
	}
	if !util.Exists(filepath.Join(dir, "minutes.md")) || util.Exists(filepath.Join(dir, failedMarker)) {
		t.Error("the recording should have its minutes and no failure left")
	}
}

func TestRecordingNames_StayInsideTheFolder(t *testing.T) {
	r, _, _ := newTestRecorder(t, &fakeStore{})
	writeRecording(t, filepath.Join(r.dataDir, "secret"), map[string]string{"transcript.md": "[00:00:00] [me] no\n"})
	writeRecording(t, filepath.Join(r.dataDir, "recordings", "2026-01-02T03-04-05"), map[string]string{"minutes.md": "x"})
	if err := os.Symlink(filepath.Join(r.dataDir, "secret"), filepath.Join(r.dataDir, "recordings", "2026-01-02T03-04-07")); err != nil {
		t.Skip("this system makes no links:", err)
	}
	for _, name := range []string{"", ".", "..", "../secret", "2026-01-02T03-04-05/../../secret", "2026-01-02T03-04-06", "2026-01-02T03-04-07"} {
		if _, err := r.Transcript(name); !errors.Is(err, ErrNoRecording) {
			t.Errorf("Transcript(%q) answered %v, want no such recording", name, err)
		}
	}
}

// What the recorder writes as a transcript reads back as the same turns.
func TestTranscript_ReadsBackWhatWasWritten(t *testing.T) {
	speakers := []string{speakerMe, speakerCall, voiceLabel(speakerCall, 1), voiceLabel(speakerRoom, 0), speakerUnheard}
	rng := rand.New(rand.NewSource(1))
	var segs []Segment
	var want []Line
	at := time.Duration(0)
	for i := range 300 {
		at += time.Duration(3+rng.Intn(60)) * time.Second
		who, text := speakers[(i+rng.Intn(2))%len(speakers)], strings.Repeat("[00:00:01] word ", 1+rng.Intn(4))
		segs = append(segs, Segment{Start: at, End: at + time.Second, Speaker: who, Text: strings.TrimSpace(text)})
		want = append(want, Line{At: at, Speaker: who, Text: strings.TrimSpace(text)})
	}
	got := parseTranscript(renderTranscript(segs))
	if len(got) != len(want) {
		t.Fatalf("read back %d turns, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("turn %d reads back as %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A piece starts at the second asked for, holds both sides, is as long as what is left, and is the same whether the sides are kept as recorded or made smaller.
func TestSound_GivesBothSidesFromTheMomentAsked(t *testing.T) {
	r, _, _ := newTestRecorder(t, &fakeStore{})
	dir := writeRecording(t, filepath.Join(r.dataDir, "recordings", "2026-01-02T03-04-05"), nil)
	writeSide(t, filepath.Join(dir, "mic.wav"), 25, func(s int) int16 { return int16(s * 100) })
	writeSide(t, filepath.Join(dir, "system.wav"), 23, func(int) int16 { return 7000 })

	for from, want := range map[int]struct {
		seconds int
		first   float64
	}{0: {10, 7000}, 7: {10, 7700}, 20: {5, 9000}, 24: {1, 2400}} {
		wav, err := r.Sound(context.Background(), filepath.Base(dir), time.Duration(from)*time.Second)
		if err != nil {
			t.Fatalf("from %d: %v", from, err)
		}
		if string(wav[:wavHeaderSize]) != string(wavHeader(uint32(len(wav)-wavHeaderSize))) {
			t.Errorf("from %d: the piece is not a WAV of its own length", from)
		}
		samples := samplesOf(wav[wavHeaderSize:])
		// A side one sample short of a second is how a WAV whisper can read is closed.
		if got := float64(len(samples)) / sampleRate; got < float64(want.seconds)-0.01 || got > float64(want.seconds)+0.01 {
			t.Errorf("from %d: %.2f seconds, want %d", from, got, want.seconds)
		}
		if samples[100] != want.first {
			t.Errorf("from %d: starts at %v, want %v", from, samples[100], want.first)
		}
	}
	if _, err := r.Sound(context.Background(), filepath.Base(dir), time.Minute); !errors.Is(err, io.EOF) {
		t.Errorf("past the end: %v, want io.EOF", err)
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	// A tone that starts at second 12 of one side only, which a codec keeps.
	for _, side := range sides {
		tone := "aevalsrc=0:s=16000:d=25"
		if side == "system" {
			tone = "aevalsrc='gte(t,12)*0.5*sin(2*PI*440*t)':s=16000:d=25"
		}
		if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", tone, "-c:a", "libopus", filepath.Join(dir, side+".opus")).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		os.Remove(filepath.Join(dir, side+".wav"))
	}
	wav, err := r.Sound(context.Background(), filepath.Base(dir), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	samples := samplesOf(wav[wavHeaderSize:])
	starts := -1
	for i, v := range samples {
		if v > 3000 {
			starts = i
			break
		}
	}
	if got := float64(starts) / sampleRate; len(samples) != 10*sampleRate || got < 6.9 || got > 7.1 {
		t.Errorf("%d samples with the tone %.2f s in, want ten seconds with it 7 s in", len(samples), got)
	}
	if _, err := r.Sound(context.Background(), filepath.Base(dir), time.Minute); !errors.Is(err, io.EOF) {
		t.Errorf("past the end of an .opus: %v, want io.EOF", err)
	}
}
