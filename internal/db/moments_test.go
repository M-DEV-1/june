package db

import (
	"path/filepath"
	"testing"
)

// A database made before moments existed must leave them out of search too, or a retelling comes back as evidence.
func TestMomentsStayOutOfSearchOnAnOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM schema_migrations WHERE version = 18; DROP TRIGGER diary_ai;
		CREATE TRIGGER diary_ai AFTER INSERT ON diary BEGIN INSERT INTO memory_fts(content, source, ref_id) VALUES (NEW.content, 'diary', NEW.id); END`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = New(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, kind := range []string{MomentsKind, "day"} {
		if err := s.SetDiaryEntry(t.Context(), "2026-05-01", kind, "the lantern walk"); err != nil {
			t.Fatal(err)
		}
	}
	var found int
	if err := s.db.QueryRow(`SELECT count(*) FROM memory_fts WHERE source = 'diary' AND memory_fts MATCH 'lantern'`).Scan(&found); err != nil || found != 1 {
		t.Errorf("a search finds %d rows, want the diary day alone (%v)", found, err)
	}
}
