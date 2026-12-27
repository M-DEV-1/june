package ipc

import (
	"testing"

	"june/internal/agent"
)

func TestEvidenceIsPlainWords(t *testing.T) {
	got := evidenceFor(agent.TurnTrace{Evidence: []agent.Evidence{
		{Kind: "note", Title: "Oven", When: "2026-01-02T12:00:00Z", Excerpt: "# Oven\n\n**Arrives** on `Friday`\n## Who\n- Ines"},
		{Kind: "note", Excerpt: "Costs 2 * 3 #1"},
		{Kind: "note", Excerpt: "**Ines:** __init__ and `__main__` take f(**a, **b), 2**3 and a ` alone\n```go\n**`run`** **it**\n```"},
	}})
	want := []EvidenceItem{
		{Title: "Oven", Meta: "note · 2 Jan 2026", Body: "Arrives on Friday\nWho\n- Ines"},
		{Title: "Note", Meta: "", Body: "Costs 2 * 3 #1"},
		{Title: "Note", Meta: "", Body: "Ines: __init__ and __main__ take f(**a, **b), 2**3 and a ` alone\nrun it"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %+v, want %+v", got[i], want[i])
		}
	}
}
