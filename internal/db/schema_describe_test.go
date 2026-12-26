package db_test

import (
	"strings"
	"testing"
	"time"

	"june/internal/db"
	"june/internal/db/dbtest"
)

// The description goes into every prompt, so it names no folder, repository or place June counts.
func TestTheSchemaLeavesOutWhatJuneCounts(t *testing.T) {
	s := dbtest.Open(t)
	if err := s.AddPress(t.Context(), "session", "/w/orchard", "later", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.OfferHabit(t.Context(), db.Habit{Place: "orchard.example"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := s.DescribeSchema(t.Context())
	if err != nil || !strings.Contains(got, "work_marks") || strings.Contains(got, "orchard") || strings.Contains(got, "presses") || strings.Contains(got, "habits") {
		t.Fatalf("%v\n%s", err, got)
	}
}
