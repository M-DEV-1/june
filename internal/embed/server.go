package embed

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"june/internal/util"
)

// fallbackRetryAfter is how long a server may run without its pinned GPU device before it is stopped so the next start asks for the device again.
const fallbackRetryAfter = 5 * time.Minute

// startState is one in-flight spawn-and-load. err is written before done is closed, so every waiter that observes the close sees it.
type startState struct {
	done chan struct{}
	err  error
}

// serverProcess manages a child llama-server process lifecycle: lazy start, readiness polling, exit watching, idle shutdown, graceful termination, and the fall back from a GPU device that will not start and the move back to it.
type serverProcess struct {
	name           string // "embed engine" or "text engine"
	logTag         string // "embedding server" or "local text server"
	binary         string
	args           []string
	baseURL        string
	idle           time.Duration
	startupTimeout time.Duration
	pollInterval   time.Duration
	fallbackRetry  time.Duration

	mu      sync.Mutex
	cmd     *exec.Cmd
	exited  chan struct{}
	start   *startState
	lastUse time.Time
	closed  bool
	// stopping is the exit channel of the last server told to stop, nil when there has been none.
	stopping chan struct{}

	// inflight is the number of requests between begin and end. The server is not stopped to retry its device while it is above zero.
	inflight int
	// fallbackSince is when the running server became ready without its device. It is zero when the server runs with the device, and is cleared when a start with the device becomes ready.
	fallbackSince time.Time

	// shouldKeepAlive is an optional callback checked during idle sweeps (e.g. client presence pinning).
	shouldKeepAlive func() bool
}

func newServerProcess(name, logTag, binary string, args []string, baseURL string, idle, startupTimeout, pollInterval time.Duration) *serverProcess {
	return &serverProcess{
		name:           name,
		logTag:         logTag,
		binary:         binary,
		args:           args,
		baseURL:        baseURL,
		idle:           idle,
		startupTimeout: startupTimeout,
		pollInterval:   pollInterval,
		fallbackRetry:  fallbackRetryAfter,
	}
}

func (p *serverProcess) running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.aliveLocked()
}

func (p *serverProcess) aliveLocked() bool {
	if p.cmd == nil || p.cmd.Process == nil || p.exited == nil {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// begin makes sure the server is up and counts one request as in flight until the returned func is called.
// Input: the request's context. Output: the func that ends the request, or the error from starting the server.
func (p *serverProcess) begin(ctx context.Context) (func(), error) {
	for {
		if err := p.ensureUp(ctx); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.aliveLocked() {
			p.inflight++
			p.lastUse = time.Now()
			p.mu.Unlock()
			return p.end, nil
		}
		p.mu.Unlock()
	}
}

func (p *serverProcess) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inflight--
}

// ensureUp starts the server unless it is up. It first waits for a server that is still stopping, since that one holds the port and answers health checks until it is gone.
func (p *serverProcess) ensureUp(ctx context.Context) error {
	p.mu.Lock()
	stopping := p.stopping
	p.mu.Unlock()
	if stopping != nil {
		select {
		case <-stopping:
		case <-ctx.Done():
			return fmt.Errorf("%s: waiting for the last server to stop: %w", p.name, ctx.Err())
		}
	}
	start, err := p.beginStart()
	if err != nil {
		return err
	}
	if start == nil {
		return nil
	}
	select {
	case <-start.done:
		return start.err
	case <-ctx.Done():
		return fmt.Errorf("%s: waiting for server: %w", p.name, ctx.Err())
	}
}

func (p *serverProcess) stopNow() bool {
	p.mu.Lock()
	cmd, exited := p.detachLocked()
	p.mu.Unlock()
	if cmd != nil {
		slog.Info("stopping the " + p.logTag + " to free its GPU memory")
	}
	util.KillChild(cmd, exited)
	return true
}

func (p *serverProcess) beginStart() (*startState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return nil, fmt.Errorf("%s: closed", p.name)
	}
	if p.start != nil {
		return p.start, nil
	}
	if p.aliveLocked() {
		return nil, nil
	}

	exited, err := p.spawnLocked(p.args)
	if err != nil {
		return nil, err
	}
	start := &startState{done: make(chan struct{})}
	p.start = start
	go p.finishStart(start, exited)
	return start, nil
}

// spawnLocked starts the server with args and records it as the running process. Output: its exit channel. Must be called with p.mu held.
func (p *serverProcess) spawnLocked(args []string) (chan struct{}, error) {
	cmd := exec.Command(p.binary, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = util.ChildProcAttr()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: start %s: %w", p.name, p.binary, err)
	}
	util.KillWithDaemon(cmd)

	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	p.cmd, p.exited = cmd, exited
	p.lastUse = time.Now()
	slog.Info(p.logTag+" started", "pid", cmd.Process.Pid, "url", p.baseURL)
	return exited, nil
}

func (p *serverProcess) finishStart(start *startState, exited chan struct{}) {
	err := p.waitReady(exited)
	onFallback := false
	if err != nil && hasExited(exited) {
		if retry := p.spawnWithoutDevice(); retry != nil {
			exited, onFallback = retry, true
			err = p.waitReady(exited)
		}
	}

	p.mu.Lock()
	var cmd *exec.Cmd
	var dead chan struct{}
	if err != nil {
		cmd, dead = p.detachLocked()
	} else if onFallback {
		p.fallbackSince = time.Now()
	} else if !p.fallbackSince.IsZero() {
		slog.Info(p.logTag + " is back on its GPU device")
		p.fallbackSince = time.Time{}
	}
	p.start = nil
	p.mu.Unlock()

	start.err = err
	close(start.done)

	if err != nil {
		util.KillChild(cmd, dead)
		return
	}
	go p.reap(exited)
}

func (p *serverProcess) waitReady(exited chan struct{}) error {
	if err := util.WaitHealthy(context.Background(), p.baseURL, exited, p.startupTimeout, p.pollInterval); err != nil {
		return fmt.Errorf("%s: %w", p.name, err)
	}
	return nil
}

func (p *serverProcess) reap(exited chan struct{}) {
	interval := min(p.idle, p.fallbackRetry) / 4
	if interval < 10*time.Millisecond {
		interval = 10 * time.Millisecond
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()

	for {
		select {
		case <-exited:
			return
		case <-tick.C:
		}

		p.mu.Lock()
		if p.closed || p.exited != exited || !p.aliveLocked() {
			p.mu.Unlock()
			return
		}
		if p.inflight == 0 && !p.fallbackSince.IsZero() && time.Since(p.fallbackSince) >= p.fallbackRetry {
			slog.Info(p.logTag+" has run without its GPU device for a while, stopping it so the next start tries the device again", "for", time.Since(p.fallbackSince).Round(time.Second))
		} else if p.inflight > 0 || (p.shouldKeepAlive != nil && p.shouldKeepAlive()) || time.Since(p.lastUse) < p.idle {
			p.mu.Unlock()
			continue
		} else {
			slog.Info(p.logTag+" idle, shutting it down", "idle_for", time.Since(p.lastUse).Round(time.Second))
		}
		cmd, dead := p.detachLocked()
		p.mu.Unlock()
		util.KillChild(cmd, dead)
		return
	}
}

func (p *serverProcess) detachLocked() (*exec.Cmd, chan struct{}) {
	if !p.aliveLocked() {
		p.cmd = nil
		return nil, nil
	}
	cmd, exited := p.cmd, p.exited
	p.cmd, p.stopping = nil, exited
	return cmd, exited
}

func (p *serverProcess) Close() error {
	p.mu.Lock()
	p.closed = true
	cmd, dead := p.detachLocked()
	p.mu.Unlock()
	util.KillChild(cmd, dead)
	return nil
}

// spawnWithoutDevice starts the server again with the GPU device flag left out, after a start with it died. p.args keeps the flag, so the next start asks for the device again.
// A named device can vanish under a running system: on 2026-09-23 a driver upgrade left the RTX 3050 out of Vulkan until a reboot, and the server refused "--device Vulkan1" on every start, so every embedding failed.
// Output: the new process's exit channel, or nil when no device is pinned, when Close or stopNow took the process while it started, or when it could not be spawned.
func (p *serverProcess) spawnWithoutDevice() chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	rest, device := util.DropDeviceArg(p.args)
	if device == "" || p.cmd == nil {
		return nil
	}
	slog.Warn(p.logTag+" would not start on its GPU device, starting it on whatever device it finds", "device", device)
	exited, err := p.spawnLocked(rest)
	if err != nil {
		slog.Warn(p.logTag+" would not start without its GPU device either", "error", err)
		return nil
	}
	return exited
}

func hasExited(exited <-chan struct{}) bool {
	select {
	case <-exited:
		return true
	default:
		return false
	}
}
