package embed

import "slices"

func (p *serverProcess) pid() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.aliveLocked() {
		return 0
	}
	return p.cmd.Process.Pid
}

// onDevice reports whether the running process was started with a GPU device flag.
func (p *serverProcess) onDevice() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.aliveLocked() && slices.Contains(p.cmd.Args, "--device")
}
