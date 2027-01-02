//go:build !windows

package browser

import (
	"os"
	"os/exec"
)

// installed are the browsers June can run, in the order it tries them.
var installed = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "brave"}

// attachPipe gives the browser its two ends of the DevTools pipe, which it expects as files 3 and 4.
func attachPipe(cmd *exec.Cmd, in, out *os.File) {
	cmd.ExtraFiles = []*os.File{in, out}
	cmd.Args = append(cmd.Args, "--remote-debugging-pipe")
}
