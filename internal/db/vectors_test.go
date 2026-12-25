package db

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// nearVector returns centre moved by random noise, the way passages on one subject sit close together. Input: the source of randomness, the centre and the noise per dimension.
func nearVector(rng *rand.Rand, centre []float32, noise float64) []float32 {
	out := make([]float32, len(centre))
	for i := range out {
		out[i] = centre[i] + float32(rng.NormFloat64()*noise)
	}
	return out
}

// newVectorIndex opens the index over store, failing the test if it cannot.
func newVectorIndex(t *testing.T, store *Store, dim int) *VectorIndex {
	t.Helper()
	index, err := NewVectorIndex(context.Background(), store, dim)
	if err != nil {
		t.Fatalf("NewVectorIndex: %v", err)
	}
	return index
}

// The 8-bit index must rank as an exact float search does, before and after entries are replaced and deleted, and the same again when a new process loads it from the table.
func TestVectorIndex_MatchesAnExactFloatSearch(t *testing.T) {
	const dim, entries, n, tolerance = 768, 2000, 50, 0.005
	ctx := context.Background()
	rng := rand.New(rand.NewSource(1))
	store := newStore(t)
	index := newVectorIndex(t, store, dim)

	centres := make([][]float32, 20)
	for i := range centres {
		centres[i] = nearVector(rng, make([]float32, dim), 1)
	}
	exact := map[string][]float32{}
	add := func(i int) {
		id := fmt.Sprintf("episode:%d", i)
		exact[id] = nearVector(rng, centres[rng.Intn(len(centres))], 0.8)
		if err := index.Add(ctx, id, "text of "+id, exact[id], map[string]string{"domain": "work", "created_at": "2026-01-02 03:04:05"}); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	check := func(index *VectorIndex) {
		t.Helper()
		for range 10 {
			query := nearVector(rng, centres[rng.Intn(len(centres))], 0.8)
			var scores []float64
			for _, vec := range exact {
				scores = append(scores, actRunCosine(query, vec))
			}
			slices.Sort(scores)
			hits, err := index.Search(ctx, query, n, time.Time{}, time.Time{})
			if err != nil || len(hits) != n {
				t.Fatalf("Search returned %d hits, error %v; want %d", len(hits), err, n)
			}
			for rank, hit := range hits {
				if want := actRunCosine(query, exact[hit.ID]); math.Abs(float64(hit.Similarity)-want) > tolerance {
					t.Fatalf("%s scored %.4f, the float vectors give %.4f", hit.ID, hit.Similarity, want)
				}
				if want := scores[len(scores)-1-rank]; math.Abs(float64(hit.Similarity)-want) > tolerance {
					t.Fatalf("rank %d scored %.4f, an exact search has %.4f there", rank, hit.Similarity, want)
				}
				if hit.Content != "text of "+hit.ID || hit.Metadata["domain"] != "work" || hit.Metadata["created_at"] == "" {
					t.Fatalf("hit lost its text or metadata: %+v", hit)
				}
			}
		}
	}

	for i := range entries {
		add(i)
	}
	check(index)
	for i := 0; i < entries; i += 3 {
		id := fmt.Sprintf("episode:%d", i)
		if err := index.Delete(ctx, id); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		delete(exact, id)
	}
	for i := 0; i < entries; i += 2 {
		add(i)
	}
	check(index)
	check(newVectorIndex(t, store, dim))
}

// countingEmbedder returns a different vector for every call and counts the calls.
type countingEmbedder struct{ calls int }

func (c *countingEmbedder) Embed(ctx context.Context, task, text string) ([]float32, error) {
	c.calls++
	return []float32{1, float32(c.calls), 0}, nil
}

// A sweep embeds the newest captures first and stops at its budget, and once everything has a vector another sweep embeds and removes nothing.
func TestReconcileVectors_SettlesOnAnUnchangedStore(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	const captures = 30
	for i := range captures {
		if _, err := store.LogEpisode(ctx, "Code", fmt.Sprintf("file%d.go", i), fmt.Sprintf("editing the parser for the %dth time", i)); err != nil {
			t.Fatalf("LogEpisode: %v", err)
		}
	}
	emb := &countingEmbedder{}
	index := newVectorIndex(t, store, 3)
	store.SetEmbedder(emb)
	store.SetEmbedsAreFree(true)
	store.SetVectorIndex(index)

	if _, err := store.ReconcileVectors(ctx, 10); err != nil {
		t.Fatalf("ReconcileVectors: %v", err)
	}
	if ids := index.IDs(); len(ids) != 10 || !slices.Contains(ids, fmt.Sprintf("episode:%d", captures)) || slices.Contains(ids, "episode:1") {
		t.Fatalf("the first sweep indexed %v, want the 10 newest captures", ids)
	}
	if _, err := store.ReconcileVectors(ctx, 1000); err != nil {
		t.Fatalf("ReconcileVectors: %v", err)
	}
	embedded := emb.calls
	report, err := store.ReconcileVectors(ctx, 1000)
	if err != nil {
		t.Fatalf("ReconcileVectors: %v", err)
	}
	if embedded != captures || emb.calls != embedded || report != (ReconcileReport{}) {
		t.Fatalf("after %d embeds for %d captures, one more sweep made %d and reported %+v", embedded, captures, emb.calls-embedded, report)
	}
}

// A process killed mid-write leaves its write-ahead log behind with the last write cut short. The store must open and find every entry written before that one.
func TestVectorIndex_SurvivesAnAbruptClose(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	store, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	index := newVectorIndex(t, store, 3)
	for i := range 20 {
		if err := index.Add(ctx, fmt.Sprintf("note:%d", i), "text", []float32{1, float32(i), 0}, nil); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}

	// The files are copied while the store is still open, which is what a kill leaves on disk.
	crashed := filepath.Join(t.TempDir(), "db")
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatalf("read %s: %v", path+suffix, err)
		}
		if suffix == "-wal" {
			data = data[:len(data)-100]
		}
		if err := os.WriteFile(crashed+suffix, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", crashed+suffix, err)
		}
	}
	reopened, err := New(crashed)
	if err != nil {
		t.Fatalf("New after a crash: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	hits, err := newVectorIndex(t, reopened, 3).Search(ctx, []float32{1, 5, 0}, 100, time.Time{}, time.Time{})
	if err != nil || len(hits) != 19 || hits[0].ID != "note:5" {
		t.Fatalf("after a crash the search returned %d hits, error %v; want the 19 whole entries with note:5 first: %+v", len(hits), err, hits)
	}
}

// A search limited to a time range must find the nearest entry inside it, however many closer entries lie outside.
func TestVectorIndex_SearchesInsideATimeRange(t *testing.T) {
	const dim, n = 8, 5
	ctx := context.Background()
	rng := rand.New(rand.NewSource(1))
	index := newVectorIndex(t, newStore(t), dim)
	query := nearVector(rng, make([]float32, dim), 1)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for day := range 100 {
		// Later days sit closer to the query, so the range asked for below is never among the nearest overall.
		vec := nearVector(rng, query, 1/float64(day+1))
		created := start.AddDate(0, 0, day).Format("2006-01-02 15:04:05")
		if err := index.Add(ctx, fmt.Sprintf("episode:%d", day), "text", vec, map[string]string{"created_at": created}); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	for _, c := range []struct {
		since, until time.Time
		want         int
	}{
		{start.AddDate(0, 0, 10), start.AddDate(0, 0, 12), 3},
		{time.Time{}, start.AddDate(0, 0, 1), 2},
		{start.AddDate(0, 0, 99), time.Time{}, 1},
		{start.AddDate(1, 0, 0), time.Time{}, 0},
		{time.Time{}, time.Time{}, n},
	} {
		hits, err := index.Search(ctx, query, n, c.since, c.until)
		if err != nil || len(hits) != c.want {
			t.Errorf("%v to %v: %d hits, error %v; want %d", c.since, c.until, len(hits), err, c.want)
		}
		for _, hit := range hits {
			if !inWindow(parseSQLiteTime(hit.Metadata["created_at"]), c.since, c.until) {
				t.Errorf("%s from %s is outside %v to %v", hit.ID, hit.Metadata["created_at"], c.since, c.until)
			}
		}
	}
}
