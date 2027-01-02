//go:build !linux

package work

// lowPriority does nothing on this system.
func lowPriority() {}
