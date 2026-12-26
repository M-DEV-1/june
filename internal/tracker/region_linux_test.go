package tracker

import (
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

// tree reads a page from indented lines, each a tag, its ARIA role or "-", and the text it holds.
func tree(page string) (read func(aref) piece, field aref) {
	nodes := map[aref]piece{}
	var open []aref
	for i, line := range strings.Split(strings.Trim(page, "\n"), "\n") {
		depth := len(line) - len(strings.TrimLeft(line, "\t"))
		words := strings.SplitN(strings.TrimSpace(line), " ", 3)
		at := aref{"page", dbus.ObjectPath(string(rune('a' + i)))}
		p := piece{role: map[string]string{"h2": "heading", "text": "static"}[words[0]], tag: words[0], roles: []string{words[1]}}
		if len(words) > 2 {
			p.name = words[2]
		}
		if open = open[:depth]; depth > 0 {
			p.parent = open[depth-1]
			up := nodes[p.parent]
			up.children = append(up.children, at)
			nodes[p.parent] = up
		}
		nodes[at], open = p, append(open, at)
		if words[0] == "field" {
			field = at
		}
	}
	return func(r aref) piece { return nodes[r] }, field
}

func TestRegionNamesTheChatAroundTheField(t *testing.T) {
	const list = `
div -
	div list
		div listitem Arjun hey bro
			text - Arjun
			text - hey bro
`
	for _, c := range []struct{ what, page, name string }{
		{"a header", "	div -\n		header -\n			text - Maa\n			text - online\n		div -\n			div row\n				h2 - Arjun\n					text - Arjun\n		footer -\n			field -", "Maa"},
		{"a leading heading", "	section -\n		h2 - Maa\n			text - Maa\n		text - hello\n		field -", "Maa"},
		{"a label", "	div region Maa\n		text - hello\n		field -", "Maa"},
		{"a heading inside a message", "	section -\n		text - hello\n		h2 - Arjun\n			text - Arjun\n		field -", ""},
		{"no structure", "	div -\n		text - Maa\n		field -", ""},
		{"a field in a list", "	div listitem\n		header -\n			text - Arjun\n		field -", ""},
	} {
		read, field := tree(list + c.page)
		name, text := regionAround(read, field)
		if name != c.name || strings.Contains(text, "hey bro") {
			t.Errorf("%s: %q with the text %q, want %q", c.what, name, text, c.name)
		}
	}
}
