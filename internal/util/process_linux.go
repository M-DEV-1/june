package util

import (
	"os/exec"
	"syscall"
)

// ChildProcAttr asks the kernel to SIGTERM a spawned server if the daemon dies. Without it a daemon killed with SIGKILL, which runs no shutdown path, leaves its llama-server children orphaned and holding their GPU memory.
func ChildProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}

// DieWithDaemon has the kernel kill cmd if the daemon dies. Input: a cmd set up with OwnProcessGroup, not yet started.
func DieWithDaemon(cmd *exec.Cmd) { cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL }
