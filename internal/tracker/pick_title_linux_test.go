package tracker

import "testing"

// Two windows that fit a title equally are not told apart, and an exact title beats a longer one.
func TestPickByTitle(t *testing.T) {
	for _, c := range []struct {
		names []string
		at    int
		alone bool
	}{
		{[]string{"Notes", "Page"}, 1, true},
		{[]string{"Page", "Page"}, 0, false},
		{[]string{"Page (2)", "Page"}, 1, true},
		{[]string{"Page (2)", "Page (3)"}, 0, false},
		{[]string{"", "Notes"}, -1, false},
	} {
		if at, alone := pickByTitle(c.names, "Page"); at != c.at || alone != c.alone {
			t.Errorf("pickByTitle(%q) = %d, %v; want %d, %v", c.names, at, alone, c.at, c.alone)
		}
	}
}
