package db

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// The parts ReadMemory returns hold the whole of any text, and the shares of a result never pass its budget.
func TestReadMemory_PartsHoldTheWholeText(t *testing.T) {
	ctx := context.Background()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, words := range []int{1, 900, 1400, 5000} {
		var text strings.Builder
		for i := range words {
			fmt.Fprintf(&text, "ü%d ", i)
		}
		id, err := s.LogNote(ctx, text.String(), "fact")
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		parts := 1
		for part := 1; part <= parts; part++ {
			var h MemoryHit
			if h, parts, err = s.ReadMemory(ctx, "note", id, part); err != nil || parts == 0 {
				t.Fatalf("part %d of %d: %v", part, parts, err)
			}
			for _, w := range strings.Fields(h.Content) {
				seen[w] = true
			}
		}
		for i := range words {
			if !seen[fmt.Sprintf("ü%d", i)] {
				t.Fatalf("%d words: word %d is in no part", words, i)
			}
		}
	}
	if _, parts, err := s.ReadMemory(ctx, "note", 9999, 1); parts != 0 || err != nil {
		t.Errorf("a missing row gave %d parts, %v", parts, err)
	}
	r := rand.New(rand.NewSource(3))
	for range 50 {
		hits, total := make([]MemoryHit, 1+r.Intn(10)), 0
		for i := range hits {
			hits[i].Content = strings.Repeat("a", 1+r.Intn(9000))
		}
		for _, n := range ShareRunes(hits, 8000) {
			total += n
		}
		if total > 8000 {
			t.Errorf("%d hits share %d runes", len(hits), total)
		}
	}
}

// An excerpt holds every place a long text answers the query, and a capture with no text of its own is labelled as a title.
func TestExcerpt_HoldsEveryMatch(t *testing.T) {
	filler := strings.Repeat("nothing to see here. ", 100)
	for places := 1; places <= maxPassages; places++ {
		h := MemoryHit{Source: "episode", RefID: 1, App: "Browser", Title: "Chat", Query: "kiln", Content: filler}
		for i := range places {
			h.Content += fmt.Sprintf("the kiln answer%d. ", i) + filler
		}
		got := FormatHitWithSource(h, 2400)
		for i := range places {
			if !strings.Contains(got, fmt.Sprintf("answer%d.", i)) {
				t.Errorf("%d places: place %d is missing", places, i)
			}
		}
		if want := fmt.Sprintf("part of %d characters", len(h.Content)); !strings.Contains(got, want) {
			t.Errorf("no %q in %.80q", want, got)
		}
	}
	for text, titleOnly := range map[string]bool{"Chat": true, "": true, "Chat: the kiln is hot": false} {
		got := FormatHit(MemoryHit{Source: "episode", RefID: 1, App: "Browser", Title: "Chat", Content: text}, 0)
		if strings.Contains(got, "only a window title") != titleOnly {
			t.Errorf("text %q: %q", text, got)
		}
	}
}

// Whatever its kind and age, a hit says the weekday, date and clock time it was seen.
func TestFormatHits_SayWhenTheyWereSeen(t *testing.T) {
	for _, source := range []string{"episode", "note", "summary", "digest", "thread", "diary"} {
		for _, age := range []time.Duration{0, time.Minute, 5 * time.Hour, 30 * time.Hour, 400 * 24 * time.Hour} {
			at := time.Now().Add(-age)
			got := FormatHits([]MemoryHit{{Source: source, RefID: 1, Content: "see you tomorrow", CreatedAt: at.UTC()}}, 100)[0]
			if want := at.Local().Format("Mon Jan 2 15:04 2006"); !strings.Contains(got, want) {
				t.Errorf("%s from %v ago has no %q: %q", source, age, want, got)
			}
		}
	}
}
