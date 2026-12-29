package work

import (
	"strings"
	"testing"
)

func TestRecentAlwaysSaysSomething(t *testing.T) {
	s := &Service{}
	says, turns := s.Recent("session:00000000-0000-0000-0000-000000000000")
	if says == "" || turns != "" || strings.Contains(says, "\n") {
		t.Fatalf("a session June has not read: %q, %q", says, turns)
	}
}

// A session June has read gets its pane's name and its turns as plain text.
func TestRecentNamesThePaneAndKeepsTurns(t *testing.T) {
	for name, env := range map[string][]string{"herdr": inHerdr, "tmux": inTmux} {
		t.Run(name, func(t *testing.T) {
			p := paned(t, env...)
			for file := range p.cache.Files {
				p.put(t, file, `{"type":"assistant","message":{"content":"<b>Merge it?</b>"}}`+"\n")
			}
			says, turns := p.Recent("session:" + paneSession)
			if !strings.Contains(says, "a "+name+" pane") || turns != "claude:\n<b>Merge it?</b>" {
				t.Fatalf("%q, %q", says, turns)
			}
		})
	}
}
