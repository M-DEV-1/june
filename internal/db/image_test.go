package db_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"june/internal/db"
)

// storeFrame gives an episode the picture an older version would have stored for it. Input: the folder of the store and the episode's id.
func storeFrame(t *testing.T, store *db.Store, dir string, id int64) {
	t.Helper()
	name := fmt.Sprintf("frames/%d.jpg", id)
	if err := os.MkdirAll(filepath.Join(dir, "frames"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("a picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(t.Context(), `UPDATE episodes SET image_path = ? WHERE id = ?`, name, id); err != nil {
		t.Fatal(err)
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
	})
	if err != nil {
		t.Fatal(err)
	}
	newID, err := store.WriteEpisode(ctx, db.EpisodeWrite{
		App: "Zoom", Title: "retro", ScreenText: "call",
	})
	if err != nil {
		t.Fatal(err)
	}
	storeFrame(t, store, dir, oldID)
	storeFrame(t, store, dir, newID)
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
