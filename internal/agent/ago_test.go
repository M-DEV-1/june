package agent

import (
	"testing"
	"time"
)

func TestParseInstantReadsHowLongAgo(t *testing.T) {
	now := time.Date(2026, 5, 20, 15, 0, 0, 0, time.UTC)
	for said, want := range map[string]string{"3 days ago": "2026-05-17", "1 week ago": "2026-05-13", "2 months ago": "2026-03-20", "1 year ago": "2025-05-20", "2 moons ago": "", "months ago": ""} {
		got, err := parseInstant(said, now, false)
		if day := got.Format("2006-01-02"); (want == "") != (err != nil) || want != "" && day != want {
			t.Errorf("%q gave %s, %v", said, day, err)
		}
	}
}
