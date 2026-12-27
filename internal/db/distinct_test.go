package db

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/memory"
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

// A capture is found by one word of its title however many other words the query has, after the captures that hold more of it. One word of a text or a note is still a coincidence.
func TestSearch_MatchesOnItsWordsBestFirst(t *testing.T) {
	ctx := context.Background()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewSource(4))
	names := []string{"quadrille", "ostler", "vellum", "tansy", "gimlet"}
	titled, both := map[string]int64{}, map[string]int64{}
	for i, name := range names {
		if titled[name], err = s.LogEpisode(ctx, "Browser", name+" window", prose(r, 40)); err != nil {
			t.Fatal(err)
		}
		if both[name], err = s.LogEpisode(ctx, "Browser", fmt.Sprintf("page%c", 'a'+i), prose(r, 900)+" "+name+" topic"+name+" "+prose(r, 900)); err != nil {
			t.Fatal(err)
		}
		if _, err = s.LogEpisode(ctx, "Editor", fmt.Sprintf("draft%c", 'a'+i), prose(r, 20)+" lone"+name); err != nil {
			t.Fatal(err)
		}
		if _, err = s.LogNote(ctx, "a note about lone"+name, "fact"); err != nil {
			t.Fatal(err)
		}
	}
	for range 60 {
		name := names[r.Intn(len(names))]
		words := []string{name}
		for i := range 2 + r.Intn(5) {
			words = append(words, fmt.Sprintf("absent%d", i))
		}
		search := func(words []string) (ids []int64) {
			r.Shuffle(len(words), func(i, j int) { words[i], words[j] = words[j], words[i] })
			hits, err := s.HybridSearch(ctx, strings.Join(words, " "), "", 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hits {
				ids = append(ids, h.RefID)
			}
			return ids
		}
		if got, want := search(words), []int64{titled[name]}; !slices.Equal(got, want) {
			t.Errorf("%v: found %v, want %v", words, got, want)
		}
		if got, want := search(append(words, "topic"+name)), []int64{both[name], titled[name]}; !slices.Equal(got, want) {
			t.Errorf("%v with its topic: found %v, want %v", words, got, want)
		}
		if got := search([]string{"lone" + name, "absent1", "absent2"}); len(got) != 0 {
			t.Errorf("one word of a text found %v", got)
		}
	}
}

// recall by subject shows the captures query_memory shows, after the subject's threads.
func TestRecallSubject_ReadsCapturesAsSearchDoes(t *testing.T) {
	ctx := context.Background()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewSource(5))
	if _, err := s.UpsertThread(ctx, memory.ThreadUpdate{Subject: "Mirelle Quade", Kind: "project", State: "building a kiln"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogEpisode(ctx, "Browser", "Mirelle Quade", prose(r, 1200)+" the kiln opens at six "+prose(r, 100)); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		if _, err := s.LogEpisode(ctx, "Browser", fmt.Sprintf("(%d) Mirelle Quade", i), ""); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := s.RecallSubject(ctx, "Mirelle Quade kiln", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Source != "thread" || !strings.Contains(FormatHits(hits, 8000)[1], "the kiln opens at six") {
		t.Errorf("got %d hits: %.300q", len(hits), FormatHits(hits, 8000))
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
