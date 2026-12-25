// Package browser runs June's own Chrome, Chromium or Brave, apart from the owner's: its own profile folder, no window, and a private pipe as the only way to drive it.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"june/internal/util"
)

const (
	// idleClose is how long the browser stays up once no job has a page open.
	idleClose = 5 * time.Minute
	// holdClose is how long a job that is waiting for the owner keeps its page.
	holdClose = 4 * time.Hour
	// startTimeout bounds starting the browser and opening a tab in it.
	startTimeout = 20 * time.Second
	// closeTimeout is how long the browser gets to close by itself before it is killed.
	closeTimeout = 3 * time.Second
	// viewWidth and viewHeight are the size of June's page, tall so that one reading holds more of it.
	viewWidth, viewHeight = 1280, 1400
)

// ErrSigningIn is what opening a page answers while the owner has June's browser open to sign in.
var ErrSigningIn = errors.New("the sign-in window is still open; ask the owner to finish signing in and close that window")

// Browser is June's browser, started when a tab first needs it.
type Browser struct {
	profile string

	mu      sync.Mutex
	run     *running
	signIn  bool
	idle    *time.Timer
	used    time.Time
	tabs    map[string]*Tab // by page session
	waiting map[string]string
}

// running is one live browser process.
type running struct {
	*conn
	cmd *exec.Cmd
}

// New names the profile folder June's browser keeps its own sign-ins in. Nothing starts until a tab opens a page.
func New(profile string) *Browser {
	return &Browser{profile: profile, tabs: map[string]*Tab{}, waiting: map[string]string{}}
}

// command builds the command line shared by the working browser and the sign-in window.
func (b *Browser) command(args ...string) (*exec.Cmd, error) {
	if err := util.MkdirPrivate(b.profile); err != nil {
		return nil, err
	}
	// The folder holds sign-ins, so one made earlier with looser permissions is closed to others.
	if err := os.Chmod(b.profile, 0o700); err != nil {
		return nil, err
	}
	for _, name := range installed {
		if path, err := exec.LookPath(name); err == nil {
			// The basic password store keeps the browser from opening a keyring prompt on the owner's screen.
			return exec.Command(path, append([]string{"--user-data-dir=" + b.profile, "--no-first-run", "--no-default-browser-check", "--password-store=basic", "--disable-sync"}, args...)...), nil
		}
	}
	return nil, errors.New("no Chrome, Chromium or Brave is installed on this computer")
}

// start returns the live browser, starting it when there is none. The caller holds b.mu.
func (b *Browser) start(ctx context.Context) (*running, error) {
	if b.signIn {
		return nil, ErrSigningIn
	}
	if b.run != nil {
		select {
		case <-b.run.closed:
			b.run = nil
		default:
			return b.run, nil
		}
	}
	cmd, err := b.command("--headless=new", "--no-startup-window", "--mute-audio", "--disable-extensions", "--disable-background-networking", "--disable-component-update", fmt.Sprintf("--window-size=%d,%d", viewWidth, viewHeight))
	if err != nil {
		return nil, err
	}
	theirIn, ourOut, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	ourIn, theirOut, err := os.Pipe()
	if err != nil {
		theirIn.Close()
		ourOut.Close()
		return nil, err
	}
	attachPipe(cmd, theirIn, theirOut)
	err = cmd.Start()
	theirIn.Close()
	theirOut.Close()
	if err != nil {
		ourIn.Close()
		ourOut.Close()
		return nil, err
	}
	r := &running{cmd: cmd}
	r.conn = newConn(ourIn, ourOut, func(m message) { b.event(r, m) })
	go func() {
		_ = cmd.Wait()
		ourIn.Close()
		ourOut.Close()
	}()
	// Every new page, popup and frame waits until June has put its address check in place.
	if err := r.call(ctx, "", "Target.setAutoAttach", autoAttach, nil); err != nil {
		_ = cmd.Process.Kill()
		return nil, err
	}
	_ = r.call(ctx, "", "Browser.setDownloadBehavior", map[string]any{"behavior": "deny"}, nil)
	b.run, b.tabs, b.waiting = r, map[string]*Tab{}, map[string]string{}
	return r, nil
}

var autoAttach = map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}

// touch puts off closing the browser, since a job has just used it.
func (b *Browser) touch() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idle == nil {
		b.idle = time.AfterFunc(idleClose, b.expire)
	}
	b.used = time.Now()
	b.idle.Reset(idleClose)
}

// expire closes the browser when no job has a page open, or when a waiting job has held its page for holdClose, whose filled-in fields are written down first.
func (b *Browser) expire() {
	b.mu.Lock()
	open := map[*Tab]bool{}
	for _, t := range b.tabs {
		open[t] = true
	}
	if len(open) > 0 && time.Since(b.used) < holdClose {
		b.idle.Reset(idleClose)
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	for t := range open {
		t.writeDown()
	}
	b.Close()
}

// Close shuts the browser down; the next page opened starts it again.
func (b *Browser) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked()
}

func (b *Browser) closeLocked() {
	if b.run == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	_ = b.run.call(ctx, "", "Browser.close", nil, nil)
	select {
	case <-b.run.closed:
	case <-ctx.Done():
		_ = b.run.cmd.Process.Kill()
	}
	b.run, b.tabs = nil, map[string]*Tab{}
}

// SignIn opens June's browser as an ordinary visible window for the owner to sign in themselves. June cannot see or drive that window, and no page opens for June until the owner closes it.
func (t *Tab) SignIn(address string) error {
	b := t.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.signIn {
		return ErrSigningIn
	}
	for _, other := range b.tabs {
		if other != t {
			return errors.New("another job is using June's browser; try again when it has finished")
		}
	}
	cmd, err := b.command("--new-window", address)
	if err != nil {
		return err
	}
	b.closeLocked()
	opened := time.Now()
	if err := cmd.Start(); err != nil {
		return err
	}
	b.signIn = true
	go func() {
		_ = cmd.Wait()
		b.mu.Lock()
		if err := b.recordSignIns(opened); err != nil {
			slog.Warn("browser: could not record which sites were signed in to", "error", err)
		}
		b.signIn = false
		b.mu.Unlock()
	}()
	return nil
}

// event files what the browser reports; anything that must call back runs on its own goroutine.
func (b *Browser) event(r *running, m message) {
	switch m.Method {
	case "Target.attachedToTarget":
		var p struct {
			SessionID  string `json:"sessionId"`
			TargetInfo struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
				OpenerID string `json:"openerId"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			go b.attached(r, m.SessionID, p.SessionID, p.TargetInfo.TargetID, p.TargetInfo.Type, p.TargetInfo.OpenerID)
		}
	case "Fetch.requestPaused":
		go b.checkRequest(r, m)
	case "Page.javascriptDialogOpening":
		if t := b.tab(m.SessionID); t != nil {
			var d dialog
			_ = json.Unmarshal(m.Params, &d)
			t.setDialog(&d)
		}
	}
}

func (b *Browser) tab(session string) *Tab {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tabs[session]
}

// attached gives a new page or frame to the tab it belongs to: a popup becomes that tab's page, and a page June asked for is left for newPage to collect.
func (b *Browser) attached(r *running, parent, session, target, kind, opener string) {
	b.mu.Lock()
	owner := b.tabs[parent]
	popup := false
	for _, t := range b.tabs {
		if opener != "" && t.target == opener {
			owner, popup = t, true
		}
	}
	if owner == nil {
		b.waiting[target] = session
		b.mu.Unlock()
		return
	}
	b.tabs[session] = owner
	if popup && kind == "page" {
		owner.session, owner.target = session, target
	}
	b.mu.Unlock()
	if err := prepare(context.Background(), r, session); err != nil && (kind == "page" || kind == "iframe") {
		_ = r.call(context.Background(), "", "Target.closeTarget", map[string]any{"targetId": target}, nil)
	}
}

// prepare puts the address check and the dialog reports in place on a session, then lets it load. A paused popup answers nothing until it runs, so everything is sent first and in order.
func prepare(ctx context.Context, r *running, session string) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	checked := r.send(session, "Fetch.enable", nil)
	page := r.send(session, "Page.enable", nil)
	frames := r.send(session, "Target.setAutoAttach", autoAttach)
	// Without a window the page would otherwise never report which field has the keyboard.
	focus := r.send(session, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true})
	run := r.send(session, "Runtime.runIfWaitingForDebugger", nil)
	// A worker has no page of its own, so these may be refused there.
	_ = page(ctx, nil)
	_ = frames(ctx, nil)
	_ = focus(ctx, nil)
	return errors.Join(checked(ctx, nil), run(ctx, nil))
}

// checkRequest lets a page's request go out or stops it, by the rule for the tab it came from.
func (b *Browser) checkRequest(r *running, m message) {
	var p struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL string `json:"url"`
		} `json:"request"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	t := b.tab(m.SessionID)
	if t == nil || t.check(ctx, p.Request.URL) != nil {
		_ = r.call(ctx, m.SessionID, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"}, nil)
		return
	}
	_ = r.call(ctx, m.SessionID, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, nil)
}
