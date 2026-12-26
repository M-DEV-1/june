//go:build linux

package tracker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tesseract prints a form feed after each page, blank lines between blocks, and short runs of symbols for icons and borders. Only lines with words in them are kept, and the result is capped like accessibility text.
func TestCleanOCR(t *testing.T) {
	raw := "Chapter 4: Capture pipelines\n\n  | ==  \n~ i\nfox jumps over 42 dogs  \n\f"
	want := "Chapter 4: Capture pipelines\nfox jumps over 42 dogs"
	if got := cleanOCR(raw); got != want {
		t.Fatalf("cleanOCR = %q, want %q", got, want)
	}
	if got := cleanOCR(strings.Repeat("word ", maxTextLen)); len([]rune(got)) > maxTextLen {
		t.Fatalf("cleanOCR kept %d runes, want at most %d", len([]rune(got)), maxTextLen)
	}
}

// fakeTesseract puts a program named tesseract first on PATH, ahead of any real one. Input: the body of the shell script to run in its place.
func fakeTesseract(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tesseract"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
}

// The OCR function pipes the picture to tesseract's stdin, reads the answer from its stdout, and leaves no process behind: here the fake program echoes how many bytes it was sent, the thread limit it was started with, and its CPU priority once that was lowered.
func TestNewOCR_RunsTesseractOnStdin(t *testing.T) {
	fakeTesseract(t, `sleep 0.2; echo "read $(wc -c) bytes with $OMP_THREAD_LIMIT thread at $(nice)"`)
	ocr := NewOCR()
	if ocr == nil {
		t.Fatal("NewOCR() = nil with tesseract on PATH")
	}
	if got, want := ocr(context.Background(), []byte("12345")), "read 5 bytes with 1 thread at 19"; got != want {
		t.Fatalf("ocr = %q, want %q", got, want)
	}
}

// A tesseract that hangs is killed when the capture's bound passes, and one that fails reads as no text.
func TestNewOCR_HangAndFailure(t *testing.T) {
	fakeTesseract(t, "exec sleep 30")
	ocr := NewOCR()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if got := ocr(ctx, []byte("png")); got != "" || time.Since(start) > 5*time.Second {
		t.Fatalf("hung tesseract: got %q after %v, want nothing at the bound", got, time.Since(start))
	}

	fakeTesseract(t, "echo 'half an answer'; exit 1")
	if got := NewOCR()(context.Background(), []byte("png")); got != "" {
		t.Fatalf("failing tesseract: got %q, want nothing", got)
	}
}

// Without tesseract installed there is no OCR function at all, so the capture never takes a screenshot on its account.
func TestNewOCR_NilWithoutTesseract(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if NewOCR() != nil {
		t.Fatal("NewOCR() is not nil with no tesseract on PATH")
	}
}

// TestPlaysIn checks that a player counts only for the window that shows what it plays, so that music in the background does not keep a terminal from being read.
func TestPlaysIn(t *testing.T) {
	cases := []struct {
		app, title, player, playing string
		want                        bool
	}{
		{"Browser", "(3) Cooking rice - Videos - Browser", "browser.instance12", "Cooking Rice", true},
		{"Terminal", "zsh", "musicbox", "A Song", false},
		{"Browser", "Pull request 12 - Browser", "browser.instance12", "Cooking rice", false},
		{"org.example.Player", "holiday.mkv", "player", "", true},
		{"Terminal", "zsh", "player", " ", false},
	}
	for _, c := range cases {
		if got := playsIn(Activity{App: c.app, Title: c.title}, c.player, c.playing); got != c.want {
			t.Errorf("%q playing %q in %q: %v, want %v", c.player, c.playing, c.title, got, c.want)
		}
	}
}
