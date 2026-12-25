package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"june/internal/memory"
)

// sweepEmbedder counts calls, fails with err when set, and runs during inside the first call.
type sweepEmbedder struct {
	calls  int
	err    error
	during func()
}

func (e *sweepEmbedder) Embed(ctx context.Context, task, text string) ([]float32, error) {
	e.calls++
	if f := e.during; f != nil {
		e.during = nil
		f()
	}
	return []float32{1, float32(e.calls), 0}, e.err
}

func sweepStore(t *testing.T) (*Store, *sweepEmbedder) {
	t.Helper()
	store := newStore(t)
	emb := &sweepEmbedder{}
	store.SetEmbedder(emb)
	store.SetVectorIndex(newVectorIndex(t, store, 3))
	return store, emb
}

func sweep(t *testing.T, store *Store) int {
	t.Helper()
	stored, err := store.ReconcileVectors(context.Background())
	if err != nil {
		t.Fatalf("ReconcileVectors: %v", err)
	}
	return stored
}

// indexed is every vector as "id=text", sorted.
func indexed(t *testing.T, store *Store) []string {
	t.Helper()
	rows, err := store.db.Query(`SELECT id || '=' || content FROM memory_vectors ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// Whatever was saved, changed or deleted, one sweep makes the index match the store and a second does nothing.
func TestReconcileVectors_MatchesTheStoreAfterAnyWrite(t *testing.T) {
	ctx := context.Background()
	store, emb := sweepStore(t)
	check := func(step string) {
		t.Helper()
		sweep(t, store)
		got, calls := indexed(t, store), emb.calls
		if stored := sweep(t, store); stored != 0 || emb.calls != calls {
			t.Fatalf("%s: a second sweep stored %d", step, stored)
		}
		// A store indexed from nothing is what the index should equal.
		if _, err := store.db.Exec(`DELETE FROM memory_vectors`); err != nil {
			t.Fatal(err)
		}
		sweep(t, store)
		if want := indexed(t, store); !slices.Equal(got, want) {
			t.Fatalf("%s: index %v, want %v", step, got, want)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	note, err := store.LogNote(ctx, "the user likes tea", "fact")
	must(err)
	other, err := store.LogNote(ctx, "the user likes cocoa", "fact")
	must(err)
	long, err := store.LogEpisode(ctx, "Code", "main.go", strings.Repeat("parser work on the index ", 200))
	must(err)
	_, err = store.LogEpisode(ctx, "Code", "a.go", "short capture")
	must(err)
	thread, err := store.UpsertThread(ctx, memory.ThreadUpdate{Subject: "launch", Kind: "work", State: "planning"})
	must(err)
	must(store.LogSemanticNode(ctx, memory.TaskSummary{TaskName: "t", Summary: "wrote the sweep"}))
	check("saved")

	must(store.UpdateNote(ctx, note, "the user likes coffee"))
	must(store.UpdateThreadState(ctx, thread, "shipped"))
	_, err = store.UpsertThread(ctx, memory.ThreadUpdate{Subject: "launch", Kind: "work", State: "announced"})
	must(err)
	_, err = store.db.Exec(`UPDATE episodes SET screen_text = 'now short' WHERE id = ?`, long)
	must(err)
	check("changed")

	must(store.DeleteNote(ctx, other))
	must(store.ReplaceAllNotes(ctx, []string{"one merged fact"}))
	_, err = store.db.Exec(`UPDATE episodes SET screen_text = '' WHERE id = ?`, long)
	must(err)
	_, err = store.db.Exec(`DELETE FROM threads`)
	must(err)
	_, err = store.db.Exec(`DELETE FROM nodes WHERE type = 'summary'`)
	must(err)
	check("deleted")
}

// A search must not return an entry whose row was deleted after the vectors were loaded.
func TestReconcileVectors_SearchSkipsDeletedRows(t *testing.T) {
	ctx := context.Background()
	store, _ := sweepStore(t)
	var ids []int64
	for i := range 3 {
		id, err := store.LogNote(ctx, fmt.Sprintf("fact %d", i), "fact")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	sweep(t, store)
	index := store.vectorIndex.(*VectorIndex)
	search := func() []Result {
		hits, err := index.Search(ctx, []float32{1, 1, 0}, 2, parseSQLiteTime(""), parseSQLiteTime(""))
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	first := search()[0].ID
	if err := store.DeleteNote(ctx, ids[2]); err != nil {
		t.Fatal(err)
	}
	for _, hit := range search() {
		if hit.ID == "" || (hit.ID == first && first == fmt.Sprintf("note:%d", ids[2])) {
			t.Fatalf("search returned a deleted entry: %+v", hit)
		}
	}
}

// A row edited while it is being embedded must not keep the old text's vector.
func TestReconcileVectors_DropsAVectorOvertakenByAnEdit(t *testing.T) {
	ctx := context.Background()
	store, emb := sweepStore(t)
	id, err := store.LogNote(ctx, "old wording", "fact")
	if err != nil {
		t.Fatal(err)
	}
	emb.during = func() {
		if err := store.UpdateNote(ctx, id, "new wording"); err != nil {
			t.Error(err)
		}
	}
	sweep(t, store)
	sweep(t, store)
	if want := []string{fmt.Sprintf("note:%d=new wording", id)}; !slices.Equal(indexed(t, store), want) {
		t.Fatalf("index %v, want %v", indexed(t, store), want)
	}
}

// A sweep whose embedding engine has gone stops at the first refusal.
func TestReconcileVectors_StopsWhenTheEmbedEngineHasGone(t *testing.T) {
	ctx := context.Background()
	store, emb := sweepStore(t)
	emb.err = errors.New("embed engine: closed")
	for i := range 25 {
		if _, err := store.LogNote(ctx, fmt.Sprintf("note number %d", i), "fact"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ReconcileVectors(ctx); err == nil || emb.calls != 1 {
		t.Fatalf("error %v after %d calls, want an error after 1", err, emb.calls)
	}
}
