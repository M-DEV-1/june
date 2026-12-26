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

// sweepEmbedder counts calls, fails on any text containing refuses when set, and runs during inside the first call.
type sweepEmbedder struct {
	calls   int
	refuses *string
	during  func()
}

func (e *sweepEmbedder) Embed(ctx context.Context, task, text string) ([]float32, error) {
	e.calls++
	if f := e.during; f != nil {
		e.during = nil
		f()
	}
	if e.refuses != nil && strings.Contains(text, *e.refuses) {
		return nil, errors.New("no answer")
	}
	return []float32{1, float32(e.calls), 0}, nil
}

func sweepStore(t *testing.T) (*Store, *sweepEmbedder) {
	t.Helper()
	store := newStore(t)
	emb := &sweepEmbedder{}
	store.SetEmbedder(emb)
	if err := store.SetVectorIndex(context.Background(), 3, 0.4); err != nil {
		t.Fatalf("SetVectorIndex: %v", err)
	}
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

// indexed is every vector as "source:id#chunk=text", sorted.
func indexed(t *testing.T, store *Store) []string {
	t.Helper()
	rows, err := store.db.Query(`SELECT source, ref_id, chunk FROM memory_vectors`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var found []passage
	for rows.Next() {
		var p passage
		if err := rows.Scan(&p.source, &p.refID, &p.chunk); err != nil {
			t.Fatal(err)
		}
		found = append(found, p)
	}
	rows.Close()
	var out []string
	for _, p := range found {
		row, err := readSourceRow(context.Background(), store.db, p.source, p.refID)
		if err != nil {
			t.Fatal(err)
		}
		texts := row.passages()
		if p.chunk >= len(texts) {
			t.Fatalf("%s names no passage of its row", p)
		}
		out = append(out, p.String()+"="+texts[p.chunk])
	}
	slices.Sort(out)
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
	must(ReplaceFacts(ctx, store, "one merged fact"))
	_, err = store.db.Exec(`UPDATE episodes SET screen_text = '' WHERE id = ?`, long)
	must(err)
	_, err = store.db.Exec(`DELETE FROM threads`)
	must(err)
	_, err = store.db.Exec(`DELETE FROM nodes WHERE type = 'summary'`)
	must(err)
	check("deleted")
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
	if got := indexed(t, store); len(got) != 0 {
		t.Fatalf("the old text's vector was kept: %v", got)
	}
	sweep(t, store)
	if want := []string{fmt.Sprintf("note:%d#0=new wording", id)}; !slices.Equal(indexed(t, store), want) {
		t.Fatalf("index %v, want %v", indexed(t, store), want)
	}
}

// A sweep skips a text the engine cannot embed, and stops with an error when the engine cannot embed anything.
func TestReconcileVectors_TellsABadTextFromAStoppedEngine(t *testing.T) {
	const notes = 25
	for _, c := range []struct {
		refuses       string
		stored, calls int
		fails         bool
	}{
		{"number 7", notes - 1, notes + 1, false},
		{"", 0, 2, true},
	} {
		ctx := context.Background()
		store, emb := sweepStore(t)
		emb.refuses = &c.refuses
		for i := range notes {
			if _, err := store.LogNote(ctx, fmt.Sprintf("note number %d", i), "fact"); err != nil {
				t.Fatal(err)
			}
		}
		stored, err := store.ReconcileVectors(ctx)
		if stored != c.stored || emb.calls != c.calls || (err != nil) != c.fails {
			t.Errorf("refusing %q: stored %d in %d calls, error %v; want %d in %d", c.refuses, stored, emb.calls, err, c.stored, c.calls)
		}
	}
}
