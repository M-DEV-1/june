package db

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// prose is n invented words that no query uses.
func prose(r *rand.Rand, n int) string {
	words := make([]string, n)
	for i := range words {
		words[i] = fmt.Sprintf("w%dx", r.Intn(5000))
	}
	return strings.Join(words, " ")
}

// However many near-copies of a window's title a store holds, a search shows the long capture of that window and what was said in it, whatever its place in the text.
func TestSearch_CopiesDoNotCrowdOutTheCapture(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(1))
	for _, copies := range []int{0, 5, 40, 150} {
		for _, before := range []int{0, 300, 1500} {
			s, err := New(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			want := "the kiln opens at half past six"
			id, err := s.LogEpisode(ctx, "Browser", "Mirelle Quade", prose(r, before)+" about the kiln "+prose(r, 25)+" "+want+" "+prose(r, 200))
			if err != nil {
				t.Fatal(err)
			}
			for i := range copies {
				title := fmt.Sprintf("(%d) Mirelle Quade", i)
				if _, err := s.LogEpisode(ctx, "Browser", title, title); err != nil {
					t.Fatal(err)
				}
			}
			var hits []MemoryHit
			for _, query := range []string{"Mirelle Quade", "Mirelle Quade kiln"} {
				if hits, err = s.HybridSearch(ctx, query, "", 10); err != nil {
					t.Fatal(err)
				}
				if len(hits) != 1 || hits[0].RefID != id {
					t.Fatalf("%q, %d copies, %d words before: %d hits, want the capture alone", query, copies, before, len(hits))
				}
			}
			if got := FormatHitWithSource(hits[0], ShareRunes(hits, 8000)[0]); !strings.Contains(got, want) {
				t.Errorf("%d copies, %d words before: the passage is missing", copies, before)
			}
		}
	}
}

// Captures that differ in what they say about the query are all kept, and so is every fact.
func TestDistinctMoments_KeepsWhatDiffers(t *testing.T) {
	now := time.Now()
	c := func(source string, id int64, content string, age time.Duration) rrfCandidate {
		return rrfCandidate{passage: passage{source: source, refID: id}, content: content, app: "Browser", createdAt: now.Add(-age)}
	}
	long := strings.TrimSpace(strings.Repeat("alpha beta gamma delta ", 5)) + " " + prose(rand.New(rand.NewSource(2)), 200)
	for _, tc := range []struct {
		name  string
		cands []rrfCandidate
		want  []int64
	}{
		{"the newer copy holds the older one", []rrfCandidate{c("episode", 1, long, 2*time.Hour), c("episode", 2, long+" ending", time.Hour)}, []int64{2}},
		{"a newer copy that lacks a word", []rrfCandidate{c("episode", 1, long+" ending", 2*time.Hour), c("episode", 2, long, time.Hour)}, []int64{2}},
		{"a new word in the newer one", []rrfCandidate{c("episode", 1, long, 2*time.Hour), c("episode", 2, "alpha beta novel", time.Hour)}, []int64{1, 2}},
		{"only the older one holds a query word", []rrfCandidate{c("episode", 1, long+" kiln", 2*time.Hour), c("episode", 2, long, time.Hour)}, []int64{1}},
		{"equal facts", []rrfCandidate{c("note", 1, "alpha", 0), c("note", 2, "alpha", 0)}, []int64{1, 2}},
	} {
		var got []int64
		for _, k := range distinctMoments(tc.cands, []string{"kiln"}, 10) {
			got = append(got, k.refID)
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s: kept %v, want %v", tc.name, got, tc.want)
		}
	}
}

// BenchmarkHybridSearchWindow_LargeStore is one search over 25,000 captures of which a fifth match.
func BenchmarkHybridSearchWindow_LargeStore(b *testing.B) {
	s, err := New(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewSource(1))
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := range 25000 {
		text, title := prose(r, 200), fmt.Sprintf("Window %d", i)
		if i%5 == 0 {
			title = fmt.Sprintf("Mirelle Quade page %d", i)
			text = "kiln " + prose(r, 1300)
		}
		if _, err := tx.Exec(`INSERT INTO episodes (app, title, screen_text) VALUES ('Browser', ?, ?)`, title, text); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := s.HybridSearch(context.Background(), "Mirelle Quade kiln", "", 10); err != nil {
			b.Fatal(err)
		}
	}
}
