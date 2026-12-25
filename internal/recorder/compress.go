package recorder

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"june/internal/util"
)

// opusTolerance is how far the decoded Opus file's length may differ from the WAV's before the WAV is kept.
const opusTolerance = 500 * time.Millisecond

// runFFmpeg runs the system's ffmpeg with args, writing its output to stdout. Tests replace it.
var runFFmpeg = func(ctx context.Context, stdout io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", append([]string{"-v", "error", "-nostdin", "-xerror", "-threads", "1"}, args...)...)
	cmd.Stdout = stdout
	util.HideConsole(cmd)
	return cmd.Run()
}

// compressRecordings stores the audio of every finished recording under root as Opus, on mains power, while nothing is recording and where ffmpeg is installed.
func (r *Recorder) compressRecordings(ctx context.Context, root string) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil || !r.onAC() || r.liveDir() != "" {
			return
		}
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() || !r.claim(dir) {
			continue
		}
		compressRecording(ctx, dir)
		r.release(dir)
	}
}

// compressRecording converts dir's WAVs to Opus if it has both a transcript and minutes.
func compressRecording(ctx context.Context, dir string) {
	if !util.Exists(filepath.Join(dir, "transcript.md")) || !util.Exists(filepath.Join(dir, "minutes.md")) {
		return
	}
	for _, name := range []string{"mic.wav", "system.wav"} {
		wav := filepath.Join(dir, name)
		if audioDuration(wav) == 0 {
			continue
		}
		if err := compressWAV(ctx, wav); err != nil {
			slog.Warn("could not compress a recording, so the WAV is kept", "file", wav, "error", err)
		}
	}
}

// opusPath is where the Opus copy of a WAV goes.
func opusPath(wav string) string { return strings.TrimSuffix(wav, ".wav") + ".opus" }

// compressWAV writes wav as Opus, decodes the result to check its length, and only then removes wav. The Opus file keeps the WAV's modification time.
func compressWAV(ctx context.Context, wav string) error {
	info, err := os.Stat(wav)
	if err != nil {
		return err
	}
	out := opusPath(wav)
	tmp := out + ".part"
	defer os.Remove(tmp)
	if err := runFFmpeg(ctx, io.Discard, "-y", "-i", wav, "-c:a", "libopus", "-b:a", "32k", "-application", "voip", "-f", "ogg", tmp); err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	var decoded byteCount
	if err := runFFmpeg(ctx, &decoded, "-i", tmp, "-f", "s16le", "-ac", "1", "-ar", fmt.Sprint(sampleRate), "-"); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	got, want := time.Duration(decoded/2)*time.Second/sampleRate, audioDuration(wav)
	if (got - want).Abs() > opusTolerance {
		return fmt.Errorf("the Opus file decodes to %s of the WAV's %s", got, want)
	}
	if err := syncFile(tmp); err != nil {
		return err
	}
	if err := os.Chtimes(tmp, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	if err := os.Rename(tmp, out); err != nil {
		return err
	}
	return os.Remove(wav)
}

// syncFile makes sure a file written by another program has reached the disk.
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// byteCount counts the bytes written to it.
type byteCount int64

func (c *byteCount) Write(p []byte) (int, error) {
	*c += byteCount(len(p))
	return len(p), nil
}
