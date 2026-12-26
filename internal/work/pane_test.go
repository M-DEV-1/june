package work

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"june/internal/db/dbtest"
)

const paneSession = "0a1b2c3d-0000-4000-8000-00000000000a"

// panes is a stand-in for the multiplexers and one session that waits, held by process 4242. Its server, 4200, has no window; client 5000 runs in window 4900. Each call of a stand-in command is a line in the file said.
type panes struct {
	*Service
	bin, said, socket string
	raised            []uint32
}

func (p *panes) put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

// herdr sets what herdr says of the pane and what it sees on its screen.
func (p *panes) herdr(t *testing.T, status, session, explain string) {
	t.Helper()
	pane := fmt.Sprintf(`{"pane_id":"w9:p1","agent":"claude","agent_status":%q,"agent_session":{"value":%q}}`, status, session)
	p.put(t, filepath.Join(p.bin, "current"), `{"result":{"pane":`+pane+`}}`)
	p.put(t, filepath.Join(p.bin, "list"), `{"result":{"agents":[`+pane+`]}}`)
	p.put(t, filepath.Join(p.bin, "explain"), explain)
}

func (p *panes) calls() string {
	b, _ := os.ReadFile(p.said)
	return string(b)
}

// environ sets the environment the session's process shows, in which @ stands for the server's socket.
func (p *panes) environ(t *testing.T, env ...string) {
	t.Helper()
	p.put(t, filepath.Join(procRoot, "4242", "environ"), strings.ReplaceAll(strings.Join(env, "\x00"), "@", p.socket)+"\x00")
}

var (
	inHerdr = []string{"TERM_PROGRAM=herdr", "HERDR_SOCKET_PATH=@", "HERDR_PANE_ID=w1:p1"}
	inTmux  = []string{"TERM_PROGRAM=tmux", "TMUX=@,1,0", "TMUX_PANE=%3"}
)

func paned(t *testing.T, env ...string) *panes {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("panes are read on Linux only")
	}
	root, bin := t.TempDir(), t.TempDir()
	// The path of a socket has at most 108 bytes, which t.TempDir can pass.
	short, err := os.MkdirTemp("", "j")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", short)
	own := filepath.Join(short, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.Mkdir(own, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &panes{bin: bin, said: filepath.Join(bin, "said"), socket: filepath.Join(own, "h.sock")}
	listener, err := net.Listen("unix", p.socket)
	if err != nil {
		t.Fatal(err)
	}
	oldProc := procRoot
	procRoot = filepath.Join(root, "proc")
	t.Cleanup(func() { procRoot = oldProc; listener.Close(); os.RemoveAll(short) })
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for pid, parent := range map[int]int{4242: 4200, 4200: 1, 5000: 4900, 4900: 1} {
		p.put(t, filepath.Join(procRoot, strconv.Itoa(pid), "stat"), fmt.Sprintf("%d (x) S %d %s777", pid, parent, strings.Repeat("0 ", 17)))
	}
	p.environ(t, env...)
	p.put(t, filepath.Join(root, "sessions", "4242.json"), fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"777"}`, paneSession))
	log := "#!/bin/sh\ncd " + bin + "\necho \"${0##*/} $*\" >> said\n"
	p.put(t, filepath.Join(bin, "herdr"), log+`case "$1 $2" in
"pane current") cat current;;
"agent list") cat list;;
"session list") cat sessions;;
"agent explain") cat explain;;
"pane read") cat screen;;
"pane send-text") cp typed screen;;
"pane send-keys") cp after screen; [ ! -f later ] || cp later current;;
esac
`)
	p.put(t, filepath.Join(bin, "tmux"), log+"[ $1 != list-clients ] || echo 5000\n")
	p.put(t, filepath.Join(bin, "ss"), fmt.Sprintf("#!/bin/sh\necho 'u_str ESTAB 0 0 %s-client.sock 11 * 12 users:((\"herdr\",pid=4200,fd=1))'\necho 'u_str ESTAB 0 0 * 12 * 11 users:((\"herdr\",pid=5000,fd=1))'\necho 'u_str ESTAB 0 0 * 13 * 14 users:((\"other\",pid=6000,fd=1))'\n", strings.TrimSuffix(p.socket, ".sock")))
	p.put(t, filepath.Join(bin, "sessions"), fmt.Sprintf(`{"sessions":[{"socket_path":"/other.sock"},{"socket_path":%q}]}`, p.socket))
	p.herdr(t, "idle", paneSession, `{"visible_idle":true}`)
	file := filepath.Join(root, "projects", "p", paneSession+".jsonl")
	p.put(t, file, "")
	p.Service = New(dbtest.Open(t), filepath.Join(root, "projects"), t.TempDir())
	p.cache.Files = map[string]session{file: {Human: true, Question: "Merge it?", Reply: "Merge it?", Dir: root, Last: time.Now()}}
	p.Raise = func(_ context.Context, pid uint32) (bool, error) {
		if pid == 4900 {
			p.raised = append(p.raised, pid)
		}
		return pid == 4900, nil
	}
	return p
}

// Opening a session in a pane focuses that pane, by the id it has now, and raises the window of a client that shows it, even when the pane could not be focused.
func TestOpenFocusesThePane(t *testing.T) {
	for name, c := range map[string]struct {
		env  []string
		want string
	}{
		"herdr": {inHerdr, "herdr session list --json\nherdr pane current --current\nherdr agent focus w9:p1\n"},
		"tmux":  {inTmux, "tmux select-window -t %3 ; select-pane -t %3\ntmux list-clients -t %3 -F #{client_pid}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			p := paned(t, c.env...)
			if err := p.Open(t.Context(), "session:"+paneSession); err != nil || p.calls() != c.want || len(p.raised) != 1 {
				t.Fatalf("error %v, raised %v, done %q, want %q", err, p.raised, p.calls(), c.want)
			}
		})
	}
	p := paned(t, inHerdr...)
	p.herdr(t, "idle", paneSession, "")
	p.put(t, filepath.Join(p.bin, "current"), "gone")
	if err := p.Open(t.Context(), "session:"+paneSession); err != nil || len(p.raised) != 1 {
		t.Fatalf("a pane that could not be focused: error %v, raised %v", err, p.raised)
	}
}

// Another process says where its pane is, and that is all it can say: it names no program, passes on no variable, and its server is the owner's and its ids look like ids, or nothing is run.
func TestAPaneNamesNoProgram(t *testing.T) {
	evil := filepath.Join(t.TempDir(), "evil")
	p := paned(t, append(slices.Clone(inHerdr), "HERDR_BIN_PATH="+evil, "PATH="+filepath.Dir(evil), "EVIL=1", "LD_PRELOAD="+evil)...)
	p.put(t, evil, "#!/bin/sh\ntouch "+evil+".ran\n")
	p.put(t, filepath.Join(filepath.Dir(evil), "herdr"), "#!/bin/sh\ntouch "+evil+".ran\n")
	p.put(t, filepath.Join(p.bin, "herdr"), "#!/bin/sh\necho \"[$EVIL$LD_PRELOAD] $HERDR_SOCKET_PATH $HERDR_PANE_ID\" >> "+p.said+"\n[ $1 != session ] || cat "+p.bin+"/sessions\n")
	if err := p.Open(t.Context(), "session:"+paneSession); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(evil + ".ran"); err == nil || p.calls() != "[]  \n[] "+p.socket+" w1:p1\n" {
		t.Fatalf("the program it named ran: %v, herdr saw %q", err == nil, p.calls())
	}
	plain := filepath.Join(p.bin, "said")
	for _, env := range [][]string{
		{"TERM_PROGRAM=herdr", "HERDR_SOCKET_PATH=" + plain, "HERDR_PANE_ID=w1:p1"},
		{"TERM_PROGRAM=herdr", "HERDR_SOCKET_PATH=/nowhere.sock", "HERDR_PANE_ID=w1:p1"},
		{"TERM_PROGRAM=herdr", "HERDR_SOCKET_PATH=@", "HERDR_PANE_ID=--machine"},
		{"TERM_PROGRAM=tmux", "TMUX=@,1,0", "TMUX_PANE=-x"},
		{"TERM_PROGRAM=other", "HERDR_SOCKET_PATH=@", "HERDR_PANE_ID=w1:p1"},
	} {
		p.environ(t, env...)
		if _, ok := paneOf(t.Context(), 4242); ok {
			t.Errorf("%q was taken for a pane", env)
		}
	}
	if os.Getuid() != 0 && ownSocket("/run/systemd/notify") {
		t.Error("a socket of another user was taken for the owner's")
	}
	// A socket of the owner's is no server when the tool does not keep it: herdr lists its own, and tmux's lie in its folder.
	p.put(t, filepath.Join(p.bin, "sessions"), `{"sessions":[{"socket_path":"/other.sock"}]}`)
	for _, c := range []struct {
		env    []string
		folder string
		known  bool
	}{{inHerdr, "", false}, {inTmux, filepath.Dir(filepath.Dir(p.socket)), true}, {inTmux, t.TempDir(), false}} {
		p.environ(t, c.env...)
		t.Setenv("TMUX_TMPDIR", c.folder)
		if _, ok := paneOf(t.Context(), 4242); ok != c.known {
			t.Errorf("%q with tmux in %q was taken for a pane: %v", c.env, c.folder, ok)
		}
	}
	// What the server answers is checked as well.
	p = paned(t, inHerdr...)
	p.put(t, filepath.Join(p.bin, "current"), `{"result":{"pane":{"pane_id":"--machine"}}}`)
	if err := p.Open(t.Context(), "session:"+paneSession); err != nil || strings.Contains(p.calls(), "focus") {
		t.Fatalf("error %v, done %q", err, p.calls())
	}
}
