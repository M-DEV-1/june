package db

import (
	"context"
	"errors"
	"fmt"
	"june/internal/memory"
	"strings"
	"testing"
	"time"
)

// fakeConsolidator is a NoteConsolidator double that never calls a real model. Input: nothing until called. Output: the canned out/err this test set, and it remembers whether it was called and what it was asked to consolidate.
type fakeConsolidator struct {
	out    []string
	err    error
	gotIn  []string
	called bool
}

func (f *fakeConsolidator) ConsolidateNotes(ctx context.Context, notes []string) ([]memory.MergedNote, error) {
	f.called = true
	f.gotIn = notes
	return MergeAll(f.out, len(notes)), f.err
}

// MergeAll builds a merged set in which every fact comes from all n facts the model was shown.
func MergeAll(texts []string, n int) []memory.MergedNote {
	from := make([]int, n)
	for i := range from {
		from[i] = i + 1
	}
	var out []memory.MergedNote
	for _, text := range texts {
		out = append(out, memory.MergedNote{Text: text, From: from})
	}
	return out
}

// ReplaceFacts consolidates every stored fact into texts.
func ReplaceFacts(ctx context.Context, s *Store, texts ...string) error {
	shown, err := s.ExistingNotes(ctx)
	if err != nil {
		return err
	}
	return s.ReplaceAllNotes(ctx, shown, MergeAll(texts, len(shown)))
}

// A merged fact is as old as its sources, a fact kept word for word keeps its row, and both are shown to the model with that date.
func TestReplaceAllNotes_KeepsWhenFactsWereConfirmed(t *testing.T) {
	ctx := context.Background()
	store := newFileStore(t)
	seedFacts(t, store, 3)
	if _, err := store.db.Exec(`UPDATE notes SET created_at = '2020-03-01 12:00:00', updated_at = '2020-03-0' || id || ' 12:00:00'`); err != nil {
		t.Fatal(err)
	}
	shown, err := store.ExistingNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	merged := []memory.MergedNote{{Text: shown[0].Content, From: []int{1}}, {Text: "Orla paints", From: []int{2, 3}}}
	if err := store.ReplaceAllNotes(ctx, shown, merged); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"number 0": "(as of 1 Mar 2020)", "Orla paints": "(as of 3 Mar 2020)"} {
		hits, err := store.SearchMemory(ctx, query)
		if err != nil || len(hits) == 0 {
			t.Fatalf("SearchMemory(%q): %v %v", query, hits, err)
		}
		if got := FormatNoteHit(hits[0], 0); !strings.Contains(got, want) {
			t.Errorf("%q, want %s", got, want)
		}
	}
	if id, err := store.LogNote(ctx, "orla paints", "fact"); err != nil {
		t.Fatal(err)
	} else if hits, _ := store.SearchMemory(ctx, "Orla paints"); hits[0].RefID != id || time.Since(hits[0].CreatedAt) > time.Hour {
		t.Errorf("restating a fact must confirm it, got %v", hits[0].CreatedAt)
	}
}

// seedFacts writes n fact notes to store and fails the test if any write errors. Input: the store and how many facts to write. Output: none.
func seedFacts(t *testing.T, store *Store, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := store.LogNote(context.Background(), fmt.Sprintf("the user knows fact number %d", i), "fact"); err != nil {
			t.Fatalf("LogNote: %v", err)
		}
	}
}

func TestNoteCompactor_NeverWipesOnEmptyResult(t *testing.T) {
	store := newFileStore(t)
	seedFacts(t, store, minNotesToConsolidate)
	llm := &fakeConsolidator{out: []string{}}
	nc := NewNoteCompactor(llm, store)

	if err := nc.Compact(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	notes, err := store.GetNotes(context.Background())
	if err != nil {
		t.Fatalf("GetNotes: %v", err)
	}
	if len(notes) != minNotesToConsolidate {
		t.Errorf("must never wipe notes when model returns an empty set, got %d notes", len(notes))
	}
}

func TestNoteCompactor_LLMErrorDoesNotReplace(t *testing.T) {
	store := newFileStore(t)
	seedFacts(t, store, minNotesToConsolidate)
	llm := &fakeConsolidator{err: errors.New("boom")}
	nc := NewNoteCompactor(llm, store)

	if err := nc.Compact(context.Background()); err == nil {
		t.Fatal("expected error to propagate")
	}
	notes, err := store.GetNotes(context.Background())
	if err != nil {
		t.Fatalf("GetNotes: %v", err)
	}
	if len(notes) != minNotesToConsolidate {
		t.Errorf("must not rewrite notes when the model call failed, got %d notes", len(notes))
	}
}
