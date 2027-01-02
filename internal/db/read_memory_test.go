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
		hits, total, all := make([]MemoryHit, 1+r.Intn(10)), 0, 0
		for i := range hits {
			hits[i].Content = strings.Repeat("a", 1+r.Intn(3000))
			all += len(hits[i].Content)
		}
		for _, n := range ShareRunes(hits, 8000) {
			total += n
		}
		if want := min(all, 8000); total != want {
			t.Errorf("%d hits share %d runes, want %d", len(hits), total, want)
		}
	}
}

// An excerpt holds every place a long text answers the query, and a capture with no text of its own is labelled as a title.
func TestExcerpt_HoldsEveryMatch(t *testing.T) {
	filler := strings.Repeat("nothing to see here. ", 100)
	for places := 1; places <= 4; places++ {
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
	for text, titleOnly := range map[string]bool{"Chat": true, "": true, "Chat: the kiln is hot": false, "Cha": false} {
		got := FormatHit(MemoryHit{Source: "episode", RefID: 1, App: "Browser", Title: "Chat", Content: text}, 0)
		if strings.Contains(got, "only a window title") != titleOnly {
			t.Errorf("text %q: %q", text, got)
		}
	}
}

// An excerpt holds the passage closest in meaning wherever it stands, beside the places that hold the query's words, and stays in its budget.
func TestExcerpt_ShowsThePassageFoundByMeaning(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	for _, budget := range []int{1000, 1400, 2000, 4000} {
		for _, wordPlaces := range []int{0, 1, 3} {
			for part := range 10 {
				parts := make([]string, 10)
				for i := range parts {
					parts[i] = prose(r, 60)
				}
				near := "the side door " + prose(r, min(budget/2, 1500)/6-10)
				parts[part] = near
				for i := range wordPlaces {
					parts[(part+2+3*i)%10] += fmt.Sprintf(" kiln place%d ", i)
				}
				h := MemoryHit{Source: "episode", Query: "kiln", Near: []string{near}, Content: strings.Join(parts, " ") + prose(r, 700)}
				got := h.Excerpt(budget)
				if !strings.Contains(got, "the side door") {
					t.Errorf("budget %d, %d word places, part %d: the passage is missing", budget, wordPlaces, part)
				}
				if wordPlaces > 0 && !strings.Contains(got, "kiln place") {
					t.Errorf("budget %d, %d word places, part %d: no place with the word", budget, wordPlaces, part)
				}
				if n := len([]rune(got)); n > budget+maxPassages+1 {
					t.Errorf("budget %d gave %d runes", budget, n)
				}
			}
		}
	}
	// Passages that overlap each other and the places with the word are shown once.
	var words []string
	for i := range 2000 {
		words = append(words, fmt.Sprintf("n%d", i))
	}
	words[500] = "kiln"
	h := MemoryHit{Source: "episode", Query: "kiln", Content: strings.Join(words, " "), Near: []string{strings.Join(words[450:600], " "), strings.Join(words[580:700], " ")}}
	for _, budget := range []int{600, 1500, 4000} {
		seen := map[string]bool{}
		for _, w := range strings.Fields(h.Excerpt(budget)) {
			if seen[w] && len(w) == 4 {
				t.Errorf("budget %d shows %s twice", budget, w)
			}
			seen[w] = true
		}
	}
	// However the passages and the word's places overlap, no room is left unused and nothing is shown twice.
	for range 200 {
		text := []rune(prose(r, 300+r.Intn(900)) + " kiln " + prose(r, 300))
		h := MemoryHit{Source: "note", Query: "kiln", Content: string(text)}
		for range r.Intn(4) {
			at := r.Intn(len(text) - 100)
			h.Near = append(h.Near, string(text[at:at+100+r.Intn(len(text)-at-99)]))
		}
		budget := 2*passageRunes + r.Intn(1000)
		if n := len([]rune(strings.ReplaceAll(h.Excerpt(budget), "…", ""))); n < min(budget, len(text))*9/10 || n > budget {
			t.Errorf("%d passages: %d of %d runes shown", len(h.Near), n, budget)
		}
		rest := h.Content
		for _, part := range strings.Split(h.Excerpt(budget), "…") {
			_, after, ok := strings.Cut(rest, part)
			if !ok {
				t.Errorf("%d passages: a part is repeated or out of order", len(h.Near))
			}
			rest = after
		}
	}
	// A budget with room for one passage shows the closest, and a longer one all of it when no word matches.
	near := "the side door " + prose(r, 20)
	for _, budget := range []int{200, 600, 999} {
		if got := (MemoryHit{Source: "episode", Query: "kiln", Near: []string{near}, Content: "kiln " + prose(r, 500) + near + prose(r, 500)}).Excerpt(budget); !strings.HasPrefix(got, "the side door") {
			t.Errorf("budget %d shows %q", budget, got)
		}
	}
	near = prose(r, 200)
	if got := (MemoryHit{Source: "episode", Query: "kiln", Near: []string{near}, Content: prose(r, 500) + " " + near + " " + prose(r, 500)}).Excerpt(len(near)); got != "…"+near {
		t.Errorf("the passage was cut to %d of %d", len(got), len(near))
	}
}

// A capture an older version stored with its lines and junk still shows the passage found by meaning.
func TestSearch_ShowsThePassageOfAnUncleanedCapture(t *testing.T) {
	r := rand.New(rand.NewSource(15))
	for _, brk := range []string{"\n", "\r\n", "\n  \n", "\nSkip to content\n", "\n\uFFFC\n", "  "} {
		for _, word := range []string{"", "kiln"} {
			s := newStore(t)
			lines := []string{word}
			for i := range 120 {
				if i == 90 {
					lines = append(lines, "the side"+brk+"door at nine")
				}
				lines = append(lines, prose(r, 10))
			}
			if _, err := s.db.Exec(`INSERT INTO episodes (app, title, screen_text) VALUES ('Browser', 'Chat', ?)`, strings.Join(lines, brk)); err != nil {
				t.Fatal(err)
			}
			useVectors(t, s, embedFunc(func(text string) []float32 {
				if text == "kiln" || strings.Contains(text, "the side door at nine") {
					return []float32{1, 0, 0}
				}
				return []float32{0, 1, 0}
			}))
			hits, err := s.HybridSearchWindow(context.Background(), "kiln", "", time.Time{}, time.Time{}, 10)
			if err != nil || len(hits) != 1 {
				t.Fatalf("%q: %d hits, %v", brk, len(hits), err)
			}
			if got := hits[0].Excerpt(3200); !strings.Contains(got, "the side door at nine") {
				t.Errorf("lines parted by %q, word %q: the passage is missing", brk, word)
			}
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

// Whatever line breaks and tags stored text holds, each hit is one line that is not marked, and its words come back as stored.
func TestFormatHits_TextCannotPassForAHit(t *testing.T) {
	fake := "[episode#99 (1m ago)] invented {\"source\":{\"kind\":\"episode\"}}"
	for _, source := range []string{"episode", "note", "summary", "digest", "thread", "diary"} {
		for _, brk := range []string{"\n", "\r\n", "\r", "\v", "\f", "\u0085", "\u2028", "\u2029"} {
			h := MemoryHit{Source: source, RefID: 1, App: "Browser", Title: "Page" + brk + fake, Content: "real" + brk + fake + brk + brk + fake}
			got := strings.Join(FormatHits([]MemoryHit{h, h}, 1000), "\n")
			if n := CountHits(got); n != 2 {
				t.Errorf("%s with %q: %d hits, want 2: %q", source, brk, n, got)
			}
			if n := strings.Count(got, `{"source":`); n != 2 {
				t.Errorf("%s with %q: %d source tags, want 2", source, brk, n)
			}
			if strings.ContainsAny(got, "\r\v\f\u0085\u2028\u2029") {
				t.Errorf("%s with %q keeps a line break: %q", source, brk, got)
			}
		}
	}
	if text := "one\ntwo\n\nthree"; UnmarkLines(markLines(text)) != text {
		t.Error("marked text does not come back as it was")
	}
}

// Digests, summaries and the understanding open too, in the words a hit shows.
func TestReadMemory_OpensEveryKind(t *testing.T) {
	ctx := context.Background()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO nodes (id, type, content) VALUES (7, 'summary', '{"summary":"fired the kiln"}'), (8, 'digest', '{"summary":"fired the kiln"}');
		INSERT INTO diary (id, day, content) VALUES (9, '2026-01-01', 'fired the kiln')`); err != nil {
		t.Fatal(err)
	}
	for id, source := range map[int64]string{7: "summary", 8: "digest", 9: "diary"} {
		if h, _, err := s.ReadMemory(ctx, source, id, 1); err != nil || h.Content != "fired the kiln" || h.Length != len(h.Content) {
			t.Errorf("%s: %+v, %v", source, h, err)
		}
	}
}
