package db

// hybrid_test.go lives in package db (white-box), not db_test, because it needs the store's own handle and unexported helpers (ensureNode) to set up and check what HybridSearch does.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// newStore opens a throwaway in-memory store, closed when the test ends. Every test in this package uses it; the in-memory pool is pinned to one connection (see New) so concurrent readers see the same database.
func newStore(t *testing.T) *Store {
	t.Helper()
	store, err := New(":memory:")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// --- HybridSearch: Store-level integration tests, with a fake embedder ---

// fakeHybridEmbedder gives each text the vector in vectors, and [0 0 1] to any other.
type fakeHybridEmbedder map[string][]float32

func (f fakeHybridEmbedder) Embed(ctx context.Context, task, text string) ([]float32, error) {
	if v, ok := f[text]; ok {
		return v, nil
	}
	return []float32{0, 0, 1}, nil
}

// useVectors turns on search by meaning with emb, and embeds what store holds.
func useVectors(t *testing.T, store *Store, emb embedder) {
	t.Helper()
	store.SetEmbedder(emb)
	if err := store.SetVectorIndex(context.Background(), 3, 0.55); err != nil {
		t.Fatalf("SetVectorIndex: %v", err)
	}
	sweep(t, store)
}

// erroringEmbedder always fails Embed — used to prove HybridSearch degrades to lexical-only instead of erroring out entirely when the semantic half is unavailable (e.g. daemon-down over IPC in production).
type erroringEmbedder struct{}

func (erroringEmbedder) Embed(ctx context.Context, task, text string) ([]float32, error) {
	return nil, fmt.Errorf("embed unavailable")
}

// TestHybridSearch_EmbedFails_DegradesToLexicalOnly verifies an embed error doesn't fail the whole HybridSearch call — it degrades to lexical-only fusion instead, since query_memory should still work off FTS5 alone.
func TestHybridSearch_EmbedFails_DegradesToLexicalOnly(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)

	if _, err := store.LogNote(ctx, "the user likes writing golang", "fact"); err != nil {
		t.Fatalf("LogNote: %v", err)
	}
	useVectors(t, store, fakeHybridEmbedder{})
	store.SetEmbedder(erroringEmbedder{})

	hits, err := store.HybridSearch(ctx, "golang", "", 10)
	if err != nil {
		t.Fatalf("expected HybridSearch to degrade gracefully, got error: %v", err)
	}
	found := false
	for _, h := range hits {
		if h.Content == "the user likes writing golang" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected the lexical hit to still surface despite the embed failure, got: %+v", hits)
	}
}

// TestHybridSearch_TwoTermQuery_KeepsHitMatchingOneTerm is the other side of the floor: a two-word question is how people ask about one thing, not a demand that both words appear. Requiring both turned every two-term query into a strict AND, so "june daemon" stopped matching "the daemon crashed at startup" — the floor has to scale with the query, not sit at a flat two terms.
func TestHybridSearch_TwoTermQuery_KeepsHitMatchingOneTerm(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)

	if _, err := store.LogNote(ctx, "the daemon crashed at startup", "fact"); err != nil {
		t.Fatalf("LogNote: %v", err)
	}

	hits, err := store.HybridSearch(ctx, "june daemon", "", 10)
	if err != nil {
		t.Fatalf("HybridSearch: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("expected the one-term note to survive a two-term query, got %d hits: %+v", len(hits), hits)
	}
}

// TestHybridSearch_AbsentTopicQuery_ReturnsNoJunkRows is the combined relevance-floor property both the similarity floor and the lexical term-overlap floor exist for: a multi-term query about a topic genuinely absent from the store returns zero hits, not 10 padded rows the model would confabulate an answer from — even though the store has content, and even though a weak vector match and single-term lexical matches both exist for it.
func TestHybridSearch_AbsentTopicQuery_ReturnsNoJunkRows(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)

	if _, err := store.LogNote(ctx, "the user likes hiking on weekends", "fact"); err != nil {
		t.Fatalf("LogNote: %v", err)
	}
	if _, err := store.LogNote(ctx, "the user works with docker containers", "fact"); err != nil {
		t.Fatalf("LogNote: %v", err)
	}
	// This note shares exactly one term with the query, so FTS5 really does return it and the term-overlap floor is what removes it. Without a row like this the lexical half of the property is never exercised: no term overlaps at all, FTS5 returns nothing, and the floor is never reached.
	if _, err := store.LogNote(ctx, "the user pays a quarterly gym membership", "fact"); err != nil {
		t.Fatalf("LogNote: %v", err)
	}

	// Every note sits at a cosine of 0.4 to the query, under the floor.
	useVectors(t, store, fakeHybridEmbedder{"quarterly tax filing deadline": {0, 0.9165, 0.4}})

	hits, err := store.HybridSearch(ctx, "quarterly tax filing deadline", "", 10)
	if err != nil {
		t.Fatalf("HybridSearch: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("expected zero hits for a topic absent from the store, got %d: %+v", len(hits), hits)
	}
}

// TestHybridSearch_VectorOnlyMatch_SurfacesSemanticHit proves the "vector recall" half of the hybrid property: an item close in meaning to the query that shares no keyword with the query, and so FTS5 alone would never find, still appears in HybridSearch's fused results.
func TestHybridSearch_VectorOnlyMatch_SurfacesSemanticHit(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)

	if _, err := store.LogNote(ctx, "that GPU rabbit hole from last week", "fact"); err != nil {
		t.Fatalf("LogNote: %v", err)
	}
	useVectors(t, store, fakeHybridEmbedder{})

	hits, err := store.HybridSearch(ctx, "cuda debugging session", "", 10)
	if err != nil {
		t.Fatalf("HybridSearch: %v", err)
	}
	found := false
	for _, h := range hits {
		if h.Content == "that GPU rabbit hole from last week" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected the vector-only semantic hit to surface in fused results, got: %+v", hits)
	}
}

// backdateEpisode directly rewrites an episode's created_at into the past, so tests exercising age-based queries don't have to race real wall-clock second boundaries.
func backdateEpisode(t *testing.T, store *Store, id int64, age time.Duration) {
	t.Helper()
	if _, err := store.db.Exec(`UPDATE episodes SET created_at = datetime('now', '-' || ? || ' seconds') WHERE id = ?`, int64(age.Seconds()), id); err != nil {
		t.Fatalf("backdateEpisode: %v", err)
	}
}

// TestHybridSearch_DigestShadowsItsOwnReparentedSummary verifies that when a compacted day's digest and its (now-reparented, still-live) summary both match a query, HybridSearch returns only the digest — otherwise the same day's content would appear twice in a 10-row result.
func TestHybridSearch_DigestShadowsItsOwnReparentedSummary(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)

	dayID, err := store.ensureNode(ctx, 0, "day", "2026-08-16")
	if err != nil {
		t.Fatalf("ensureNode(day): %v", err)
	}
	summaryID, err := store.ensureNode(ctx, dayID, "summary", "worked on uniqueshadowterm project")
	if err != nil {
		t.Fatalf("ensureNode(summary): %v", err)
	}

	if err := store.ReplaceSummariesWithDigest(ctx, dayID, []int64{summaryID}, "uniqueshadowterm day summary"); err != nil {
		t.Fatalf("ReplaceSummariesWithDigest: %v", err)
	}

	hits, err := store.HybridSearch(ctx, "uniqueshadowterm", "", 10)
	if err != nil {
		t.Fatalf("HybridSearch: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("expected exactly 1 hit (the digest shadowing its reparented summary), got %d: %+v", len(hits), hits)
	}
	if hits[0].Source != "digest" {
		t.Errorf("expected the surviving hit to be the digest, got source=%s", hits[0].Source)
	}
}

// A fact confirmed today is found by a search over the last day, by its words and by its meaning, however old it is and whenever it was embedded.
func TestHybridSearchWindow_DatesAFactByItsLastConfirmation(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	id, err := store.LogNote(ctx, "Orla keeps bees", "fact")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetNoteTime(ctx, id, time.Now().AddDate(0, -1, 0)); err != nil {
		t.Fatal(err)
	}
	useVectors(t, store, fakeHybridEmbedder{})
	for _, query := range []string{"bees", "insects"} {
		for _, confirmed := range []int{0, 1} {
			if confirmed == 1 {
				if _, err := store.LogNote(ctx, "Orla keeps bees", "fact"); err != nil {
					t.Fatal(err)
				}
			} else if err := store.SetNoteTime(ctx, id, time.Now().AddDate(0, -1, 0)); err != nil {
				t.Fatal(err)
			}
			hits, err := store.HybridSearchWindow(ctx, query, "", time.Now().AddDate(0, 0, -1), time.Time{}, 10)
			if err != nil || len(hits) != confirmed {
				t.Errorf("%q with %d confirmations today: %d hits, error %v", query, confirmed, len(hits), err)
			}
		}
	}
}

// --- HybridSearchWindow: time-windowed retrieval ---

// TestHybridSearchWindow_SparseWindow_SurfacesInWindowEpisodeSQLSide is the core "what was I doing Tuesday afternoon" property: an episode inside a sparse window must surface even when enough better-ranking out-of-window matches exist to fill the lexical top-10 on their own. Filtering after top-k would return nothing here — the window has to constrain the SQL itself.
func TestHybridSearchWindow_SparseWindow_SurfacesInWindowEpisodeSQLSide(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)

	// 12 fresh episodes that out-rank the old one on FTS (the term appears twice), so an implementation that filters the top-10 after ranking never sees the in-window row.
	for i := 0; i < 12; i++ {
		if _, err := store.LogEpisode(ctx, "Code", fmt.Sprintf("compose-%d.yaml", i), "docker compose deploy to the docker swarm"); err != nil {
			t.Fatalf("LogEpisode fresh %d: %v", i, err)
		}
	}
	oldID, err := store.LogEpisode(ctx, "Code", "registry.go", "debugging the registry migration in docker")
	if err != nil {
		t.Fatalf("LogEpisode old: %v", err)
	}
	backdateEpisode(t, store, oldID, 72*time.Hour)

	now := time.Now()
	hits, err := store.HybridSearchWindow(ctx, "docker", "", now.Add(-73*time.Hour), now.Add(-71*time.Hour), 10)
	if err != nil {
		t.Fatalf("HybridSearchWindow: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("expected exactly the one in-window episode, got %d hits: %+v", len(hits), hits)
	}
	if !strings.Contains(hits[0].Content, "registry migration") {
		t.Errorf("expected the backdated in-window episode, got: %+v", hits[0])
	}
}

// Consolidation merges facts into fewer, better-worded ones, but a merge is a model's summary and the originals are the source. On 2026-09-03 the store held 19 facts after 28 consolidation runs, and nothing on disk could say what those runs had folded away. The replaced facts now move to notes_archive with the time they were archived, so a wrong merge can be traced and undone. Storage is not a concern: every note in the store together is about 115 KB.
func TestReplaceAllNotes_ArchivesTheOldFacts(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	for _, c := range []string{"the user likes tea", "the user likes coffee"} {
		if _, err := store.LogNote(ctx, c, "fact"); err != nil {
			t.Fatal(err)
		}
	}
	if err := ReplaceFacts(ctx, store, "the user likes tea and coffee"); err != nil {
		t.Fatalf("ReplaceAllNotes: %v", err)
	}
	archived, err := store.ArchivedNotes(ctx)
	if err != nil {
		t.Fatalf("ArchivedNotes: %v", err)
	}
	if len(archived) != 2 {
		t.Fatalf("archived = %d rows, want the 2 replaced facts", len(archived))
	}
	got := map[string]bool{}
	for _, a := range archived {
		got[a.Content] = true
		if a.ArchivedAt.IsZero() {
			t.Errorf("archived note %q has no archived_at", a.Content)
		}
	}
	if !got["the user likes tea"] || !got["the user likes coffee"] {
		t.Fatalf("archived contents = %v, want both originals", got)
	}
}

type funcEmbedder func(string) []float32

func (f funcEmbedder) Embed(_ context.Context, _, text string) ([]float32, error) {
	return f(text), nil
}

// A search of one domain still finds that domain when the other holds more and better matches, by words and by meaning.
func TestHybridSearch_DomainFilterAppliesBeforeTheCut(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	add := func(domain, text string) {
		id, err := store.LogEpisode(ctx, "App", text, text)
		if err != nil {
			t.Fatalf("LogEpisode: %v", err)
		}
		if _, err := store.db.Exec(`UPDATE episodes SET domain = ? WHERE id = ?`, domain, id); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.Exec(`INSERT INTO nodes (type, content, domain) VALUES ('summary', ?, ?)`, "summary of "+text, domain); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 * lexicalListSize {
		add("work", fmt.Sprintf("kiln kiln %d", i))
	}
	add("personal", "a long evening spent reading about which kiln would fit in the garden shed")
	found := func(query string) (sources []string) {
		hits, err := store.HybridSearch(ctx, query, "personal", 10)
		if err != nil {
			t.Fatalf("HybridSearch: %v", err)
		}
		for _, h := range hits {
			if h.Domain != "personal" {
				t.Fatalf("a %q hit from the other domain: %q", h.Domain, h.Content)
			}
			sources = append(sources, h.Source)
		}
		slices.Sort(sources)
		return sources
	}
	want := []string{"episode", "summary"}
	if got := found("kiln"); !slices.Equal(got, want) {
		t.Errorf("by words: %v, want %v", got, want)
	}
	useVectors(t, store, funcEmbedder(func(text string) []float32 {
		if strings.Contains(text, "garden") {
			return []float32{0.8, 0.6, 0}
		}
		return []float32{1, 0, 0}
	}))
	if got := found("pottery"); !slices.Equal(got, want) {
		t.Errorf("by meaning: %v, want %v", got, want)
	}
}
