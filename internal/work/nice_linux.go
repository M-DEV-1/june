package work

import (
	"runtime"
	"syscall"
)

// lowPriority lowers the calling goroutine's thread to the lowest CPU priority. The thread stays locked, so it ends with the goroutine.
func lowPriority() {
	runtime.LockOSThread()
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, 19)
}
