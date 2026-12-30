package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"june/internal/db"
)

func TestQueryMemorySaysWhatItIs(t *testing.T) {
	for source, screen := range map[string]bool{"episode": true, "summary": true, "digest": true, "thread": true, "note": false} {
		a := NewAgent(nil, nil, &toolTestBrain{hybridHits: []db.MemoryHit{{Source: source, Content: "a lamp", CreatedAt: time.Now()}}}, nil, "FAKE_API_KEY")
		got := a.executeTool(context.Background(), "query_memory", map[string]any{"query": "lamp"})
		if strings.Contains(got, "observe_screen") != screen || db.CountHits(got) != 1 {
			t.Errorf("%s: %q", source, got)
		}
	}
	a := NewAgent(nil, nil, &toolTestBrain{}, nil, "FAKE_API_KEY")
	got := a.executeTool(context.Background(), "query_memory", map[string]any{"query": "lamp"})
	if !strings.Contains(got, "observe_screen") || resultSummary("query_memory", got) != "0 hits" {
		t.Errorf("empty: %q", got)
	}
}
