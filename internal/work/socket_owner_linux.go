package work

import (
	"os"
	"path/filepath"
	"syscall"
)

// ownSocket reports whether path is a socket that belongs to the user June runs as.
func ownSocket(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !filepath.IsAbs(path) || info.Mode().Type() != os.ModeSocket {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
