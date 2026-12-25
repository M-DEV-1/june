package recorder

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"june/internal/util"
)

func writeSeconds(t *testing.T, path string, seconds int) {
	t.Helper()
	w, err := newWAV(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, seconds*sampleRate*2)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCompressWAV_RemovesTheWAVOnlyWhenTheOpusDecodesToItsLength(t *testing.T) {
	real := runFFmpeg
	t.Cleanup(func() { runFFmpeg = real })
	for decodedSeconds, removed := range map[int]bool{0: false, 2: false, 10: true, 12: false} {
		runFFmpeg = func(_ context.Context, stdout io.Writer, args ...string) error {
			if out := args[len(args)-1]; out != "-" {
				return os.WriteFile(out, []byte("opus"), 0o644)
			}
			_, err := stdout.Write(make([]byte, decodedSeconds*sampleRate*2))
			return err
		}
		wav := filepath.Join(t.TempDir(), "mic.wav")
		writeSeconds(t, wav, 10)
		err := compressWAV(context.Background(), wav)
		if (err == nil) != removed || util.Exists(wav) == removed || util.Exists(opusPath(wav)) != removed {
			t.Errorf("decoded %ds of 10s: err %v, WAV exists %v", decodedSeconds, err, util.Exists(wav))
		}
	}
}

func TestCompressRecording_LeavesUnfinishedRecordings(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	wav := filepath.Join(dir, "mic.wav")
	writeSeconds(t, wav, 3)
	compressRecording(context.Background(), dir)
	if !util.Exists(wav) {
		t.Fatal("removed the WAV of a recording with no transcript")
	}
	for _, name := range []string{"transcript.md", "minutes.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	compressRecording(context.Background(), dir)
	if util.Exists(wav) || !util.Exists(opusPath(wav)) {
		t.Fatal("a finished recording was not converted")
	}
}
