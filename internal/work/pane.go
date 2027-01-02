package work

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"june/internal/util"
)

// paneTimeout bounds one command to a terminal multiplexer.
const paneTimeout = 2 * time.Second

// pane is where a process runs inside a terminal multiplexer. The process says so itself, so only these values are taken from it, each is checked, and none names a program.
type pane struct {
	multiplexer
	// env holds the values that lead the multiplexer's command to the pane's server, server is that server's socket, and id the pane's own name.
	env        []string
	server, id string
}

// noPane returns env without what names a multiplexer's pane, so a program June starts is not taken for one in the pane June was started in.
func noPane(env []string) []string {
	return slices.DeleteFunc(env, func(v string) bool {
		return strings.HasPrefix(v, "HERDR_") || strings.HasPrefix(v, "TMUX") || strings.HasPrefix(v, "TERM_PROGRAM=")
	})
}

// run runs one command with June's own environment, in which env takes the place of any multiplexer June was started in, and returns what it printed. The program is found on June's own PATH.
func (p pane) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, paneTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(noPane(util.StartupEnviron()), p.env...)
	// A child that keeps the output open must not hold June up after the command is stopped.
	cmd.WaitDelay = 100 * time.Millisecond
	return cmd.Output()
}

// multiplexer is how one terminal multiplexer is told to show a pane.
type multiplexer struct {
	// serverVar and idVar name the variables a pane has for its server and itself, and ids is what such an id looks like, since it is given to the command as an argument.
	serverVar, idVar string
	ids              *regexp.Regexp
	// known reports whether the pane's server is one the tool itself keeps for the owner, as the tool says when asked from June's side.
	known func(ctx context.Context, p pane) bool
	// focus makes the pane the one its clients show, and clients returns the processes of those clients.
	focus   func(ctx context.Context, p pane) error
	clients func(ctx context.Context, p pane) []int
	// atPrompt returns the sessions whose tool waits at its prompt on the pane's server, and say types a text into the pane and submits it if session is at an empty prompt there. Both are nil when the multiplexer cannot tell a prompt from a dialog.
	atPrompt func(ctx context.Context, p pane) []string
	say      func(ctx context.Context, p pane, session, text string) error
}

// multiplexers holds each one June knows under the name it gives its panes in TERM_PROGRAM. The innermost one sets that name last, so a pane inside another tool's pane is told right.
// ponytail: only the innermost pane is focused; follow the client's own pane too if someone nests them.
var multiplexers = map[string]multiplexer{
	"herdr": {"HERDR_SOCKET_PATH", "HERDR_PANE_ID", herdrIDs, herdrKnown, herdrFocus, herdrClients, herdrAtPrompt, herdrSay},
	"tmux":  {"TMUX", "TMUX_PANE", regexp.MustCompile(`^%\d+$`), tmuxKnown, tmuxFocus, tmuxClients, nil, nil},
}

// paneOf returns the pane process pid runs in, and false when it runs in none June knows or its server is not one the tool keeps for the owner.
func paneOf(ctx context.Context, pid int) (pane, bool) {
	p, ok := claimed(pid)
	return p, ok && p.known(ctx, p)
}

// claimed returns the pane process pid says it runs in, read without starting a program. Nothing may be sent to its server before known has agreed.
func claimed(pid int) (pane, bool) {
	b, _ := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "environ"))
	env := map[string]string{}
	for v := range strings.SplitSeq(string(b), "\x00") {
		name, value, _ := strings.Cut(v, "=")
		env[name] = value
	}
	m, ok := multiplexers[env["TERM_PROGRAM"]]
	if !ok {
		return pane{}, false
	}
	p := pane{multiplexer: m, id: env[m.idVar], env: []string{m.serverVar + "=" + env[m.serverVar], m.idVar + "=" + env[m.idVar]}}
	// tmux writes its process and session after the socket's path.
	p.server, _, _ = strings.Cut(env[m.serverVar], ",")
	return p, m.ids.MatchString(p.id) && ownSocket(p.server)
}

// tmuxKnown holds for the folder tmux makes its sockets in, which it names after the user in TMUX_TMPDIR or /tmp.
func tmuxKnown(_ context.Context, p pane) bool {
	base, err := filepath.EvalSymlinks(cmp.Or(os.Getenv("TMUX_TMPDIR"), "/tmp"))
	return err == nil && filepath.Dir(p.server) == filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()))
}

func tmuxFocus(ctx context.Context, p pane) error {
	_, err := p.run(ctx, "tmux", "select-window", "-t", p.id, ";", "select-pane", "-t", p.id)
	return err
}

func tmuxClients(ctx context.Context, p pane) (pids []int) {
	out, _ := p.run(ctx, "tmux", "list-clients", "-t", p.id, "-F", "#{client_pid}")
	for _, line := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(line); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// herdrIDs is what the id of a pane in herdr looks like.
var herdrIDs = regexp.MustCompile(`^w\w+:p\w+$`)

// herdrKnown asks herdr for its sessions, which it finds in its own config folder without the pane's values.
func herdrKnown(ctx context.Context, p pane) bool {
	var got struct {
		Sessions []struct {
			Socket string `json:"socket_path"`
		}
	}
	p.env = nil
	out, _ := p.run(ctx, "herdr", "session", "list", "--json")
	_ = json.Unmarshal(out, &got)
	for _, s := range got.Sessions {
		if s.Socket == p.server {
			return true
		}
	}
	return false
}

// herdrPane is what herdr says about a pane: its id now, the coding tool in it, that tool's session, and what it is doing.
type herdrPane struct {
	ID      string `json:"pane_id"`
	Agent   string `json:"agent"`
	Status  string `json:"agent_status"`
	Session struct {
		Value string `json:"value"`
	} `json:"agent_session"`
}

// herdrAt asks herdr which pane p is now, since a pane that was moved has another id than its process was started with.
func herdrAt(ctx context.Context, p pane) (herdrPane, error) {
	var got struct{ Result struct{ Pane herdrPane } }
	out, err := p.run(ctx, "herdr", "pane", "current", "--current")
	if err == nil {
		err = json.Unmarshal(out, &got)
	}
	if err == nil && !herdrIDs.MatchString(got.Result.Pane.ID) {
		err = errors.New("herdr named no pane")
	}
	return got.Result.Pane, err
}

func herdrFocus(ctx context.Context, p pane) error {
	at, err := herdrAt(ctx, p)
	if err == nil {
		_, err = p.run(ctx, "herdr", "agent", "focus", at.ID)
	}
	return err
}

// socketPid finds the process in a line of ss.
var socketPid = regexp.MustCompile(`pid=(\d+)`)

// herdrClients returns the processes connected to the socket herdr's clients use, which lies beside the one its commands use. Herdr has no command that lists them, so ss is asked: its fields are type, state, two queues, name, number, then the other end's name and number, then the processes.
func herdrClients(ctx context.Context, p pane) (pids []int) {
	out, _ := p.run(ctx, "ss", "-xpH")
	socket := strings.TrimSuffix(p.server, ".sock") + "-client.sock"
	var lines [][]string
	var ends []string
	for line := range bytes.Lines(out) {
		if f := strings.Fields(string(line)); len(f) > 8 {
			lines = append(lines, f)
			if f[4] == socket {
				ends = append(ends, f[7])
			}
		}
	}
	for _, f := range lines {
		if found := socketPid.FindStringSubmatch(f[8]); found != nil && slices.Contains(ends, f[5]) {
			pid, _ := strconv.Atoi(found[1])
			pids = append(pids, pid)
		}
	}
	return pids
}

// show brings the window process pid is seen in to the front, and reports whether it did. A process in a multiplexer has its pane focused first, and the window is then looked for from the multiplexer's clients, since its server can have been started from another window or none. The window is raised even when the pane could not be focused.
func (s *Service) show(ctx context.Context, pid int) bool {
	from := []int{pid}
	if p, ok := paneOf(ctx, pid); ok {
		if err := p.focus(ctx, p); err != nil {
			slog.Warn("a session's pane could not be focused", "error", err)
		}
		from = append(p.clients(ctx, p), pid)
	}
	for _, pid := range from {
		for ok := s.Raise != nil; ok && pid > 1; pid, _, ok = stat(pid) {
			if raised, _ := s.Raise(ctx, uint32(pid)); raised {
				return true
			}
		}
	}
	return false
}
