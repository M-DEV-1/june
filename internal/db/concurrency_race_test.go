package db_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"june/internal/db"
)

// fakeEmbed returns a fixed-size vector so HybridSearch's vector path can run under -race without a network.
type fakeEmbed struct{}

func (fakeEmbed) Embed(ctx context.Context, task, text string) ([]float32, error) {
	v := make([]float32, 8)
	for i := range v {
		v[i] = float32(len(text)%7) * 0.1
	}
	return v, nil
}

// TestConcurrentLogEpisodeAndHybridSearch hammers write + search under -race. Catches unlocked embedder field access and map races in the vector half.
func TestConcurrentLogEpisodeAndHybridSearch(t *testing.T) {
	// File-backed DB (not :memory:): each pool connection must see the same schema under concurrent LogEpisode + HybridSearch. Plain :memory: is per-connection in database/sql + modernc/sqlite.
	path := filepath.Join(t.TempDir(), "race.db")
	store, err := db.New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// One connection avoids SQLITE_BUSY noise; -race still covers goroutine interleaving on embedder fields and the vector index.
	store.DB().SetMaxOpenConns(1)

	store.SetEmbedder(fakeEmbed{})
	index, err := db.NewVectorIndex(context.Background(), store, 8)
	if err != nil {
		t.Fatal(err)
	}
	store.SetVectorIndex(index)

	ctx := context.Background()
	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	// Writers: many LogEpisode while sweeps run.
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := store.LogEpisode(ctx, "Code", fmt.Sprintf("file%d.go", i),
				fmt.Sprintf("editing hybrid search path number %d with enough words to keep", i))
			if err != nil {
				errCh <- err
			}
		}(i)
	}

	// Readers: HybridSearch / RetrieveRelevant while embeds land.
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.HybridSearch(ctx, "hybrid search", "", 5); err != nil {
				errCh <- err
			}
			if _, err := store.RetrieveRelevant(ctx, "hybrid", 3); err != nil {
				errCh <- err
			}
		}()
	}

	// notes + summaries in parallel
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := store.LogNote(ctx, fmt.Sprintf("fact number %d about dark mode preference", i), "preference"); err != nil {
				errCh <- err
			}
		}(i)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if _, err := store.ReconcileVectors(ctx); err != nil {
				errCh <- err
			}
		}
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("timeout waiting for concurrent ops")
	}

	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Errorf("concurrent op: %v", err)
		}
	}
}
