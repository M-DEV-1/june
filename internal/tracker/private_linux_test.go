package tracker

import (
	"context"
	"errors"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestSamePage(t *testing.T) {
	for _, c := range []struct {
		title, accessible string
		want              bool
	}{
		{"Test page - Google Chrome", "Test page - Google Chrome (Incognito)", true},
		{"Test page - Google Chrome", "Test page - Audio playing - Google Chrome (Incognito)", true},
		{"„Test page“ – „Brave“", "„Test page“ – „Brave“ (Privatus)", true},
		{"Test page: Brave", "Test page: Brave", true},
		{"Test - Google Chrome", "Test page - Google Chrome (Incognito)", false},
		{" - Google Chrome", "Test page - Google Chrome (Incognito)", false},
		{"Test page - Google Chrome", "Other page - Google Chrome (Incognito)", false},
	} {
		if got := samePage(c.title, c.accessible); got != c.want {
			t.Errorf("samePage(%q, %q) = %v", c.title, c.accessible, got)
		}
	}
}

// fakeBus is an accessibility bus with one window for each program, whose names fail for the programs that hang.
type fakeBus struct {
	pids  map[string]uint32
	pages map[string]string
	hung  map[string]bool
	asked int
}

func (b *fakeBus) looks() *titleLooks {
	return &titleLooks{bus: func(context.Context) (a11yReader, any, bool) {
		return a11yReader{
			children: func(_ context.Context, r aref) (refs []aref, err error) {
				b.asked++
				if r != registryRoot {
					return []aref{{r.Name, dbus.ObjectPath("/window")}}, nil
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
		if l.title("Brave", id, "Next - Brave", still("Next - Brave")); b.asked == 0 {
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
	t.Run("a title that moved during the look is looked up again", func(t *testing.T) {
		b := &fakeBus{pids: map[string]uint32{"brave": 7}, pages: map[string]string{"brave": page}}
		moved := func() string {
			b.pages["brave"] = "Next - Brave (Private)"
			return "Next - Brave"
		}
		if got := b.looks().title("Brave", id, page, moved); got != "Next - Brave (Private)" {
			t.Errorf("got %q", got)
		}
	})
}
