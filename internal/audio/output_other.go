//go:build !linux

package audio

// HasOutput is known on Linux only; elsewhere the window plays without asking.
func HasOutput() bool { return true }
