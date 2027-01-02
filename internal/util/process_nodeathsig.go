//go:build !linux

package util

import "os/exec"

// DieWithDaemon does nothing outside Linux: Windows uses KillWithDaemon after the start.
func DieWithDaemon(cmd *exec.Cmd) {}
