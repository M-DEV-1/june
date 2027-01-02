package db

import (
	"context"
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

// addNote saves a note dated at, with vec as its one vector.
func addNote(t *testing.T, store *Store, text string, at time.Time, vec []float32) passage {
	t.Helper()
	ctx := context.Background()
	id, err := store.LogNote(ctx, text, "fact")
	if err != nil {
		t.Fatalf("LogNote: %v", err)
	}
	if err := store.SetNoteTime(ctx, id, at); err != nil {
		t.Fatalf("SetNoteTime: %v", err)
	}
	row, err := readSourceRow(ctx, store.db, "note", id)
	if err != nil {
		t.Fatalf("readSourceRow: %v", err)
	}
	if n, err := store.storeVectors(ctx, row, [][]float32{vec}, len(vec)); n != 1 || err != nil {
		t.Fatalf("storeVectors stored %d, error %v", n, err)
	}
	return passage{source: "note", refID: id}
}

// The 8-bit index must rank as an exact float search does, before and after entries are deleted and added.
func TestNearest_MatchesAnExactFloatSearch(t *testing.T) {
	const dim, entries, n, tolerance = 768, 600, 50, 0.005
	ctx := context.Background()
	rng := rand.New(rand.NewSource(1))
	store := newStore(t)

	centres := make([][]float32, 20)
	for i := range centres {
		centres[i] = nearVector(rng, make([]float32, dim), 1)
	}
	exact := map[passage][]float32{}
	add := func() {
		vec := nearVector(rng, centres[rng.Intn(len(centres))], 0.8)
		exact[addNote(t, store, time.Duration(rng.Int63()).String(), time.Now(), vec)] = vec
	}
	check := func() {
		t.Helper()
		for range 10 {
			query := nearVector(rng, centres[rng.Intn(len(centres))], 0.8)
			var scores []float64
			for _, vec := range exact {
				scores = append(scores, actRunCosine(query, vec))
			}
			slices.Sort(scores)
			hits, err := store.nearest(ctx, query, n, "", time.Time{}, time.Time{})
			if err != nil || len(hits) != n {
				t.Fatalf("nearest returned %d hits, error %v; want %d", len(hits), err, n)
			}
			for rank, hit := range hits {
				if want := actRunCosine(query, exact[hit.passage]); math.Abs(hit.score-want) > tolerance {
					t.Fatalf("%s scored %.4f, the float vectors give %.4f", hit, hit.score, want)
				}
				if want := scores[len(scores)-1-rank]; math.Abs(hit.score-want) > tolerance {
					t.Fatalf("rank %d scored %.4f, an exact search has %.4f there", rank, hit.score, want)
				}
			}
		}
	}

	for range entries {
		add()
	}
	check()
	for p := range exact {
		if p.refID%3 == 0 {
			if err := store.DeleteNote(ctx, p.refID); err != nil {
				t.Fatalf("DeleteNote: %v", err)
			}
			delete(exact, p)
		}
	}
	for range entries / 4 {
		add()
	}
	check()
}

// A process killed mid-write leaves its write-ahead log behind with the last write cut short. The store must open, and one sweep must finish the index.
func TestReconcileVectors_FinishesAfterAnAbruptClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	store, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	for i := range 20 {
		addNote(t, store, "note "+time.Duration(i).String(), time.Now(), []float32{1, float32(i), 0})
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
	if before := len(indexed(t, reopened)); before != 19 {
		t.Fatalf("after a crash the index holds %d entries, want the 19 whole ones", before)
	}
	useVectors(t, reopened, fakeHybridEmbedder{})
	if after := len(indexed(t, reopened)); after != 20 {
		t.Fatalf("a sweep after a crash left %d entries, want 20", after)
	}
}

// A search limited to a time range must find the nearest rows inside it, however many closer ones lie outside.
func TestNearest_SearchesInsideATimeRange(t *testing.T) {
	const dim, n = 8, 5
	rng := rand.New(rand.NewSource(1))
	store := newStore(t)
	query := nearVector(rng, make([]float32, dim), 1)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	dates := map[passage]time.Time{}
	for day := range 100 {
		// Later days sit closer to the query, so the range asked for below is never among the nearest overall.
		at := start.AddDate(0, 0, day)
		dates[addNote(t, store, at.String(), at, nearVector(rng, query, 1/float64(day+1)))] = at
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
		hits, err := store.nearest(context.Background(), query, n, "", c.since, c.until)
		if err != nil || len(hits) != c.want {
			t.Errorf("%v to %v: %d hits, error %v; want %d", c.since, c.until, len(hits), err, c.want)
		}
		for _, hit := range hits {
			if at := dates[hit.passage]; at.Before(c.since) || !c.until.IsZero() && at.After(c.until) {
				t.Errorf("%s from %s is outside %v to %v", hit, at, c.since, c.until)
			}
		}
	}
}
