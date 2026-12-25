package db

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A capture that answers the question is in the first ten results however old it is and however many notes share its words.
func TestHybridSearch_OldCaptureSurvivesMatchingNotes(t *testing.T) {
	ctx := context.Background()
	for _, days := range []int{0, 3, 14, 40, 400} {
		s, err := New(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		id, err := s.LogEpisode(ctx, "Browser", "Racks", "staging server rack label 4417")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE episodes SET created_at = ? WHERE id = ?`, sqliteUTC(time.Now().AddDate(0, 0, -days)), id); err != nil {
			t.Fatal(err)
		}
		for i := range 15 {
			if _, err := s.LogNote(ctx, fmt.Sprintf("staging server rack label note %d", i), "fact"); err != nil {
				t.Fatal(err)
			}
		}
		hits, err := s.HybridSearch(ctx, "staging server rack label", "", 10)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, h := range hits {
			found = found || h.Source == "episode"
		}
		if !found {
			t.Errorf("a capture %d days old is not among %d hits", days, len(hits))
		}
	}
}

// Wherever the matched words sit in a long text, the excerpt holds them and what follows them, and stays within its budget.
func TestExcerpt_HoldsTheMatch(t *testing.T) {
	const filler = "Straße läuft heute normal. "
	for _, budget := range []int{0, 40, 200, 600} {
		for before := 0; before <= 120; before += 7 {
			h := MemoryHit{Source: "episode", Query: "what is the rollback ticket", Content: strings.Repeat(filler, before) + "Rollback ticket 4417. " + strings.Repeat(filler, 60)}
			got := h.Excerpt(budget)
			if !strings.Contains(got, "Rollback ticket 4417") {
				t.Errorf("budget %d, %d sentences before: %q", budget, before, got)
			}
			if n := len([]rune(got)); budget > 0 && n > budget+1 {
				t.Errorf("budget %d gave %d runes", budget, n)
			}
		}
	}
	if got := (MemoryHit{Source: "episode", Content: strings.Repeat("a", 500)}).Excerpt(0); got != strings.Repeat("a", maxEpisodeExcerpt) {
		t.Errorf("a hit with no query must show its opening, got %d runes", len(got))
	}
}

// Migration 13 on a store written by the version before it keeps every row, finds titles and text, and leaves nothing behind for edited and deleted rows.
func TestMigration13_IndexesTitlesInPlace(t *testing.T) {
	ctx := context.Background()
	all := migrations
	migrations = all[:12]
	path := t.TempDir() + "/db"
	s, err := New(path)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	const rows = 50
	for i := range rows {
		if _, err := s.db.Exec(`INSERT INTO episodes (app, title, screen_text) VALUES ('Browser', ?, ?)`, fmt.Sprintf("title%d", i), fmt.Sprintf("body%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = New(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	found := func(word string) int {
		hits, err := s.SearchEpisodes(ctx, word)
		if err != nil {
			t.Fatal(err)
		}
		return len(hits)
	}
	for i := range rows {
		if found(fmt.Sprintf("title%d", i)) != 1 || found(fmt.Sprintf("body%d", i)) != 1 {
			t.Errorf("row %d is not found by both its title and its text", i)
		}
	}
	if _, err := s.db.Exec(`UPDATE episodes SET title = 'renamed' WHERE id = 1; DELETE FROM episodes WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if found("title0") != 0 || found("renamed") != 1 || found("title1") != 0 || found("body1") != 0 {
		t.Error("the index does not follow an edited or a deleted row")
	}
	if _, err := s.db.Exec(`INSERT INTO episodes_fts(episodes_fts) VALUES ('integrity-check')`); err != nil {
		t.Errorf("integrity check: %v", err)
	}
}
