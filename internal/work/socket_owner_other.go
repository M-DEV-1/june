//go:build !linux

package work

// ownSocket is false where June does not read which pane a process runs in.
func ownSocket(string) bool { return false }
