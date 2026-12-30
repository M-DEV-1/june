package agent

import (
	"context"
	"strings"
	"testing"

	"june/internal/db"
)

func TestMomentsSayUpToWhenTheyAreTold(t *testing.T) {
	brain := &toolTestBrain{momentSets: []db.DiaryDay{{Day: "2026-03-02", Content: "Last night they argued with a kettle."}}}
	got := NewAgent(nil, nil, brain, nil, "").moments(context.Background())
	if !strings.Contains(got, "2026-03-02") || !strings.HasSuffix(got, brain.momentSets[0].Content) {
		t.Errorf("moments = %q", got)
	}
}
