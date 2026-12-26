package work

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ended is a session whose process is gone, with a stand-in for its tool that runs body after it noted how it was called. $file is the session's file and $turn a record of the owner's words.
func ended(t *testing.T, body string) *panes {
	t.Helper()
	p := paned(t, inHerdr...)
	old := goOnWait
	goOnWait = 2 * time.Second
	t.Cleanup(func() { goOnWait = old })
	path, uuid, dir := p.find("session:" + paneSession)
	p.put(t, filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(path))), "sessions", "4242.json"), fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"776"}`, uuid))
	turn := fmt.Sprintf(`{"type":"user","timestamp":%q,"cwd":%q,"message":{"content":"yes"}}`, time.Now().Add(time.Minute).Format(time.RFC3339), dir)
	p.put(t, filepath.Join(p.bin, "claude"), "#!/bin/sh\nfile='"+path+"'\nturn='"+turn+"'\necho \"claude $* in $(pwd) pane $HERDR_PANE_ID reads $(cat)\" >> "+p.said+"\n"+body+"\n")
	return p
}

// The owner's words reach a session that has ended through its own tool, once, on stdin and with permission checks that cannot be skipped. They count as given only when the session's file shows a new turn, even if the tool ends badly after that.
func TestSayGoesOnWithAnEndedSession(t *testing.T) {
	t.Setenv("HERDR_PANE_ID", "w1:p9")
	id := "session:" + paneSession
	for name, c := range map[string]struct {
		body string
		sent bool
	}{
		"takes them":          {`echo "$turn" >> "$file"`, true},
		"works on":            {`echo "$turn" >> "$file"; exec sleep 3`, true},
		"fails later":         {`echo "$turn" >> "$file"; exit 1`, true},
		"fails first":         {`echo "no login"; exit 1`, false},
		"ends without a turn": {`echo '{"type":"mode"}' >> "$file"`, false},
		"never takes them":    {`exec sleep 20`, false},
	} {
		p := ended(t, c.body)
		p.Why = func(err error) string {
			if strings.Contains(err.Error(), "no login") {
				return "It is signed out."
			}
			return ""
		}
		if list, err := p.List(t.Context(), DefaultDays); err != nil || !list.Items[0].Say {
			t.Fatalf("%s: not offered (%v)", name, err)
		}
		err := p.Say(t.Context(), id, "--yes\n"+strings.Repeat("y", sayRunes), "Merge it?")
		if c.sent != (err == nil) || !c.sent && !errors.Is(err, ErrSay) {
			t.Errorf("%s: %v, want sent %v", name, err, c.sent)
		}
		if name == "fails first" && err.Error() != "That session's tool stopped before it took your words. It is signed out." {
			t.Errorf("told %q", err)
		}
		_, _, dir := p.find(id)
		want := "claude " + strings.Join(claudeGoOn, " ") + " " + paneSession + " in " + dir + " pane  reads --yes " + strings.Repeat("y", sayRunes) + "\n"
		if got := p.calls(); got != want {
			t.Errorf("%s: ran %q, want %q", name, got, want)
		}
		if again := p.Say(t.Context(), id, "yes", "Merge it?"); c.sent && (!errors.Is(again, ErrSay) || strings.Count(p.calls(), "claude") != 1) {
			t.Errorf("%s: a second press started a second copy: %v", name, again)
		}
	}
}

// A session is not continued while anything has it open, or when its tool, its folder or a safe way to continue it is missing, and it is then not offered.
func TestOnlyAnEndedSessionIsContinued(t *testing.T) {
	for name, change := range map[string]func(p *panes, dir string){
		"open in a terminal June does not know": func(p *panes, dir string) {
			p.environ(t, "TERM_PROGRAM=other")
			p.put(t, filepath.Join(dir, "sessions", "4242.json"), fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"777"}`, paneSession))
		},
		"a tool that keeps no such files runs in the folder": func(p *panes, dir string) {
			p.environ(t, "TERM_PROGRAM=other")
			_ = os.RemoveAll(filepath.Join(dir, "sessions"))
			p.put(t, filepath.Join(procRoot, "4242", "cmdline"), "claude\x00")
			if err := os.Symlink(dir, filepath.Join(procRoot, "4242", "cwd")); err != nil {
				t.Fatal(err)
			}
		},
		"no way to continue": func(p *panes, _ string) { p.readers[0].goOn = nil },
		"no tool":            func(p *panes, _ string) { t.Setenv("PATH", t.TempDir()) },
		"no folder": func(p *panes, dir string) {
			for path, f := range p.cache.Files {
				f.Dir = filepath.Join(dir, "gone")
				p.cache.Files[path] = f
			}
		},
	} {
		p := ended(t, `echo "$turn" >> "$file"`)
		_, _, dir := p.find("session:" + paneSession)
		change(p, dir)
		list, err := p.List(t.Context(), DefaultDays)
		if err != nil || list.Items[0].Say {
			t.Errorf("%s: offered (%v)", name, err)
		}
		if err := p.Say(t.Context(), "session:"+paneSession, "yes", "Merge it?"); !errors.Is(err, ErrSay) || strings.Contains(p.calls(), "claude") {
			t.Errorf("%s: %v, ran %q", name, err, p.calls())
		}
	}
}
