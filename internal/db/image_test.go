package db_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"june/internal/db"
)

// TestWriteEpisode_StoresTheFrameForTheOwnerOnly checks that a frame is written under its episode's id and no other account can read it.
func TestWriteEpisode_StoresTheFrameForTheOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	store, err := db.New(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.WriteEpisode(context.Background(), db.EpisodeWrite{
		App: "Zoom", Title: "standup", ScreenText: "call",
		ImageJPEG: []byte("primary-frame"),
	})
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"1.jpg": "primary-frame",
	} {
		body, err := os.ReadFile(filepath.Join(dir, "frames", name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(body) != want {
			t.Fatalf("%s = %q, want %q", name, body, want)
		}
		// Windows reports every writable file as 0666, so the owner-only check only means something elsewhere.
		if runtime.GOOS != "windows" {
			info, err := os.Stat(filepath.Join(dir, "frames", name))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Fatalf("%s perms = %v, want 0600", name, info.Mode().Perm())
			}
		}
	}
}

// TestAgeEpisodeImages_DeletesExtraMonitorFrames is the retention guarantee for stores that hold frames of other monitors from older versions: they go with the primary, or -b.jpg files stay on disk for good with nothing in the database pointing at them.
func TestAgeEpisodeImages_DeletesExtraMonitorFrames(t *testing.T) {
	dir := t.TempDir()
	store, err := db.New(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	oldID, err := store.WriteEpisode(ctx, db.EpisodeWrite{
		App: "Zoom", Title: "standup", ScreenText: "call",
		ImageJPEG: []byte("primary"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.WriteEpisode(ctx, db.EpisodeWrite{
		App: "Zoom", Title: "retro", ScreenText: "call",
		ImageJPEG: []byte("primary"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1-b.jpg", "1-c.jpg", "2-b.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, "frames", name), []byte("another monitor"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.DB().ExecContext(ctx,
		`UPDATE episodes SET created_at = datetime('now', '-20 days') WHERE id = ?`, oldID); err != nil {
		t.Fatal(err)
	}

	if _, err := store.AgeEpisodeImages(ctx, 14*24*time.Hour); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"1-b.jpg", "1-c.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, "frames", name)); !os.IsNotExist(err) {
			t.Fatalf("aged extra frame %s still on disk: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "frames", "2-b.jpg")); err != nil {
		t.Fatalf("recent episode lost its extra frame: %v", err)
	}
}
