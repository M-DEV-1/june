package tracker

import (
	"context"
	"errors"
	"testing"
)

func TestMatchTitle(t *testing.T) {
	for _, c := range []struct {
		title, accessible string
		want              int
	}{
		{"Test page - Google Chrome", "Test page - Google Chrome (Incognito)", sameTitle},
		{"Test page - Google Chrome", "Test page - Google Chrome - Work", sameTitle},
		{"„Test page“ – „Brave“", "„Test page“ – „Brave“ (Privatus)", sameTitle},
		{"Test page: Brave", "Test page: Brave", sameTitle},
		{"Chat", "Chat", sameTitle},
		{"Test page - Google Chrome", "Test page - Audio playing - Google Chrome (Incognito)", samePage},
		{"GitHub - Brave", "GitHub - foo/bar - Brave (Private)", samePage},
		{"Inbox - Brave", "Inbox (3) - Brave (Private)", noMatch},
		{"Inbox", "Inbox (3)", noMatch},
		{"GitHub", "GitHub - foo/bar - Brave (Private)", noMatch},
		{"Test - Google Chrome", "Test page - Google Chrome (Incognito)", noMatch},
		{" - Google Chrome", "Test page - Google Chrome (Incognito)", noMatch},
	} {
		if got := matchTitle(c.title, c.accessible); got != c.want {
			t.Errorf("matchTitle(%q, %q) = %d, want %d", c.title, c.accessible, got, c.want)
		}
	}
}

// fakeBus is an accessibility bus with one window for each program, whose names fail for the programs that hang.
type fakeBus struct {
	pids  map[string]uint32
	pages map[string]string
	hung  map[string]bool
	asked int
	// second is the title of a second window of every program, "" for none.
	second string
}

func (b *fakeBus) looks() *titleLooks {
	return &titleLooks{bus: func(context.Context) (a11yReader, any, bool) {
		return a11yReader{
			children: func(_ context.Context, r aref) (refs []aref, err error) {
				b.asked++
				if r != registryRoot {
					refs = []aref{{r.Name, "/window"}}
					if b.second != "" {
						refs = append(refs, aref{r.Name, "/second"})
					}
					return refs, nil
				}
				for name := range b.pids {
					refs = append(refs, aref{name, "/app"})
				}
				return refs, nil
			},
			name: func(_ context.Context, r aref) (string, error) {
				b.asked++
				if b.hung[r.Name] {
					return "", errors.New("no answer")
				}
				if r.Path == "/second" {
					return b.second, nil
				}
				return b.pages[r.Name], nil
			},
			pid: func(_ context.Context, name string) (uint32, bool) { return b.pids[name], true },
		}, b, true
	}}
}

func TestTitleLooks(t *testing.T) {
	was := processNames
	processNames = func(uint32, string) bool { return true }
	t.Cleanup(func() { processNames = was })
	const page, private = "Test page - Brave", "Test page - Brave (Private)"
	still := func(title string) func() string { return func() string { return title } }
	id := windowID{7, 1}

	t.Run("an answer is kept until the title changes", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, pages: map[string]string{"brave": private}}
		l := b.looks()
		if got := l.title("Brave", id, page, still(page)); got != private {
			t.Fatalf("got %q", got)
		}
		b.asked = 0
		if got := l.title("Brave", id, page, still(page)); got != private || b.asked != 0 {
			t.Errorf("the second poll got %q and asked %d times", got, b.asked)
		}
		b.pages["brave"] = page
		other := windowID{7, 2}
		l.title("Brave", other, page, still(page))
		b.asked = 0
		if l.title("Brave", other, "Next - Brave", still("Next - Brave")); b.asked == 0 {
			t.Error("a new title was not looked up")
		}
	})
	t.Run("another program that hangs changes nothing", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7, "slow": 8}, pages: map[string]string{"brave": page}, hung: map[string]bool{"slow": true}}
		if got := b.looks().title("Brave", id, page, still(page)); got != page {
			t.Errorf("got %q", got)
		}
	})
	t.Run("a browser that hangs is not yet known, and one that is not on the bus is missing", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, hung: map[string]bool{"brave": true}}
		if got := b.looks().title("Brave", id, page, still(page)); got != page+notYet {
			t.Errorf("hung: got %q", got)
		}
		b = &fakeBus{pids: map[string]uint32{"slow": 8}, hung: map[string]bool{"slow": true}}
		if got := b.looks().title("Brave", id, page, still(page)); got != page+cannotTell {
			t.Errorf("missing: got %q", got)
		}
	})
	t.Run("a title that moved during the look waits for the next poll", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, pages: map[string]string{"brave": page}}
		l := b.looks()
		moved := func() string {
			b.pages["brave"] = "Next - Brave (Private)"
			return "Next - Brave"
		}
		if got := l.title("Brave", id, page, moved); got != "Next - Brave"+notYet {
			t.Errorf("got %q", got)
		}
		if got := l.title("Brave", id, "Next - Brave", still("Next - Brave")); got != "Next - Brave (Private)" {
			t.Errorf("the next poll got %q", got)
		}
	})
	t.Run("a title both kinds of window have is private until the private one closes", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, pages: map[string]string{"brave": page}, second: private}
		l := b.looks()
		if got := l.title("Brave", id, page, still(page)); got != private {
			t.Errorf("both open: got %q", got)
		}
		b.second = ""
		if got := l.title("Brave", id, page, still(page)); got != page {
			t.Errorf("after the private one closed: got %q", got)
		}
	})
	t.Run("a longer title in a private window leaves an ordinary one alone", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, pages: map[string]string{"brave": page}, second: "Test page - more - Brave (Private)"}
		if got := b.looks().title("Brave", id, page, still(page)); got != page {
			t.Errorf("got %q", got)
		}
	})
	t.Run("a window known to be private stays so when its title no longer tells", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, pages: map[string]string{"brave": private}}
		l := b.looks()
		l.title("Brave", id, page, still(page))
		b.pages["brave"], b.second = "Next - Brave", "Next - Audio playing - Brave (Private)"
		if got := l.title("Brave", id, "Next - Brave", still("Next - Brave")); !IsPrivateWindow("Brave", got) {
			t.Errorf("got %q", got)
		}
	})
}
