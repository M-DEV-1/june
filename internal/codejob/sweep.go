package codejob

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// jobEnv names the environment variable that marks every process a job started. Its value is the job's folder.
const jobEnv = "JUNE_CODE_JOB"

// sweep kills every process carrying a job's mark, which catches those that left the CLI's process group. It reads /proc, so elsewhere the process group or Job Object is all there is.
func sweep(jobDir string) {
	mark := []byte(jobEnv + "=" + jobDir)
	files, _ := filepath.Glob("/proc/[0-9]*/environ")
	for _, file := range files {
		env, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, v := range bytes.Split(env, []byte{0}) {
			if !bytes.Equal(v, mark) {
				continue
			}
			if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(file))); err == nil && pid != os.Getpid() {
				if p, err := os.FindProcess(pid); err == nil {
					p.Kill()
				}
			}
		}
	}
}
