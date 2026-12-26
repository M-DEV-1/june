package db

import (
	"context"
	"errors"
	"fmt"
	"june/internal/memory"
	"slices"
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

// A merged fact is as old as its oldest source, also when its text is one source's word for word.
func TestReplaceAllNotes_KeepsTheOldestDate(t *testing.T) {
	ctx := context.Background()
	for _, text := range []string{"the user knows fact number 1", "Orla paints"} {
		store := newFileStore(t)
		seedFacts(t, store, 2)
		if _, err := store.db.Exec(`UPDATE notes SET created_at = '2020-03-0' || id || ' 12:00:00', updated_at = '2020-04-0' || id || ' 12:00:00'`); err != nil {
			t.Fatal(err)
		}
		if err := ReplaceFacts(ctx, store, text); err != nil {
			t.Fatal(err)
		}
		notes, err := store.GetNotes(ctx)
		if err != nil || len(notes) != 1 {
			t.Fatalf("%d notes, error %v; want 1", len(notes), err)
		}
		if got := sqliteUTC(notes[0].CreatedAt) + " " + sqliteUTC(notes[0].UpdatedAt); got != "2020-03-01 12:00:00 2020-04-02 12:00:00" {
			t.Errorf("%q is dated %s", text, got)
		}
	}
}

// A fact saved, edited or deleted while the model was thinking stays as the user left it, and no merged fact built on it is written.
func TestReplaceAllNotes_LeavesWhatChangedSinceTheModelLooked(t *testing.T) {
	ctx := context.Background()
	store := newFileStore(t)
	seedFacts(t, store, 4)
	shown, err := store.ExistingNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateNote(ctx, shown[0].ID, "Orla moved to Porto"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteNote(ctx, shown[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LogNote(ctx, "Tavi plays chess", "fact"); err != nil {
		t.Fatal(err)
	}
	merged := []memory.MergedNote{{Text: "stale edit", From: []int{1, 3}}, {Text: "stale delete", From: []int{2}}, {Text: "good merge", From: []int{4}}}
	if err := store.ReplaceAllNotes(ctx, shown, merged); err != nil {
		t.Fatal(err)
	}
	notes, err := store.ExistingNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range notes {
		got = append(got, n.Content)
	}
	slices.Sort(got)
	want := []string{"Orla moved to Porto", "Tavi plays chess", "good merge", shown[2].Content}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("facts = %q, want %q", got, want)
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

// The model sees the same notes once, and sees them again when one changes.
func TestNoteCompactor_SkipsNotesItHasSeen(t *testing.T) {
	store := newFileStore(t)
	seedFacts(t, store, minNotesToConsolidate+1)
	llm := &fakeConsolidator{out: slices.Repeat([]string{"kept"}, minNotesToConsolidate+2)}
	for i, want := range []bool{true, false, true} {
		if i == 2 {
			if _, err := store.LogNote(t.Context(), "a new fact", "fact"); err != nil {
				t.Fatal(err)
			}
		}
		llm.called = false
		if err := NewNoteCompactor(llm, store).Compact(t.Context()); err != nil || llm.called != want {
			t.Errorf("run %d: called = %v, %v, want %v", i, llm.called, err, want)
		}
	}
}
