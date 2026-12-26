package db_test

import (
	"strings"
	"testing"
	"time"

	"june/internal/db/dbtest"
)

// The description goes into every prompt, so it names no folder or repository June counts presses on.
func TestTheSchemaLeavesOutWhatJuneCounts(t *testing.T) {
	s := dbtest.Open(t)
	if err := s.AddPress(t.Context(), "session", "/w/orchard", "later", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := s.DescribeSchema(t.Context())
	if err != nil || !strings.Contains(got, "work_marks") || strings.Contains(got, "orchard") || strings.Contains(got, "presses") {
		t.Fatalf("%v\n%s", err, got)
	}
}
