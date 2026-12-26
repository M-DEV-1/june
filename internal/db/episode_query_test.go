package db_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"june/internal/db"
	"june/internal/db/dbtest"
)

func TestAgeEpisodeImages_DropsOldJPEGsKeepsDescription(t *testing.T) {
	dir := t.TempDir()
	store, err := db.New(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	oldID, err := store.WriteEpisode(ctx, db.EpisodeWrite{
		App: "Firefox", Title: "lecture", ScreenText: "watching lecture week 4",
	})
	if err != nil {
		t.Fatal(err)
	}
	newID, err := store.WriteEpisode(ctx, db.EpisodeWrite{
		App: "Firefox", Title: "lecture", ScreenText: "watching lecture week 5",
	})
	if err != nil {
		t.Fatal(err)
	}
	storeFrame(t, store, dir, oldID)
	storeFrame(t, store, dir, newID)
	if _, err := store.DB().ExecContext(ctx,
		`UPDATE episodes SET created_at = datetime('now', '-20 days') WHERE id = ?`, oldID); err != nil {
		t.Fatal(err)
	}

	n, err := store.AgeEpisodeImages(ctx, 14*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("dropped %d images, want 1", n)
	}

	var oldPath, newPath, activity string
	if err := store.DB().QueryRow(`SELECT image_path, screen_text FROM episodes WHERE id = ?`, oldID).Scan(&oldPath, &activity); err != nil {
		t.Fatal(err)
	}
	if oldPath != "" {
		t.Fatalf("old image_path still %q", oldPath)
	}
	if activity != "watching lecture week 4" {
		t.Fatalf("description was dropped: %q", activity)
	}
	if _, err := os.Stat(filepath.Join(dir, "frames", fmt.Sprintf("%d.jpg", oldID))); !os.IsNotExist(err) {
		t.Fatalf("old jpeg file still on disk: %v", err)
	}
	if err := store.DB().QueryRow(`SELECT image_path FROM episodes WHERE id = ?`, newID).Scan(&newPath); err != nil {
		t.Fatal(err)
	}
	if newPath == "" {
		t.Fatal("recent jpeg was dropped")
	}
	if _, err := os.Stat(filepath.Join(dir, "frames", fmt.Sprintf("%d.jpg", newID))); err != nil {
		t.Fatalf("recent jpeg missing: %v", err)
	}
}

// The page a capture showed is stored with it and read back with it, so a question about "the PR I had open" can be answered with the page itself and not only its text.
func TestWriteEpisode_StoresThePageURL(t *testing.T) {
	ctx := context.Background()
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	since := time.Now().Add(-time.Minute)
	if _, err := store.WriteEpisode(ctx, db.EpisodeWrite{App: "Brave", Title: "Billing retry #88 - GitHub", ScreenText: "Billing retry pull request", URL: "https://github.com/acme/billing/pull/88"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteEpisode(ctx, db.EpisodeWrite{App: "Terminal", Title: "zsh", ScreenText: "go test ./..."}); err != nil {
		t.Fatal(err)
	}
	eps, err := store.ListEpisodes(ctx, db.EpisodeQuery{Since: since, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, e := range eps {
		urls[e.App] = e.URL
	}
	if urls["Brave"] != "https://github.com/acme/billing/pull/88" || urls["Terminal"] != "" {
		t.Errorf("page addresses read back as %v", urls)
	}
}

// A capture too long to store is cut at its end, and one read off a picture at its start, where a terminal has its oldest lines.
func TestWriteEpisode_CutsALongCapture(t *testing.T) {
	store := dbtest.Open(t)
	text := "first " + strings.Repeat("word ", 5000) + "last"
	for _, fromPicture := range []bool{false, true} {
		if _, err := store.WriteEpisode(t.Context(), db.EpisodeWrite{App: "Terminal", Title: "zsh", ScreenText: text, FromPicture: fromPicture}); err != nil {
			t.Fatal(err)
		}
		eps, err := store.ListEpisodes(t.Context(), db.EpisodeQuery{Limit: 1, NewestFirst: true})
		if err != nil || len(eps) != 1 {
			t.Fatal(eps, err)
		}
		got := eps[0].ScreenText
		if len(got) >= len(text) || strings.HasPrefix(got, "first") == fromPicture || strings.HasSuffix(got, "last") != fromPicture {
			t.Errorf("read off a picture = %v: kept %d characters, from %q to %q", fromPicture, len(got), got[:10], got[len(got)-10:])
		}
	}
}
