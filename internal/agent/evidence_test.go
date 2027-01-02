package agent

import (
	"strings"
	"testing"
	"time"

	"june/internal/db"
)

// What an answer rests on is shown in the row's own words, under the heading a note opens with, whatever the model was shown before them.
func TestEvidenceIsTheRowsOwnWords(t *testing.T) {
	at := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		hit                  db.MemoryHit
		before, title, words string
	}{
		{db.MemoryHit{Source: "note", RefID: 9, CreatedAt: at, Content: "# Oven {new}\n**Arrives** on Friday, café side"}, "", "Oven new", "# Oven {new}\n**Arrives** on Friday, café side"},
		{db.MemoryHit{Source: "note", RefID: 9, CreatedAt: at, Content: "The oven arrives on Friday"}, "[note#9] Fri Jan 2 09:00: ", "", "The oven arrives on Friday"},
		{db.MemoryHit{Source: "thread", RefID: 4, CreatedAt: at, Content: "Ordering the oven"}, "Two more:\n", "", "Ordering the oven"},
		{db.MemoryHit{Source: "episode", RefID: 5, CreatedAt: at, Content: "Order placed", App: "Browser", Title: "Ovens"}, "", "Ovens", "Order placed (Browser — Ovens)"},
	} {
		line := db.FormatHitWithSource(c.hit, 0)
		if c.hit.Source == "note" {
			line = db.FormatNoteHitWithSource(c.hit, 0)
		}
		got := evidenceFromToolHops([]ToolHop{{Name: "query_memory", Result: c.before + line + "\n" + line}})
		if len(got) != 2 {
			t.Fatalf("%q gave %d rows, want 2", c.hit.Content, len(got))
		}
		for _, e := range got {
			if e.Title != c.title || e.Excerpt != c.words {
				t.Errorf("%q: title %q, words %q; want %q, %q", c.hit.Content, e.Title, e.Excerpt, c.title, c.words)
			}
		}
		if plain := db.UnmarkLines(db.FormatHit(c.hit, 0)); !strings.HasSuffix(plain, c.words) || plain == c.words {
			t.Errorf("the model's line lost its label: %q", plain)
		}
	}
}
