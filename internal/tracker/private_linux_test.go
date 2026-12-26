package tracker

import "testing"

// X gives a window's title without the mark, so the private window is found again by its page.
func TestSamePage(t *testing.T) {
	for _, c := range []struct {
		title, accessible string
		want              bool
	}{
		{"Test page - Google Chrome", "Test page - Google Chrome (Incognito)", true},
		{"Test page - Google Chrome", "Test page - Audio playing - Google Chrome (Incognito)", true},
		{"„Test page“ – „Brave“", "„Test page“ – „Brave“ (Privatus)", true},
		{"Test page - Google Chrome", "Other page - Google Chrome (Incognito)", false},
	} {
		if got := samePage(c.title, c.accessible); got != c.want {
			t.Errorf("samePage(%q, %q) = %v", c.title, c.accessible, got)
		}
	}
}
